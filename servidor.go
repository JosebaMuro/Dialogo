package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed web
var web embed.FS

type App struct {
	ctx     context.Context
	dir     string
	idioma  string
	ficha   string // contraseña de la sesión; en Android impide que otra app entre por localhost
	salir   func()
	motor   *Motor
	freellm *FreeLLM // solo en el APK

	mu     sync.Mutex // protege el almacén y las conversaciones
	alm    *Almacen
	activa *Sesion // solo una conversación a la vez: los dos cuadernos son compartidos

	muTrabajo sync.Mutex
	trabajos  int

	muOyentes sync.Mutex
	oyentes   map[chan []byte]bool
}

func nuevaApp(ctx context.Context, dir, idioma string) (*App, error) {
	alm, err := abrirAlmacen(dir)
	if err != nil {
		return nil, err
	}
	a := &App{ctx: ctx, dir: dir, idioma: idioma, alm: alm, oyentes: map[chan []byte]bool{}, salir: func() {}}
	if u := os.Getenv("FREELLMAPI_URL"); u != "" {
		if c := alm.conexion("freellmapi"); c != nil {
			c.URL = u
		}
	}
	if k := os.Getenv("FREELLMAPI_KEY"); k != "" {
		if c := alm.conexion("freellmapi"); c != nil {
			c.Clave = k
		}
	}
	// Si la aplicación se cerró a mitad, la conversación queda en pausa y se puede reanudar.
	for _, c := range alm.conversaciones() {
		if c.Estado != "terminada" && c.Estado != "pausada" {
			c.Estado = "pausada"
			alm.guardarConv(c)
		}
	}
	if _, err = nuevoMotor(a); err != nil {
		return nil, err
	}
	if a.freellm, err = nuevoFreeLLM(a); err != nil {
		return nil, err
	}
	a.adoptarIncluido()
	return a, nil
}

// En Android, la aplicación lee estas marcas para no dejar dormir al móvil solo mientras hay algo en marcha.
func (a *App) trabajo(n int) {
	a.muTrabajo.Lock()
	defer a.muTrabajo.Unlock()
	antes := a.trabajos
	a.trabajos += n
	if runtime.GOOS == "android" && (antes == 0) != (a.trabajos == 0) {
		fmt.Println(map[bool]string{true: "@reposo", false: "@activo"}[a.trabajos == 0])
	}
}

// Un disco lleno no debe pasar inadvertido.
func (a *App) apuntar(err error) {
	if err != nil {
		log.Println("No se pudo guardar:", err)
		a.emitir("aviso", map[string]any{"texto": "No se pudo guardar: " + err.Error()})
	}
}

// Devuelve si había alguna pantalla abierta.
func (a *App) emitir(evento string, v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	m := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", evento, b))
	a.muOyentes.Lock()
	defer a.muOyentes.Unlock()
	for c := range a.oyentes {
		select {
		case c <- m:
		default: // va muy atrasado: se le corta y al reconectar recupera el estado
			delete(a.oyentes, c)
			close(c)
		}
	}
	return len(a.oyentes) > 0
}

func (a *App) destino(ctx context.Context, ag Agente) (Destino, error) {
	if ag.Conexion == "local" {
		return a.motor.asegurar(ctx, ag.Modelo)
	}
	if ag.Conexion == incluido && a.freellm != nil {
		d, err := a.freellm.asegurar(ctx)
		d.Modelo = ag.Modelo
		return d, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.alm.conexion(ag.Conexion)
	if c == nil {
		return Destino{}, &ErrLLM{Msg: fmt.Sprintf("La conexión de %s ya no existe. Elige otra en su ficha.", ag.Nombre), Estado: 424}
	}
	return Destino{Nombre: c.Nombre, URL: c.URL, Clave: c.Clave, Modelo: ag.Modelo, Caracteres: 24000}, nil
}

// --- HTTP ---

type errHTTP struct {
	estado int
	msg    string
}

func (e errHTTP) Error() string { return e.msg }

func mal(f string, x ...any) error { return errHTTP{400, fmt.Sprintf(f, x...)} }

func leerCuerpo(r *http.Request, v any) error { return leerCuerpoDe(r, v, 100_000) }

func leerCuerpoDe(r *http.Request, v any, tope int64) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errHTTP{415, "Se espera JSON."}
	}
	b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, tope))
	if err != nil {
		return errHTTP{413, "Petición demasiado grande."}
	}
	if len(b) > 0 && json.Unmarshal(b, v) != nil {
		return mal("JSON no válido.")
	}
	return nil
}

