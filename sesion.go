package main

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Una conversación: turnos alternos y, cada pocas rondas, un repaso en el que cada agente aprende del otro.

const ventana = 16 // mensajes recientes que ve cada agente; lo anterior sobrevive en su cuaderno

var otroDe = map[string]string{"a": "b", "b": "a"}
var huecoDe = map[string]int{"a": 0, "b": 1}

// La misma charla vista por un agente: lo suyo es «assistant» y lo demás «user», sin dos seguidos del mismo rol.
func vista(id, tema string, ms []Mensaje, caracteres int) []Rol {
	var utiles []Mensaje
	for _, m := range ms {
		if m.esTurno() || m.De == "mod" {
			utiles = append(utiles, m)
		}
	}
	desde, total := len(utiles), 0
	for desde > 0 && len(utiles)-desde < ventana {
		total += len(utiles[desde-1].Texto)
		if total > caracteres && desde < len(utiles) {
			break
		}
		desde--
	}
	out := []Rol{{"user", apertura(tema)}}
	for _, m := range utiles[desde:] {
		r := Rol{"user", m.Texto}
		if m.De == id {
			r.Role = "assistant"
		} else if m.De == "mod" {
			r.Content = "[Moderador] " + m.Texto
		}
		if u := &out[len(out)-1]; u.Role == r.Role {
			u.Content += "\n\n" + r.Content
		} else {
			out = append(out, r)
		}
	}
	if out[len(out)-1].Role == "assistant" {
		out = append(out, Rol{"user", "[Moderador] Continúa."})
	}
	return out
}

type Sesion struct {
	app  *App
	conv *Conversacion

	mu       sync.Mutex // protege lo de abajo; la conversación la protege app.mu
	activa   bool
	quiero   string // seguir, pausar, terminar
	saltar   bool
	cancelar context.CancelFunc
}

func (s *Sesion) ocupada() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.activa }
func (s *Sesion) deseo() string { s.mu.Lock(); defer s.mu.Unlock(); return s.quiero }

func (s *Sesion) lanzar(quiero string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activa {
		return
	}
	s.activa, s.quiero, s.saltar = true, quiero, false
	s.app.trabajo(1)
	go func() {
		defer s.app.trabajo(-1)
		s.bucle()
		s.mu.Lock()
		s.activa = false
		s.mu.Unlock()
		s.app.emitir("reposo", map[string]any{"id": s.conv.ID})
	}()
}

func (s *Sesion) pausar() {
	s.mu.Lock()
	ok := s.activa && s.quiero == "seguir"
	if ok {
		s.quiero = "pausar"
	}
	s.mu.Unlock()
	if ok {
		s.app.emitir("estado", map[string]any{"id": s.conv.ID, "estado": "pausando", "error": "", "turnos": s.conv.Turnos})
	}
}

// Corta el turno a medias, hace el último repaso y cierra. Si ya estaba cerrando, cierra sin repaso.
func (s *Sesion) terminar() {
	s.mu.Lock()
	if !s.activa {
		s.mu.Unlock()
		s.lanzar("terminar")
		return
	}
	s.saltar = s.quiero == "terminar"
	s.quiero = "terminar"
	if s.cancelar != nil {
		s.cancelar()
	}
	s.mu.Unlock()
}

func (s *Sesion) contexto() context.Context {
	ctx, c := context.WithCancel(s.app.ctx)
	s.mu.Lock()
	s.cancelar = c
	s.mu.Unlock()
	return ctx
}

func (s *Sesion) estado(e, err string) {
	s.app.mu.Lock()
	s.conv.Estado, s.conv.Error = e, err
	s.app.apuntar(s.app.alm.guardarConv(s.conv))
	t := s.conv.Turnos
	s.app.mu.Unlock()
	s.app.emitir("estado", map[string]any{"id": s.conv.ID, "estado": e, "error": err, "turnos": t})
}

func (s *Sesion) poner(m Mensaje) {
	m.ID, m.Hora = nuevoID(), ahora()
	s.app.mu.Lock()
	s.conv.Mensajes = append(s.conv.Mensajes, m)
	s.app.apuntar(s.app.alm.guardarConv(s.conv))
	s.app.mu.Unlock()
	s.app.emitir("mensaje", map[string]any{"conversacion": s.conv.ID, "mensaje": m})
}

func (s *Sesion) quedan() bool {
	s.app.mu.Lock()
	defer s.app.mu.Unlock()
	return s.conv.hechos() < s.conv.Turnos
}

func (s *Sesion) bucle() {
	ctx := s.contexto()
	if s.deseo() == "terminar" {
		s.estado("cerrando", "")
	} else {
		s.estado("en marcha", "")
	}
	var err error
	for err == nil && s.deseo() == "seguir" && s.quedan() {
		if err = s.repasarSiToca(ctx, s.conv.Repaso*2); err != nil || s.deseo() != "seguir" {
			break
		}
		if err = s.hablar(ctx); err == nil && s.deseo() == "seguir" && s.quedan() {
			err = dormir(ctx, time.Duration(s.conv.Pausa*float64(time.Second)))
		}
	}
	if err != nil && s.deseo() != "terminar" {
		s.estado("pausada", textoError(err))
		return
	}
	if s.deseo() == "pausar" {
		s.estado("pausada", "")
		return
	}
	s.mu.Lock()
	saltar := s.saltar
	s.mu.Unlock()
	if !saltar {
		ctx = s.contexto()
		s.estado("cerrando", "")
		if err = s.repasarSiToca(ctx, 1); err != nil {
			s.mu.Lock()
			saltar = s.saltar
			s.mu.Unlock()
			if !saltar {
				s.estado("pausada", textoError(err))
				return
			}
		}
	}
	s.estado("terminada", "")
}

