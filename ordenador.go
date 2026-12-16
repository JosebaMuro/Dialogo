package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// El ordenador compartido de una conversación: una carpeta y un sitio donde ejecutar Python y JavaScript.
//
// Los archivos se manejan con os.Root, que no deja salir de la carpeta ni con «..» ni con enlaces.
// Los programas no corren en este proceso ni en el sistema. Los de Python van aislados en WebAssembly
// (python.go). Los de JavaScript los ejecuta la pantalla abierta, en un marco aislado del navegador
// sin red ni acceso a Diálogo (web/ejecutor.html).

const (
	maxPasos       = 5 // usos seguidos del ordenador en un mismo turno
	maxArchivos    = 100
	maxArchivo     = 200_000
	maxTotal       = 5_000_000
	maxRespuesta   = 3000 // lo que se enseña a los agentes de cada resultado
	esperaPantalla = 20 * time.Second
)

type Archivo struct {
	Nombre string `json:"nombre"`
	Bytes  int64  `json:"bytes"`
}

type Accion struct {
	Orden, Nombre, Texto string
	Cortado              bool
}

type Ordenador struct{ dir, conv string }

func (a *App) ordenador(conv string) *Ordenador {
	return &Ordenador{dir: filepath.Join(a.dir, "ordenadores", conv), conv: conv}
}

