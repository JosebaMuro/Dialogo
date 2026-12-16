package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/experimental/sysfs"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// Python para el ordenador compartido: CPython compilado a WebAssembly, dentro de wazero.
//
// El programa no recibe ninguna carpeta del equipo: ve una copia en memoria de los archivos de la
// conversación (memfs.go) y nada más. Tampoco tiene red, procesos ni variables de entorno. Corre en
// un proceso aparte de Diálogo, que se puede matar si se cuelga y devuelve la memoria al acabar.

const (
	versionPython = "3.13.17"
	tiempoPython  = 20 * time.Second
	tiempoLento   = 90 * time.Second // interpretado, solo cargar algunos módulos pasa de 20 segundos
	tiempoPrimero = 5 * time.Minute  // la primera vez hay que traducirlo al procesador del equipo
	memoriaPython = 256              // MB
	textoPython   = 100_000
)

// python/python.zip lo prepara construir.sh. Sin él, Diálogo funciona igual pero sin Python.
//
//go:embed python
var archivosPython embed.FS

func zipPython() (*zip.Reader, error) {
	b, err := archivosPython.ReadFile("python/python.zip")
	if err != nil {
		return nil, errors.New("esta compilación de Diálogo no lleva Python")
	}
	return zip.NewReader(bytes.NewReader(b), int64(len(b)))
}

type encargoPython struct {
	Principal string
	Archivos  map[string][]byte
	Cache     string
	Lento     bool // interpretar en vez de compilar, por si el equipo no lo permite
}

type salidaPython struct {
	Listo    bool // ya está traducido: empieza a contar el tiempo
	Salida   string
	Error    string
	Escritos map[string][]byte
	Borrados []string
}

var (
	muPython    sync.Mutex // de uno en uno: cada programa puede gastar bastante memoria
	lentoPython bool
)