func textoError(err error) string {
	if err == context.Canceled {
		return ""
	}
	return err.Error()
}

func (s *Sesion) hablar(ctx context.Context) error {
	a := s.app
	a.mu.Lock()
	id := "a"
	for _, m := range s.conv.Mensajes {
		if m.esTurno() {
			id = otroDe[m.De]
		}
	}
	yo, otro := *a.alm.Agentes[id], *a.alm.Agentes[otroDe[id]]
	var reciente strings.Builder
	for _, m := range s.conv.Mensajes[max(0, len(s.conv.Mensajes)-4):] {
		reciente.WriteString(m.Texto + " ")
	}
	notas := recordar(a.alm.Lecciones[id], s.conv.Tema+" "+reciente.String(), 8)
	ms := append([]Mensaje{}, s.conv.Mensajes...)
	a.mu.Unlock()

	avisar := func(t string) {
		a.emitir("hablando", map[string]any{"conversacion": s.conv.ID, "agente": id, "texto": t})
	}
	d, err := a.destino(ctx, yo)
	if err != nil {
		return err
	}
	// Con el motor local puede haber pasado un rato: lo dicho entretanto también cuenta.
	a.mu.Lock()
	ms = append(ms[:0:0], s.conv.Mensajes...)
	a.mu.Unlock()
	avisar("")
	entrada := append([]Rol{{"system", promptHablar(yo, otro, s.conv.Modo, notas, a.idioma)}}, vista(id, s.conv.Tema, ms, d.Caracteres)...)
	texto, via, err := chat(ctx, d, Peticion{Mensajes: entrada, Temperatura: yo.Temperatura, MaxTokens: 1500,
		Sesion: "dialogo-" + s.conv.ID + "-" + id, Hueco: huecoDe[id]}, avisar)
	if err != nil {
		return err
	}
	texto = strings.TrimSpace(strings.TrimPrefix(texto, yo.Nombre+":"))
	m := Mensaje{De: id, Nombre: yo.Nombre, Texto: texto, Via: via}
	for _, l := range notas {
		m.Notas = append(m.Notas, l.Texto)
	}
	s.poner(m)
	return nil
}

func (s *Sesion) repasarSiToca(ctx context.Context, minimo int) error {
	for _, id := range []string{"a", "b"} {
		s.app.mu.Lock()
		total := s.conv.hechos()
		toca := total-s.conv.Repasado[id] >= minimo
		s.app.mu.Unlock()
		if toca {
			if err := s.repasar(ctx, id, total); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Sesion) repasar(ctx context.Context, id string, total int) error {
	a := s.app
	a.mu.Lock()
	yo, otro := *a.alm.Agentes[id], *a.alm.Agentes[otroDe[id]]
	var turnos []Mensaje
	for _, m := range s.conv.Mensajes {
		if m.esTurno() {
			turnos = append(turnos, m)
		}
	}
	turnos = turnos[min(s.conv.Repasado[id], len(turnos)):]
	a.mu.Unlock()
	var dicho []string
	for _, m := range turnos {
		if m.De != id {
			dicho = append(dicho, m.Texto)
		}
	}
	hecho := func() {
		a.mu.Lock()
		s.conv.Repasado[id] = total
		a.apuntar(a.alm.guardarConv(s.conv))
		a.mu.Unlock()
	}
	if len(dicho) == 0 {
		hecho()
		return nil
	}
	a.emitir("repasando", map[string]any{"conversacion": s.conv.ID, "agente": id})
	d, err := a.destino(ctx, yo)
	if err != nil {
		return err
	}
	todo := strings.Join(dicho, "\n")
	a.mu.Lock()
	vistas := recordar(a.alm.Lecciones[id], s.conv.Tema+" "+todo, 12)
	a.mu.Unlock()
	var partes []string
	largo := 0
	for i := len(turnos) - 1; i >= 0; i-- {
		p := turnos[i].Nombre + ": " + turnos[i].Texto
		if largo += len(p); largo > d.Caracteres && len(partes) > 0 {
			break
		}
		partes = append([]string{p}, partes...)
	}
	var r *Repaso
	via := ""
	for i, ok := 0, false; i < 2 && !ok; i++ {
		var texto string
		texto, via, err = chat(ctx, d, Peticion{Temperatura: 0.2, MaxTokens: 1500, Esquema: esquemaRepaso, Hueco: huecoDe[id],
			Sesion: "dialogo-" + s.conv.ID + "-" + id + "-repaso",
			Mensajes: []Rol{{"system", promptRepaso(yo, otro, vistas, a.idioma)},
				{"user", "Tema: " + s.conv.Tema + "\n\n" + strings.Join(partes, "\n\n")}}}, nil)
		if err != nil {
			return err
		}
		r, ok = leerRepaso(texto)
	}
	hecho()
	m := Mensaje{De: "repaso", Agente: id, Nombre: yo.Nombre, Via: via}
	if r == nil {
		m.Fallo = true
		s.poner(m)
		return nil
	}
	a.mu.Lock()
	ls, cambios := aplicarRepaso(a.alm.Lecciones[id], r, vistas, todo, otro.Nombre, s.conv.ID, ahora())
	a.apuntar(a.alm.guardarLecciones(id, ls))
	a.mu.Unlock()
	m.Cambios = cambios
	s.poner(m)
	a.emitir("cuaderno", map[string]any{"agente": id, "lecciones": ls})
	return nil
}