var (
	reAccion  = regexp.MustCompile("(?i)^\\s*```+\\s*(?:[\\w+#]+\\s+)?(archivo|leer|ejecutar|borrar)\\s+[`\"']?([^`\"']+?)[`\"']?\\s*$")
	reCierre  = regexp.MustCompile("^\\s*```+\\s*$")
	reNombre  = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}._ -]*(/[\p{L}\p{N}_][\p{L}\p{N}._ -]*){0,4}$`)
	errNombre = errors.New("nombre no válido: usa letras, números, puntos, guiones y carpetas, como datos/lista.txt")
)

func leerAcciones(texto string) []Accion {
	var out []Accion
	ls := strings.Split(strings.ReplaceAll(texto, "\r\n", "\n"), "\n")
	for i := 0; i < len(ls) && len(out) < 10; i++ {
		m := reAccion.FindStringSubmatch(ls[i])
		if m == nil {
			continue
		}
		a := Accion{Orden: strings.ToLower(m[1]), Nombre: strings.TrimPrefix(strings.TrimSpace(m[2]), "./"), Cortado: true}
		j := i + 1
		for ; j < len(ls); j++ {
			if reCierre.MatchString(ls[j]) {
				a.Cortado = false
				break
			}
			if a.Orden != "archivo" && reAccion.MatchString(ls[j]) {
				j-- // olvidó cerrar el bloque anterior
				break
			}
		}
		if a.Orden == "archivo" {
			a.Texto = strings.Join(ls[i+1:min(j, len(ls))], "\n") + "\n"
		}
		out = append(out, a)
		i = j
	}
	return out
}

// En los mensajes antiguos basta con saber que se guardó el archivo.
func resumirArchivos(texto string) string {
	if !strings.Contains(strings.ToLower(texto), "archivo ") {
		return texto
	}
	var out []string
	ls := strings.Split(texto, "\n")
	for i := 0; i < len(ls); i++ {
		m := reAccion.FindStringSubmatch(ls[i])
		if m == nil || !strings.EqualFold(m[1], "archivo") {
			out = append(out, ls[i])
			continue
		}
		for i++; i < len(ls) && !reCierre.MatchString(ls[i]); i++ {
		}
		out = append(out, "(guardó "+m[2]+")")
	}
	return strings.Join(out, "\n")
}

func (o *Ordenador) raiz() (*os.Root, error) {
	if err := os.MkdirAll(o.dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(o.dir)
}

func (o *Ordenador) lista() []Archivo {
	out := []Archivo{}
	filepath.WalkDir(o.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if i, err := d.Info(); err == nil {
			r, _ := filepath.Rel(o.dir, p)
			out = append(out, Archivo{filepath.ToSlash(r), i.Size()})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Nombre < out[j].Nombre })
	return out
}

func comprobarNombre(n string) error {
	if len(n) > 120 || !reNombre.MatchString(n) || !filepath.IsLocal(filepath.FromSlash(n)) {
		return errNombre
	}
	return nil
}

func (o *Ordenador) leer(n string) ([]byte, error) {
	if err := comprobarNombre(n); err != nil {
		return nil, err
	}
	r, err := o.raiz()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(filepath.FromSlash(n))
	if err != nil {
		return nil, errors.New("no existe")
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil || !i.Mode().IsRegular() {
		return nil, errors.New("no es un archivo")
	}
	return io.ReadAll(io.LimitReader(f, maxTotal))
}

func (o *Ordenador) guardar(n string, b []byte, tope int) error {
	if err := comprobarNombre(n); err != nil {
		return err
	}
	if len(b) > tope {
		return fmt.Errorf("demasiado grande: máximo %d KB", tope/1000)
	}
	total, cuantos := int64(len(b)), 1
	for _, a := range o.lista() {
		if a.Nombre != n {
			total, cuantos = total+a.Bytes, cuantos+1
		}
	}
	if total > maxTotal || cuantos > maxArchivos {
		return fmt.Errorf("no cabe: máximo %d archivos y %d MB en total", maxArchivos, maxTotal/1_000_000)
	}
	r, err := o.raiz()
	if err != nil {
		return err
	}
	defer r.Close()
	partes := strings.Split(n, "/")
	for i := 1; i < len(partes); i++ {
		if err := r.Mkdir(filepath.Join(partes[:i]...), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return errors.New("no se puede crear la carpeta")
		}
	}
	f, err := r.OpenFile(filepath.FromSlash(n), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return errors.New("no se puede guardar ahí")
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Close())
}

func (o *Ordenador) borrar(n string) error {
	if err := comprobarNombre(n); err != nil {
		return err
	}
	r, err := o.raiz()
	if err != nil {
		return err
	}
	defer r.Close()
	if r.Remove(filepath.FromSlash(n)) != nil {
		return errors.New("no existe")
	}
	return nil
}

func (o *Ordenador) vaciar() error { return os.RemoveAll(o.dir) }

func recortar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxRespuesta {
		return s
	}
	a, b := maxRespuesta*2/3, len(s)-maxRespuesta/3
	for a > 0 && !utf8.RuneStart(s[a]) {
		a--
	}
	for b < len(s) && !utf8.RuneStart(s[b]) {
		b++
	}
	return s[:a] + "\n[…recortado…]\n" + s[b:]
}

// --- Ejecución en la pantalla ---

type resultado struct {
	Salida   string
	Error    string
	Escritos map[string]string
}

var (
	muEjecuciones sync.Mutex
	ejecuciones   = map[string]chan resultado{}
)

func (o *Ordenador) ejecutar(ctx context.Context, n string, emitir func(any) bool) string {
	if _, err := o.leer(n); err != nil {
		return err.Error()
	}
	if strings.HasSuffix(strings.ToLower(n), ".py") {
		return o.ejecutarPython(ctx, n)
	}
	if l := strings.ToLower(n); !strings.HasSuffix(l, ".js") && !strings.HasSuffix(l, ".mjs") && !strings.HasSuffix(l, ".cjs") {
		return "solo se pueden ejecutar programas .py y .js"
	}
	archivos := map[string]string{}
	for _, a := range o.lista() {
		if b, err := o.leer(a.Nombre); err == nil && utf8.Valid(b) {
			archivos[a.Nombre] = string(b)
		}
	}
	id, c := nuevoID(), make(chan resultado, 1)
	muEjecuciones.Lock()
	ejecuciones[id] = c
	muEjecuciones.Unlock()
	defer func() {
		muEjecuciones.Lock()
		delete(ejecuciones, id)
		muEjecuciones.Unlock()
	}()
	if !emitir(map[string]any{"id": id, "conversacion": o.conv, "principal": n, "archivos": archivos}) {
		return "no se ha podido ejecutar: la pantalla de Diálogo está cerrada y es la que ejecuta JavaScript. Usa Python o sigue sin ejecutar y di que falta probarlo"
	}
	select {
	case <-ctx.Done():
		return "se interrumpió"
	case <-time.After(esperaPantalla):
		return "no ha contestado a tiempo. Puede que la pantalla de Diálogo esté en segundo plano"
	case r := <-c:
		var out []string
		if t := recortar(r.Salida); t != "" {
			out = append(out, t)
		}
		var ns []string
		for n := range r.Escritos {
			ns = append(ns, n)
		}
		sort.Strings(ns)
		for _, n := range ns {
			if err := o.guardar(n, []byte(r.Escritos[n]), maxArchivo); err != nil {
				out = append(out, fmt.Sprintf("No se guardó %s: %v.", n, err))
			} else {
				out = append(out, "Guardó "+n+".")
			}
		}
		if r.Error != "" {
			out = append(out, "ERROR: "+recortar(r.Error))
		}
		if len(out) == 0 {
			return "terminó sin escribir nada"
		}
		return strings.Join(out, "\n")
	}
}

func (o *Ordenador) hacer(ctx context.Context, as []Accion, emitir func(any) bool) string {
	var out []string
	di := func(f string, x ...any) { out = append(out, fmt.Sprintf(f, x...)) }
	for _, a := range as {
		switch a.Orden {
		case "archivo":
			if a.Cortado {
				di("%s no se ha guardado: el bloque no llegó a cerrarse. Divide el trabajo en archivos más cortos.", a.Nombre)
			} else if err := o.guardar(a.Nombre, []byte(a.Texto), maxArchivo); err != nil {
				di("%s no se ha guardado: %v.", a.Nombre, err)
			} else {
				di("%s guardado.", a.Nombre)
			}
		case "leer":
			if b, err := o.leer(a.Nombre); err != nil {
				di("%s: %v.", a.Nombre, err)
			} else if !utf8.Valid(b) {
				di("%s no es texto.", a.Nombre)
			} else {
				di("Contenido de %s:\n%s", a.Nombre, recortar(string(b)))
			}
		case "borrar":
			if err := o.borrar(a.Nombre); err != nil {
				di("%s: %v.", a.Nombre, err)
			} else {
				di("%s borrado.", a.Nombre)
			}
		case "ejecutar":
			di("Al ejecutar %s:\n%s", a.Nombre, o.ejecutar(ctx, a.Nombre, emitir))
		}
	}
	return strings.Join(out, "\n\n")
}

// --- HTTP ---

func (a *App) rutasOrdenador(mux *http.ServeMux, en func(string, respuesta)) {
	de := func(r *http.Request) (*Ordenador, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s, err := a.abrir(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return a.ordenador(s.conv.ID), nil
	}
	cambio := func(o *Ordenador) (any, error) {
		l := o.lista()
		a.emitir("ordenador", map[string]any{"conversacion": o.conv, "archivos": l})
		return l, nil
	}
	en("GET /api/conversaciones/{id}/archivos", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		o, err := de(r)
		if err != nil {
			return nil, err
		}
		return o.lista(), nil
	})
	en("GET /api/conversaciones/{id}/archivos/{nombre...}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		o, err := de(r)
		if err != nil {
			return nil, err
		}
		b, err := o.leer(r.PathValue("nombre"))
		if err != nil {
			return nil, errHTTP{404, "Ese archivo no existe."}
		}
		if !utf8.Valid(b) {
			return nil, mal("Ese archivo no es texto: descárgalo para verlo.")
		}
		return map[string]string{"texto": string(b)}, nil
	})
	en("PUT /api/conversaciones/{id}/archivos/{nombre...}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		o, err := de(r)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxTotal))
		if err != nil {
			return nil, errHTTP{413, "El archivo es demasiado grande: máximo 5 MB."}
		}
		if err := o.guardar(r.PathValue("nombre"), b, maxTotal); err != nil {
			return nil, mal("%s: %v.", r.PathValue("nombre"), err)
		}
		return cambio(o)
	})
	en("DELETE /api/conversaciones/{id}/archivos/{nombre...}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		o, err := de(r)
		if err != nil {
			return nil, err
		}
		if err := o.borrar(r.PathValue("nombre")); err != nil {
			return nil, errHTTP{404, "Ese archivo no existe."}
		}
		return cambio(o)
	})
	mux.HandleFunc("GET /api/conversaciones/{id}/ordenador.zip", func(w http.ResponseWriter, r *http.Request) {
		o, err := de(r)
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="ordenador.zip"`)
		z := zip.NewWriter(w)
		for _, x := range o.lista() {
			if b, err := o.leer(x.Nombre); err == nil {
				if e, err := z.Create(x.Nombre); err == nil {
					e.Write(b)
				}
			}
		}
		z.Close()
	})
	en("POST /api/ejecuciones/{eid}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var b resultado
		if err := leerCuerpoDe(r, &b, maxTotal); err != nil {
			return nil, err
		}
		muEjecuciones.Lock()
		c := ejecuciones[r.PathValue("eid")]
		muEjecuciones.Unlock()
		if c != nil {
			select {
			case c <- b:
			default: // otra pantalla contestó antes
			}
		}
		return nil, nil
	})
}