func (o *Ordenador) ejecutarPython(ctx context.Context, n string) string {
	archivos := map[string][]byte{}
	for _, a := range o.lista() {
		if b, err := o.leer(a.Nombre); err == nil {
			archivos[a.Nombre] = b
		}
	}
	muPython.Lock()
	defer muPython.Unlock()
	e := encargoPython{Principal: n, Archivos: archivos, Cache: filepath.Join(filepath.Dir(filepath.Dir(o.dir)), "python"), Lento: lentoPython}
	r, err := lanzarPython(ctx, e)
	if errors.Is(err, errPythonRoto) && !e.Lento && ctx.Err() == nil {
		e.Lento = true
		if r, err = lanzarPython(ctx, e); err == nil {
			lentoPython = true
		}
	}
	if ctx.Err() != nil {
		return "se interrumpió"
	}
	if err != nil {
		return "no se ha podido ejecutar: " + err.Error()
	}
	var out []string
	if t := recortar(r.Salida); t != "" {
		out = append(out, t)
	}
	// Primero se borra, por si hace falta el sitio.
	sort.Strings(r.Borrados)
	for _, x := range r.Borrados {
		if o.borrar(x) == nil {
			out = append(out, "Borró "+x+".")
		}
	}
	var ns []string
	for x := range r.Escritos {
		ns = append(ns, x)
	}
	sort.Strings(ns)
	for i, x := range ns {
		if i == maxArchivos {
			out = append(out, "Hay más archivos, pero no caben.")
			break
		}
		if err := o.guardar(x, r.Escritos[x], maxTotal); err != nil {
			out = append(out, fmt.Sprintf("No se guardó %.120s: %v.", x, err))
		} else {
			out = append(out, "Guardó "+x+".")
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

var errPythonRoto = errors.New("Python se cerró de golpe")

func lanzarPython(ctx context.Context, e encargoPython) (salidaPython, error) {
	var r salidaPython
	exe, err := os.Executable()
	if err != nil {
		return r, err
	}
	j, err := json.Marshal(e)
	if err != nil {
		return r, err
	}
	ctx, parar := context.WithCancel(ctx)
	defer parar()
	c := exec.CommandContext(ctx, exe, "-ejecutar-python")
	c.Stdin = bytes.NewReader(j)
	c.WaitDelay = 2 * time.Second
	c.Env = []string{} // solo lo que Windows necesita para arrancar un proceso
	if v := os.Getenv("SystemRoot"); v != "" {
		c.Env = append(c.Env, "SystemRoot="+v)
	}
	tubo, err := c.StdoutPipe()
	if err != nil {
		return r, err
	}
	if err := c.Start(); err != nil {
		return r, err
	}
	tarde, tope := false, tiempoPython
	if e.Lento {
		tope = tiempoLento
	}
	var mu sync.Mutex
	t := time.AfterFunc(tiempoPrimero, func() { mu.Lock(); tarde = true; mu.Unlock(); parar() })
	defer t.Stop()
	d, acabado := json.NewDecoder(bufio.NewReader(tubo)), false
	for !acabado {
		var x salidaPython
		if d.Decode(&x) != nil {
			break
		}
		if x.Listo {
			t.Reset(tope)
		} else {
			r, acabado = x, true
		}
	}
	c.Wait()
	mu.Lock()
	defer mu.Unlock()
	switch {
	case acabado:
		return r, nil
	case tarde:
		return salidaPython{Error: fmt.Sprintf("Tardó más de %d segundos y se ha parado. Puede tener un bucle sin fin. No se ha guardado nada.", int(tope.Seconds()))}, nil
	}
	return r, errPythonRoto
}

// --- El proceso aparte ---

type salidaTexto struct {
	mu sync.Mutex
	b  bytes.Buffer
}

// Lo que sobra se descarta, pero los errores, que llegan al final, siempre tienen sitio.
type tuboTexto struct {
	*salidaTexto
	tope int
}

func (t tuboTexto) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if libre := t.tope - t.b.Len(); libre > 0 {
		t.b.Write(p[:min(len(p), libre)])
	}
	return len(p), nil
}

func procesoPython() {
	time.AfterFunc(tiempoPrimero+tiempoLento, func() { os.Exit(3) }) // por si Diálogo ya no está
	var e encargoPython
	if err := json.NewDecoder(os.Stdin).Decode(&e); err != nil {
		os.Exit(2)
	}
	out := json.NewEncoder(os.Stdout)
	r, err := correrPython(e, func() { out.Encode(salidaPython{Listo: true}) })
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if out.Encode(r) != nil {
		os.Exit(1)
	}
}

func correrPython(e encargoPython, listo func()) (r salidaPython, err error) {
	ctx := context.Background()
	z, err := zipPython()
	if err != nil {
		return r, err
	}
	wasm, err := fs.ReadFile(z, "python.wasm")
	if err != nil {
		return r, err
	}
	conf := wazero.NewRuntimeConfig()
	if e.Lento {
		conf = wazero.NewRuntimeConfigInterpreter()
	} else if runtime.GOOS == "android" && runtime.GOARCH == "arm64" {
		conf = wazero.NewRuntimeConfigCompiler() // es Linux, pero wazero no lo reconoce solo
	}
	if c, err := wazero.NewCompilationCacheWithDir(e.Cache); err == nil {
		defer c.Close(ctx)
		conf = conf.WithCompilationCache(c)
	}
	rt := wazero.NewRuntimeWithConfig(ctx, conf.WithMemoryLimitPages(memoriaPython*16))
	defer rt.Close(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return r, err
	}
	m, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return r, err
	}
	biblioteca := nuevaMemFS(0)
	for _, f := range z.File {
		if n, ok := strings.CutPrefix(f.Name, "lib/"); ok && !f.FileInfo().IsDir() {
			biblioteca.ponerVago(n, int64(f.UncompressedSize64), func() []byte {
				b, _ := fs.ReadFile(z, f.Name)
				return b
			})
		}
	}
	biblioteca.soloLeer = true
	trabajo := nuevaMemFS(2 * maxTotal)
	for n, b := range e.Archivos {
		trabajo.poner(n, b)
	}

	montaje := wazero.NewFSConfig().(sysfs.FSConfig).WithSysFSMount(trabajo, "/")
	montaje = montaje.(sysfs.FSConfig).WithSysFSMount(biblioteca, "/.python/lib")
	var t salidaTexto
	listo()
	_, err = rt.InstantiateModule(ctx, m, wazero.NewModuleConfig().WithName("").
		WithArgs("python", "-B", "-u", "/"+e.Principal).
		WithEnv("PYTHONHOME", "/.python").WithEnv("PYTHONUTF8", "1").
		WithFSConfig(montaje).WithRandSource(rand.Reader).
		WithStdout(tuboTexto{&t, textoPython}).WithStderr(tuboTexto{&t, textoPython * 2}).
		WithSysWalltime().WithSysNanotime().WithSysNanosleep())
	r.Salida = strings.ToValidUTF8(t.b.String(), "�")
	var salir *sys.ExitError
	if errors.As(err, &salir) {
		if c := salir.ExitCode(); c != 0 {
			r.Error = fmt.Sprintf("el programa terminó con el código %d", c)
		}
	} else if err != nil {
		r.Error, _, _ = strings.Cut(err.Error(), "\n")
	}
	r.Escritos, r.Borrados = trabajo.resultado(e.Archivos)
	return r, nil
}

func rutaLimpia(p string) string { return strings.TrimPrefix(path.Clean("/"+p), "/") }