func texto(s, nombre string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", mal("Falta %s.", nombre)
	}
	if len([]rune(s)) > max {
		return "", mal("Como máximo %d caracteres en %s.", max, nombre)
	}
	return s, nil
}

// Los formularios mandan los números como texto.
type Numero float64

func (n *Numero) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal([]byte(strings.ReplaceAll(strings.Trim(string(b), `"`), ",", ".")), &f); err != nil {
		f = math.NaN()
	}
	*n = Numero(f)
	return nil
}

func entre(n Numero, nombre string, a, b float64) error {
	if !(float64(n) >= a && float64(n) <= b) {
		return mal("%s: pon un número entre %g y %g.", nombre, a, b)
	}
	return nil
}

func urlAPI(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.User != nil {
		return "", mal("La dirección debe ser como http://localhost:11434/v1")
	}
	return s, nil
}

func (a *App) abrir(id string) (*Sesion, error) {
	if a.activa != nil && a.activa.conv.ID == id {
		return a.activa, nil
	}
	c := a.alm.conversacion(id)
	if c == nil {
		return nil, errHTTP{404, "Esa conversación no existe."}
	}
	return &Sesion{app: a, conv: c}, nil
}

func (a *App) tomar(s *Sesion) error {
	if a.activa != nil && a.activa != s && a.activa.ocupada() {
		return errHTTP{409, "Ya hay una conversación en marcha. Páusala o termínala antes."}
	}
	a.activa = s
	return nil
}

func (a *App) verConexiones() []map[string]any {
	out := []map[string]any{{"id": "local", "nombre": "Motor local", "fija": true}}
	if a.freellm != nil {
		out = append(out, map[string]any{"id": incluido, "nombre": "FreeLLMAPI del móvil", "fija": true})
	}
	for _, c := range a.alm.Conexiones {
		out = append(out, map[string]any{"id": c.ID, "nombre": c.Nombre, "url": c.URL, "tieneClave": c.Clave != ""})
	}
	return out
}

type respuesta func(w http.ResponseWriter, r *http.Request) (any, error)

func (a *App) rutas() http.Handler {
	mux := http.NewServeMux()
	en := func(patron string, f respuesta) {
		mux.HandleFunc(patron, func(w http.ResponseWriter, r *http.Request) {
			v, err := f(w, r)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if err != nil {
				e := 400
				var h errHTTP
				var l *ErrLLM
				if errors.As(err, &h) {
					e = h.estado
				} else if errors.As(err, &l) {
					e = 502
				}
				w.WriteHeader(e)
				v = map[string]string{"error": mayuscula(err.Error())}
			}
			if v == nil {
				v = struct{}{}
			}
			json.NewEncoder(w).Encode(v)
		})
	}
	for ruta, x := range map[string][2]string{"GET /{$}": {"index.html", "text/html"}, "GET /app.js": {"app.js", "text/javascript"}, "GET /style.css": {"style.css", "text/css"}, "GET /ejecutor.html": {"ejecutor.html", "text/html"}} {
		mux.HandleFunc(ruta, func(w http.ResponseWriter, r *http.Request) {
			b, _ := web.ReadFile("web/" + x[0])
			w.Header().Set("Content-Type", x[1]+"; charset=utf-8")
			if x[0] == "ejecutor.html" { // aquí corre lo que escriben los agentes: sin red y sin acceso a Diálogo
				w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' blob:; worker-src blob:; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; frame-ancestors 'self'")
			}
			w.Write(b)
		})
	}
	en("GET /api/ping", func(http.ResponseWriter, *http.Request) (any, error) { return map[string]string{"app": "dialogo"}, nil })
	mux.HandleFunc("GET /api/eventos", a.eventos)

	en("GET /api/estado", func(http.ResponseWriter, *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		convs := []map[string]any{}
		for _, c := range a.alm.conversaciones() {
			convs = append(convs, map[string]any{"id": c.ID, "tema": c.Tema, "creada": c.Creada, "estado": c.Estado})
		}
		ms := []map[string]string{}
		for _, id := range ordenModos {
			ms = append(ms, map[string]string{"id": id, "nombre": modos[id].Nombre})
		}
		act := ""
		if a.activa != nil && a.activa.ocupada() {
			act = a.activa.conv.ID
		}
		return map[string]any{"agentes": a.alm.Agentes, "cuadernos": a.alm.Lecciones, "conversaciones": convs, "activa": act, "incluido": a.freellm != nil,
			"modos": ms, "conexiones": a.verConexiones(), "motor": a.motor.resumen(), "android": os.Getenv("DIALOGO_APK") != ""}, nil
	})

	en("PUT /api/agentes/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Nombre, Personalidad, Conexion, Modelo string
			Temperatura                            Numero
		}
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		ag := a.alm.Agentes[r.PathValue("id")]
		if ag == nil {
			return nil, errHTTP{404, "Ese agente no existe."}
		}
		n, e1 := texto(b.Nombre, "el nombre", 40)
		p, e2 := texto(b.Personalidad, "la personalidad", 2000)
		m, e3 := texto(b.Modelo, "el modelo", 200)
		if err := errors.Join(e1, e2, e3); err != nil {
			for _, e := range []error{e1, e2, e3} {
				if e != nil {
					return nil, e
				}
			}
		}
		if err := entre(b.Temperatura, "Temperatura", 0, 2); err != nil {
			return nil, err
		}
		if b.Conexion != "local" && !(b.Conexion == incluido && a.freellm != nil) && a.alm.conexion(b.Conexion) == nil {
			return nil, mal("Elige una conexión.")
		}
		*ag = Agente{ag.ID, n, p, b.Conexion, m, float64(b.Temperatura)}
		return *ag, a.alm.guardarAgentes()
	})

	olvidar := func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.mu.Lock()
		id := r.PathValue("id")
		if a.alm.Agentes[id] == nil {
			a.mu.Unlock()
			return nil, errHTTP{404, "Ese agente no existe."}
		}
		ls := []Leccion{}
		if x := r.PathValue("leccion"); x != "" {
			for _, l := range a.alm.Lecciones[id] {
				if l.ID != x {
					ls = append(ls, l)
				}
			}
		}
		err := a.alm.guardarLecciones(id, ls)
		a.mu.Unlock()
		a.emitir("cuaderno", map[string]any{"agente": id, "lecciones": ls})
		return nil, err
	}
	en("DELETE /api/agentes/{id}/lecciones", olvidar)
	en("DELETE /api/agentes/{id}/lecciones/{leccion}", olvidar)

	// Conexiones
	en("PUT /api/conexiones/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct{ Nombre, URL, Clave string }
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		n, err := texto(b.Nombre, "el nombre", 40)
		if err != nil {
			return nil, err
		}
		u, err := urlAPI(b.URL)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		id := r.PathValue("id")
		c := a.alm.conexion(id)
		if c == nil {
			if id != "nueva" {
				return nil, errHTTP{404, "Esa conexión no existe."}
			}
			a.alm.Conexiones = append(a.alm.Conexiones, Conexion{ID: nuevoID()})
			c = &a.alm.Conexiones[len(a.alm.Conexiones)-1]
		}
		viejo, _ := url.Parse(c.URL)
		nuevo, _ := url.Parse(u)
		if k := strings.TrimSpace(b.Clave); k != "" {
			c.Clave = k
		} else if viejo.Host != nuevo.Host {
			c.Clave = "" // la clave guardada no debe acabar en otro servidor
		}
		c.Nombre, c.URL = n, u
		return a.verConexiones(), a.alm.guardarConexiones()
	})
	en("DELETE /api/conexiones/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		id := r.PathValue("id")
		for _, ag := range a.alm.Agentes {
			if ag.Conexion == id {
				return nil, errHTTP{409, ag.Nombre + " usa esta conexión. Cámbiasela antes de borrarla."}
			}
		}
		a.alm.Conexiones = a.alm.sinConexion(id)
		return a.verConexiones(), a.alm.guardarConexiones()
	})
	en("GET /api/conexiones/{id}/modelos", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id := r.PathValue("id")
		if id == "local" {
			out := []string{}
			for _, m := range a.motor.resumen()["modelos"].([]ModeloLocal) {
				out = append(out, m.Nombre)
			}
			return out, nil
		}
		d, err := a.destino(r.Context(), Agente{Conexion: id})
		if err != nil {
			return nil, err
		}
		ms, err := listarModelos(r.Context(), d)
		if err != nil {
			return nil, err
		}
		if id == "freellmapi" || id == incluido {
			vistos, out := map[string]bool{}, []string{}
			for _, m := range append([]string{"auto", "auto:smart", "auto:fast"}, ms...) {
				if !vistos[m] {
					vistos[m] = true
					out = append(out, m)
				}
			}
			ms = out
		}
		return ms, nil
	})

	// Panel de FreeLLMAPI: la ficha abre su sesión sin pedir contraseña
	en("POST /api/freellm/panel", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if err := leerCuerpo(r, &struct{}{}); err != nil {
			return nil, err
		}
		if a.freellm == nil {
			return nil, errHTTP{404, "FreeLLMAPI no viene incluido en esta versión."}
		}
		if _, err := a.freellm.asegurar(r.Context()); err != nil {
			return nil, err
		}
		return map[string]string{"url": a.freellm.url, "ficha": a.freellm.ficha}, nil
	})

	// Motor local
	en("GET /api/motor", func(http.ResponseWriter, *http.Request) (any, error) { return a.motor.resumen(), nil })
	en("POST /api/motor/medir", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Modelo   string
			Completa bool
		}
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		mod, err := a.modeloLocal(b.Modelo)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		ocupada := a.activa != nil && a.activa.ocupada()
		a.mu.Unlock()
		if ocupada {
			return nil, errHTTP{409, "Pausa la conversación antes de medir."}
		}
		return nil, a.motor.tarea(func(ctx context.Context) error { return a.motor.preparar(ctx, mod, b.Completa) })
	})
	en("POST /api/motor/parar", func(http.ResponseWriter, *http.Request) (any, error) { a.motor.parada(); return nil, nil })
	en("POST /api/modelos", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct{ Enlace, Ruta string }
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		if b.Ruta == "" {
			return nil, a.motor.bajarModelo(b.Enlace)
		}
		ruta := strings.Trim(strings.TrimSpace(b.Ruta), `"`)
		i, err := os.Stat(ruta)
		if err != nil || !filepath.IsAbs(ruta) {
			return nil, mal("No existe %s. Escribe la ruta completa.", ruta)
		}
		if !i.IsDir() && !strings.HasSuffix(strings.ToLower(ruta), ".gguf") {
			return nil, mal("Elige un fichero .gguf o una carpeta que los contenga.")
		}
		m := a.motor
		m.mu.Lock()
		hay := false
		for _, x := range m.datos.Rutas {
			hay = hay || x == ruta
		}
		if !hay {
			m.datos.Rutas = append(m.datos.Rutas, ruta)
			m.guardar()
		}
		m.mu.Unlock()
		m.avisar()
		return nil, nil
	})
	en("DELETE /api/modelos/{nombre}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		mod, err := a.modeloLocal(r.PathValue("nombre"))
		if err != nil {
			return nil, err
		}
		if !mod.Propio {
			return nil, mal("Ese modelo está en una carpeta tuya: bórralo desde ella.")
		}
		m := a.motor
		if !m.turno.TryLock() {
			return nil, errOcupado
		}
		defer m.turno.Unlock()
		m.mu.Lock()
		p := m.procs[mod.Nombre]
		m.mu.Unlock()
		if p != nil {
			m.parar(p)
		}
		err = os.Remove(mod.ruta)
		m.avisar()
		return nil, err
	})
	en("DELETE /api/rutas", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		m, q := a.motor, r.URL.Query().Get("ruta")
		m.mu.Lock()
		out := []string{}
		for _, x := range m.datos.Rutas {
			if x != q {
				out = append(out, x)
			}
		}
		m.datos.Rutas = out
		m.guardar()
		m.mu.Unlock()
		m.avisar()
		return nil, nil
	})

	// Conversaciones
	en("POST /api/conversaciones", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Tema, Modo            string
			Ordenador             bool
			Turnos, Repaso, Pausa Numero
		}
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		tema, err := texto(b.Tema, "el tema", 4000)
		if err != nil {
			return nil, err
		}
		if _, ok := modos[b.Modo]; !ok {
			return nil, mal("Elige un tipo de conversación.")
		}
		for _, x := range []struct {
			n    Numero
			t    string
			a, b float64
		}{{b.Turnos, "Turnos", 2, 200}, {b.Repaso, "Repaso", 1, 10}, {b.Pausa, "Pausa", 0, 60}} {
			if err := entre(x.n, x.t, x.a, x.b); err != nil {
				return nil, err
			}
		}
		c := &Conversacion{ID: nuevoID(), Tema: tema, Modo: b.Modo, Turnos: int(b.Turnos), Repaso: int(b.Repaso), Pausa: float64(b.Pausa),
			Creada: ahora(), Estado: "pausada", Ordenador: b.Ordenador, Mensajes: []Mensaje{}, Repasado: map[string]int{}}
		a.mu.Lock()
		defer a.mu.Unlock()
		s := &Sesion{app: a, conv: c}
		if err := a.tomar(s); err != nil {
			return nil, err
		}
		if err := a.alm.guardarConv(c); err != nil {
			return nil, err
		}
		s.lanzar("seguir")
		return map[string]string{"id": c.ID}, nil
	})
	en("GET /api/conversaciones/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s, err := a.abrir(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(s.conv) // se copia con el cerrojo puesto
		return json.RawMessage(b), err
	})
	mux.HandleFunc("GET /api/conversaciones/{id}/texto", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		s, err := a.abrir(r.PathValue("id"))
		md := ""
		if err == nil {
			md = enMarkdown(s.conv)
		}
		a.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="conversacion.md"`)
		io.WriteString(w, md)
	})
	en("DELETE /api/conversaciones/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s, err := a.abrir(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if s.ocupada() {
			return nil, errHTTP{409, "Termina la conversación antes de borrarla."}
		}
		if a.activa == s {
			a.activa = nil
		}
		return nil, errors.Join(os.Remove(a.alm.rutaConv(s.conv.ID)), a.ordenador(s.conv.ID).vaciar())
	})
	en("POST /api/conversaciones/{id}/{accion}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Texto  string
			Turnos int
		}
		if err := leerCuerpo(r, &b); err != nil {
			return nil, err
		}
		a.mu.Lock()
		s, err := a.abrir(r.PathValue("id"))
		if err != nil {
			a.mu.Unlock()
			return nil, err
		}
		accion := r.PathValue("accion")
		switch accion {
		case "seguir":
			if s.yaMismo() {
				// esperaba para reintentar: lo hace ya
			} else if s.ocupada() {
				err = errHTTP{409, "La conversación ya está en marcha."}
			} else if err = a.tomar(s); err == nil {
				if s.conv.hechos() >= s.conv.Turnos && s.conv.Estado != "terminada" {
					s.lanzar("terminar") // se pausó durante el último repaso: solo falta ese
					break
				}
				if h := s.conv.hechos(); h >= s.conv.Turnos {
					if b.Turnos < 2 || b.Turnos > 200 {
						b.Turnos = 10
					}
					s.conv.Turnos = h + b.Turnos
				}
				s.lanzar("seguir")
			}
		case "terminar":
			if s.ocupada() || s.conv.Estado != "terminada" {
				if err = a.tomar(s); err == nil {
					s.terminar()
				}
			}
		case "pausar":
			s.pausar()
		case "decir":
		default:
			err = errHTTP{404, "No existe."}
		}
		a.mu.Unlock()
		if err == nil && accion == "decir" {
			var t string
			if t, err = texto(b.Texto, "el mensaje", 4000); err == nil {
				s.poner(Mensaje{De: "mod", Texto: t})
			}
		}
		return nil, err
	})
	a.rutasOrdenador(mux, en)
	en("POST /api/salir", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if err := leerCuerpo(r, &struct{}{}); err != nil {
			return nil, err
		}
		time.AfterFunc(300*time.Millisecond, a.salir)
		return nil, nil
	})
	en("/api/", func(http.ResponseWriter, *http.Request) (any, error) { return nil, errHTTP{404, "No existe."} })
	return a.guardia(mux)
}

// Comprobaciones comunes: que la orden venga de nuestra propia página y, si hay ficha, que la traiga.
func (a *App) guardia(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := w.Header()
		c.Set("Cache-Control", "no-store")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		maq, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			maq = r.Host
		}
		// Solo por nombre local o por IP: un dominio ajeno que apunte aquí queda fuera.
		if maq != "localhost" && net.ParseIP(strings.Trim(maq, "[]")) == nil {
			http.Error(w, "Dirección no permitida.", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, `{"error":"Origen no permitido."}`, 403)
			return
		}
		if a.ficha != "" {
			igual := func(x string) bool { return subtle.ConstantTimeCompare([]byte(x), []byte(a.ficha)) == 1 }
			if igual(r.URL.Query().Get("ficha")) {
				http.SetCookie(w, &http.Cookie{Name: "ficha", Value: a.ficha, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			if k, err := r.Cookie("ficha"); err != nil || !igual(k.Value) {
				http.Error(w, "Falta la ficha.", 403)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func (a *App) eventos(w http.ResponseWriter, r *http.Request) {
	f, ok := w.(http.Flusher)
	if !ok {
		return
	}
	c := make(chan []byte, 256)
	a.muOyentes.Lock()
	a.oyentes[c] = true
	a.muOyentes.Unlock()
	defer func() {
		a.muOyentes.Lock()
		delete(a.oyentes, c)
		a.muOyentes.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "retry: 1500\n\n")
	f.Flush()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case <-t.C:
			io.WriteString(w, ": \n\n")
		case m, ok := <-c:
			if !ok {
				return
			}
			w.Write(m)
		}
		f.Flush()
	}
}

func enMarkdown(c *Conversacion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s, %s\n", c.Tema, modos[c.Modo].Nombre, c.Creada[:min(10, len(c.Creada))])
	for _, m := range c.Mensajes {
		switch m.De {
		case "repaso":
			if len(m.Cambios) > 0 {
				fmt.Fprintf(&b, "\n> **%s apunta:**\n", m.Nombre)
				for _, x := range m.Cambios {
					fmt.Fprintf(&b, "> - (%s) %s\n", x.Tipo, x.Texto)
				}
			}
		case "ordenador":
			fmt.Fprintf(&b, "\n```\n%s\n```\n", m.Texto)
		case "mod":
			fmt.Fprintf(&b, "\n**Moderador:** %s\n", m.Texto)
		default:
			fmt.Fprintf(&b, "\n**%s:** %s\n", m.Nombre, m.Texto)
		}
	}
	return b.String()
}
