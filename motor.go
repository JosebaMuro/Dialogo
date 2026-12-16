package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// El motor local: elige entre las compilaciones oficiales de llama.cpp la que más corre en este equipo.
//
// Cada «variante» es una compilación más la forma de arrancarla. Se prueban todas las que
// encajan con el hardware, se mide un turno típico con el modelo elegido y gana la más rápida
// que además responda bien. Si la ganadora falla otro día, se pasa a la siguiente.

type Variante struct {
	ID       string            `json:"id"`
	Nombre   string            `json:"nombre"`
	Ficheros []string          `json:"-"` // el primero da nombre a la carpeta
	Args     []string          `json:"-"`
	Entorno  map[string]string `json:"-"`
	Pequeno  bool              `json:"-"` // solo admite contextos cortos (NPU de Intel)
	Usa      string            `json:"-"` // prefijo del dispositivo que el motor debe encontrar; vacío en la CPU
	MB       int               `json:"mb"`
	Falta    int               `json:"falta"` // MB por descargar
}

func variantes(e Equipo) []Variante {
	var v []Variante
	p := func(s string) string { return "llama-" + versionMotor + "-bin-" + s }
	add := func(id, nombre string, args []string, env map[string]string, fs ...string) {
		v = append(v, Variante{ID: id, Nombre: nombre, Ficheros: fs, Args: args, Entorno: env})
	}
	sinGPU := []string{"--device", "none"}
	vino := func(d string) map[string]string { return map[string]string{"GGML_OPENVINO_DEVICE": d} }
	hayGPU := len(e.GPUs) > 0
	switch e.Sistema {
	case "android/arm64":
		if e.tiene("qualcomm") {
			add("hexagon", "NPU Hexagon", []string{"--device", "HTP0", "-ngl", "all"}, nil, "snapdragon")
			add("adreno", "GPU Adreno (OpenCL)", []string{"--device", "GPUOpenCL", "-ngl", "all"}, nil, "snapdragon")
		}
		add("cpu", "CPU", nil, nil, "cpu")
		if e.Hilos > 4 {
			add("cpu4", "CPU, 4 núcleos", []string{"-t", "4"}, nil, "cpu")
		}
	case "windows/amd64":
		if e.tiene("nvidia") {
			// CUDA 13 ya no admite las generaciones anteriores a Turing (compute 7.5).
			if e.CUDA >= 13 && e.Compute >= 7.5 {
				add("cuda13", "NVIDIA CUDA 13", nil, nil, p("win-cuda-13.5-x64.zip"), "cudart-llama-bin-win-cuda-13.5-x64.zip")
			} else if e.CUDA >= 12 {
				add("cuda12", "NVIDIA CUDA 12", nil, nil, p("win-cuda-12.4-x64.zip"), "cudart-llama-bin-win-cuda-12.4-x64.zip")
			}
		}
		if e.tiene("amd") {
			add("rocm", "AMD ROCm", nil, nil, p("win-rocm-10.0-x64.zip"))
		}
		if e.tiene("intel") {
			add("sycl", "Intel SYCL", nil, nil, p("win-sycl-x64.zip"))
			add("openvino", "Intel OpenVINO (GPU)", nil, vino("GPU"), p("win-openvino-2026.5.1-x64.zip"))
		}
		if strings.Contains(e.NPU, "Intel") {
			add("openvino-npu", "Intel OpenVINO (NPU)", []string{"--kv-unified"}, vino("NPU"), p("win-openvino-2026.5.1-x64.zip"))
			v[len(v)-1].Pequeno = true
		}
		if hayGPU {
			add("vulkan", "Vulkan", nil, nil, p("win-vulkan-x64.zip"))
			add("cpu", "CPU", sinGPU, nil, p("win-vulkan-x64.zip"))
		} else {
			add("cpu", "CPU", nil, nil, p("win-cpu-x64.zip"))
		}
	case "windows/arm64":
		if e.tiene("nvidia") && e.CUDA >= 13 {
			add("cuda13", "NVIDIA CUDA 13", nil, nil, p("win-cuda-13.5-arm64.zip"), "cudart-llama-bin-win-cuda-13.5-arm64.zip")
		}
		if e.tiene("qualcomm") {
			add("adreno", "GPU Adreno (OpenCL)", nil, nil, p("win-opencl-adreno-arm64.zip"))
		}
		add("vulkan", "Vulkan", nil, nil, p("win-vulkan-arm64.zip"))
		add("cpu", "CPU", nil, nil, p("win-cpu-arm64.zip"))
	case "linux/amd64":
		if e.tiene("nvidia") {
			if e.CUDA >= 13 && e.Compute >= 7.5 {
				add("cuda13", "NVIDIA CUDA 13", nil, nil, p("ubuntu-cuda-13.5-x64.tar.gz"), "cudart-"+p("ubuntu-cuda-13.5-x64.tar.gz"))
			} else if e.CUDA >= 12 {
				add("cuda12", "NVIDIA CUDA 12", nil, nil, p("ubuntu-cuda-12.8-x64.tar.gz"), "cudart-"+p("ubuntu-cuda-12.8-x64.tar.gz"))
			}
		}
		if e.tiene("amd") && e.ROCm != "" { // el paquete de Linux necesita ROCm instalado en el sistema
			add("rocm", "AMD ROCm", nil, nil, p("ubuntu-rocm-10.0-x64.tar.gz"))
		}
		if e.tiene("intel") {
			if e.OneAPI != "" { // igual que ROCm: hace falta oneAPI
				add("sycl", "Intel SYCL", nil, nil, p("ubuntu-sycl-fp16-x64.tar.gz"))
			}
			add("openvino", "Intel OpenVINO (GPU)", nil, vino("GPU"), p("ubuntu-openvino-2026.5.1-x64.tar.gz"))
		}
		if strings.Contains(e.NPU, "Intel") {
			add("openvino-npu", "Intel OpenVINO (NPU)", []string{"--kv-unified"}, vino("NPU"), p("ubuntu-openvino-2026.5.1-x64.tar.gz"))
			v[len(v)-1].Pequeno = true
		}
		if hayGPU {
			add("vulkan", "Vulkan", nil, nil, p("ubuntu-vulkan-x64.tar.gz"))
			add("cpu", "CPU", sinGPU, nil, p("ubuntu-vulkan-x64.tar.gz"))
		} else {
			add("cpu", "CPU", nil, nil, p("ubuntu-x64.tar.gz"))
		}
	case "linux/arm64":
		if e.tiene("nvidia") && e.CUDA >= 13 {
			add("cuda13", "NVIDIA CUDA 13", nil, nil, p("ubuntu-cuda-13.5-arm64.tar.gz"), "cudart-"+p("ubuntu-cuda-13.5-arm64.tar.gz"))
		}
		if e.tiene("qualcomm") {
			add("hexagon", "NPU Hexagon", []string{"--device", "HTP0", "-ngl", "all"}, nil, p("linux-arm64-snapdragon.tar.gz"))
			add("adreno", "GPU Adreno (OpenCL)", []string{"--device", "GPUOpenCL", "-ngl", "all"}, nil, p("linux-arm64-snapdragon.tar.gz"))
		}
		add("vulkan", "Vulkan", nil, nil, p("ubuntu-vulkan-arm64.tar.gz"))
		add("cpu", "CPU", sinGPU, nil, p("ubuntu-vulkan-arm64.tar.gz"))
	}
	usa := map[string]string{"cuda13": "CUDA", "cuda12": "CUDA", "rocm": "ROCm", "sycl": "SYCL", "openvino": "OPENVINO", "openvino-npu": "OPENVINO", "vulkan": "Vulkan", "adreno": "GPUOpenCL", "hexagon": "HTP"}
	for i := range v {
		v[i].Usa = usa[v[i].ID]
		for _, f := range v[i].Ficheros {
			v[i].MB += paquetes[f].MB
		}
	}
	return v
}

// Las genéricas pesan poco y valen para todo; el resto son específicas de cada fabricante.
func (v Variante) especifica() bool { return v.MB > 35 }

type Medida struct {
	Variante string  `json:"variante"`
	Nombre   string  `json:"nombre"`
	Lee      float64 `json:"lee"`     // tokens por segundo leyendo
	Escribe  float64 `json:"escribe"` // tokens por segundo escribiendo
	Turno    float64 `json:"turno"`   // segundos que costaría un turno típico
	Acierta  bool    `json:"acierta"`
	Error    string  `json:"error,omitempty"`
}

type Medicion struct {
	Firma    string   `json:"firma"`
	Version  string   `json:"version"`
	Bytes    int64    `json:"bytes"`
	Completa bool     `json:"completa"`
	Orden    []Medida `json:"orden"` // de mejor a peor
}

type Motor struct {
	app    *App
	dir    string
	equipo Equipo
	listo  chan struct{} // se cierra al acabar de detectar el hardware

	turno sync.Mutex // una sola preparación, medición o arranque a la vez

	mu       sync.Mutex
	procs    map[string]*Proceso
	cancelar context.CancelFunc
	fase     Fase
	datos    struct {
		Mediciones map[string]Medicion `json:"mediciones"`
		Rutas      []string            `json:"rutas"`
	}
}

type Fase struct {
	Activa bool    `json:"activa"`
	Texto  string  `json:"texto"`
	Avance float64 `json:"avance"` // 0 a 1, o -1 si no se sabe
	Error  string  `json:"error,omitempty"`
}

type Proceso struct {
	modelo, variante, url, clave string
	bytes                        int64
	cmd                          *exec.Cmd
	fin                          chan struct{}
	registro                     *cola
}

// Últimas líneas que ha escrito el motor, para explicar un fallo.
type cola struct {
	mu sync.Mutex
	b  []byte
	f  io.Writer
}

func (c *cola) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.f != nil {
		c.f.Write(p)
	}
	c.b = append(c.b, p...)
	if len(c.b) > 8192 {
		c.b = append([]byte{}, c.b[len(c.b)-8192:]...)
	}
	return len(p), nil
}

func (c *cola) error() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ls := strings.Split(strings.TrimSpace(string(c.b)), "\n")
	for i, x := range ls { // el primer error suele ser la causa; los demás, sus consecuencias
		l := strings.ToLower(x)
		for _, s := range []string{"error", "fail", "cannot", "unable", "not available", "not found"} {
			if strings.Contains(l, s) {
				if strings.HasSuffix(strings.TrimSpace(x), ":") && i+1 < len(ls) { // la causa va en la línea siguiente
					x += " " + ls[i+1]
				}
				return limpio(x, 200)
			}
		}
	}
	return limpio(ls[len(ls)-1], 200)
}

func nuevoMotor(a *App) (*Motor, error) {
	m := &Motor{app: a, dir: filepath.Join(a.dir, "motor"), procs: map[string]*Proceso{}, listo: make(chan struct{})}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, err
	}
	if err := leerJSON(filepath.Join(m.dir, "mediciones.json"), &m.datos); err != nil {
		return nil, err
	}
	if m.datos.Mediciones == nil {
		m.datos.Mediciones = map[string]Medicion{}
	}
	m.matarHuerfanos()
	a.motor = m // antes de detectar, que ya avisa a la pantalla
	go func() { m.equipo = detectar(); close(m.listo); m.avisar() }()
	return m, nil
}

func (m *Motor) guardar() {
	m.app.apuntar(escribirJSON(filepath.Join(m.dir, "mediciones.json"), m.datos))
}

func (m *Motor) avisar() { m.app.emitir("motor", m.resumen()) }

func (m *Motor) poner(texto string, avance float64) {
	m.mu.Lock()
	m.fase = Fase{Activa: true, Texto: texto, Avance: avance}
	f := m.fase
	m.mu.Unlock()
	m.app.emitir("fase", f)
}

func (m *Motor) acabar(err error) {
	m.mu.Lock()
	m.fase = Fase{}
	if err != nil && !errors.Is(err, context.Canceled) {
		m.fase.Error = err.Error()
	}
	f := m.fase
	m.mu.Unlock()
	m.app.emitir("fase", f)
	m.avisar()
}

func (m *Motor) detectado() bool {
	select {
	case <-m.listo:
		return true
	default:
		return false
	}
}

func (m *Motor) resumen() map[string]any {
	r := map[string]any{"detectado": m.detectado(), "modelos": m.app.modelosLocales(), "catalogo": catalogo, "carpeta": m.app.carpetasModelos()[0], "version": versionMotor}
	m.mu.Lock()
	r["fase"], r["rutas"] = m.fase, append([]string{}, m.datos.Rutas...)
	med := map[string]Medicion{}
	for k, v := range m.datos.Mediciones {
		med[k] = v
	}
	en := map[string]string{}
	for k, p := range m.procs {
		en[k] = p.variante
	}
	m.mu.Unlock()
	r["mediciones"], r["enMarcha"] = med, en
	if m.detectado() {
		r["equipo"], r["variantes"] = m.equipo, m.variantes()
	}
	return r
}

func (m *Motor) variantes() []Variante {
	vs := variantes(m.equipo)
	for i := range vs {
		if runtime.GOOS != "android" && !m.instalada(vs[i]) {
			vs[i].Falta = vs[i].MB
		}
	}
	return vs
}

// --- Instalación ---

func (m *Motor) carpeta(v Variante) string {
	n := strings.TrimSuffix(strings.TrimSuffix(v.Ficheros[0], ".zip"), ".tar.gz")
	return filepath.Join(m.dir, versionMotor, n)
}

func (m *Motor) instalada(v Variante) bool {
	_, err := os.Stat(filepath.Join(m.carpeta(v), "completo"))
	return err == nil
}

func (m *Motor) instalar(ctx context.Context, v Variante) error {
	if m.instalada(v) {
		return nil
	}
	dir := m.carpeta(v)
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if runtime.GOOS == "android" {
		m.poner("Preparando el motor de "+v.Nombre, -1)
		if err := extraerAPK(os.Getenv("DIALOGO_APK"), "assets/motor/"+v.Ficheros[0]+"/", tmp); err != nil {
			return err
		}
	} else {
		for _, f := range v.Ficheros {
			p, ok := paquetes[f]
			if !ok {
				return fmt.Errorf("falta la suma de %s", f)
			}
			texto := fmt.Sprintf("Descargando el motor %s (%d MB)", v.Nombre, v.MB)
			m.poner(texto, 0)
			arch := filepath.Join(m.dir, f)
			if err := descargar(ctx, urlMotor+f, arch, p.SHA256, func(a, b int64) { m.poner(texto, float64(a)/float64(max(b, 1))) }); err != nil {
				return err
			}
			m.poner("Instalando el motor "+v.Nombre, -1)
			err := extraer(arch, tmp)
			os.Remove(arch)
			if err != nil {
				return err
			}
		}
	}
	if err := juntar(tmp); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "completo"), nil, 0o600); err != nil {
		return err
	}
	os.RemoveAll(dir)
	return os.Rename(tmp, dir)
}

// Cada paquete ordena sus carpetas a su manera; con todo en una sola, las bibliotecas se encuentran entre sí.
func juntar(dir string) error {
	var mover []string
	err := filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() && filepath.Dir(p) != dir {
			mover = append(mover, p)
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, p := range mover {
		// Las subcarpetas de datos (como las de ROCm) se quedan donde las espera su biblioteca.
		rel, _ := filepath.Rel(dir, p)
		partes := strings.Split(filepath.ToSlash(rel), "/")
		if len(partes) > 1 && (strings.HasPrefix(partes[0], "llama-") || strings.HasPrefix(partes[0], "cudart-")) {
			partes = partes[1:]
		}
		if len(partes) > 1 && (partes[0] == "bin" || partes[0] == "lib") {
			partes = partes[1:]
		}
		dst := filepath.Join(append([]string{dir}, partes...)...)
		if dst == p {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.Rename(p, dst); err != nil {
			return err
		}
	}
	return nil
}

func extraerAPK(apk, prefijo, dir string) error {
	z, err := zip.OpenReader(apk)
	if err != nil {
		return err
	}
	defer z.Close()
	n := 0
	for _, f := range z.File {
		nombre, ok := strings.CutPrefix(f.Name, prefijo)
		if !ok || nombre == "" || filepath.Base(nombre) != nombre {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(filepath.Join(dir, nombre), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
		if err == nil {
			_, err = io.Copy(w, r)
			w.Close()
		}
		r.Close()
		if err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return errors.New("la aplicación no incluye este motor")
	}
	return nil
}

// --- Procesos ---

func (m *Motor) contexto(v Variante) int {
	switch {
	case v.Pequeno:
		return 4096
	case runtime.GOOS == "android" || m.equipo.RAM > 0 && m.equipo.RAM < 7000:
		return 6144
	}
	return 8192
}

func (m *Motor) orden(v Variante, mod ModeloLocal, puerto int, clave string) *exec.Cmd {
	dir := m.carpeta(v)
	exe := filepath.Join(dir, "llama-server")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if runtime.GOOS == "android" {
		// Android solo deja ejecutar lo que instaló el sistema; las bibliotecas sí pueden estar en otra carpeta.
		exe = filepath.Join(os.Getenv("DIALOGO_LIBS"), "libmotor_"+v.Ficheros[0]+".so")
	}
	ctx := m.contexto(v)
	total := ctx * 2 // un hueco por agente: cada uno conserva su parte ya leída
	if v.Pequeno {
		total = ctx
	}
	args := []string{"-m", mod.ruta, "--host", "127.0.0.1", "--port", fmt.Sprint(puerto), "--alias", mod.Nombre,
		"-np", "2", "-c", fmt.Sprint(total), "--cache-ram", "256", "--no-ui", "--no-slots", "--offline"}
	if runtime.GOOS == "android" {
		args = append(args, "-t", fmt.Sprint(m.equipo.Hilos))
	}
	cmd := exec.Command(exe, append(args, v.Args...)...)
	cmd.Dir = dir // llama.cpp busca aquí las bibliotecas de cada tipo de CPU
	cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+clave)
	if runtime.GOOS != "windows" {
		lib := dir
		if runtime.GOOS == "android" {
			lib += ":/vendor/lib64:/system/vendor/lib64"
			cmd.Env = append(cmd.Env, "ADSP_LIBRARY_PATH="+dir)
		}
		if v.ID == "rocm" && m.equipo.ROCm != "-" {
			lib += ":" + m.equipo.ROCm
		}
		if v.ID == "sycl" && m.equipo.OneAPI != "-" {
			lib += ":" + m.equipo.OneAPI
		}
		if l := os.Getenv("LD_LIBRARY_PATH"); l != "" {
			lib += ":" + l
		}
		cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH="+lib)
	}
	for k, x := range v.Entorno {
		cmd.Env = append(cmd.Env, k+"="+x)
	}
	return cmd
}

// Sin su gráfica, una compilación para GPU trabaja con la CPU sin avisar. Aquí se comprueba que la ve.
func (m *Motor) comprobar(ctx context.Context, v Variante, mod ModeloLocal) error {
	if v.Usa == "" {
		return nil
	}
	ctx, c := context.WithTimeout(ctx, time.Minute)
	defer c()
	o := m.orden(v, mod, 0, "")
	q := exec.CommandContext(ctx, o.Path, "--list-devices")
	q.Dir, q.Env = o.Dir, o.Env
	b, err := q.CombinedOutput()
	if ctx.Err() != nil {
		return errors.New("no contesta al preguntarle por la gráfica")
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, v.Usa) && strings.Contains(l, ":") {
			return nil
		}
	}
	if err != nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return errors.New((&cola{b: b}).error())
		}
		return err
	}
	return errors.New("no encuentra un dispositivo compatible o le falta su controlador")
}

func (m *Motor) arrancar(ctx context.Context, v Variante, mod ModeloLocal) (*Proceso, error) {
	if err := m.comprobar(ctx, v, mod); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	puerto := l.Addr().(*net.TCPAddr).Port
	l.Close()
	p := &Proceso{modelo: mod.Nombre, variante: v.ID, bytes: mod.bytes, clave: nuevoID(), fin: make(chan struct{}),
		url: fmt.Sprintf("http://127.0.0.1:%d", puerto), registro: &cola{}}
	log, err := os.Create(filepath.Join(m.dir, "registro-"+v.ID+".txt"))
	if err == nil {
		p.registro.f = log
	}
	p.cmd = m.orden(v, mod, puerto, p.clave)
	p.cmd.Stdout, p.cmd.Stderr = p.registro, p.registro
	if err := p.cmd.Start(); err != nil {
		if log != nil {
			log.Close()
		}
		return nil, fmt.Errorf("no arranca: %w", err)
	}
	go func() {
		p.cmd.Wait()
		if log != nil {
			log.Close()
		}
		close(p.fin)
	}()
	m.mu.Lock()
	m.procs[mod.Nombre] = p
	m.mu.Unlock()
	m.anotarProcesos()
	limite := time.After(6 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			m.parar(p)
			return nil, ctx.Err()
		case <-p.fin:
			m.parar(p)
			return nil, errors.New(p.registro.error())
		case <-limite:
			m.parar(p)
			return nil, errors.New("tarda demasiado en cargar el modelo")
		case <-time.After(150 * time.Millisecond):
			res, err := clienteHTTP.Get(p.url + "/health")
			if err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					return p, nil
				}
			}
		}
	}
}

func (p *Proceso) vivo() bool {
	select {
	case <-p.fin:
		return false
	default:
		return true
	}
}

func (m *Motor) parar(p *Proceso) {
	p.cmd.Process.Kill()
	<-p.fin
	m.mu.Lock()
	if m.procs[p.modelo] == p {
		delete(m.procs, p.modelo)
	}
	m.mu.Unlock()
	m.anotarProcesos()
}

func (m *Motor) pararTodo() {
	m.mu.Lock()
	var ps []*Proceso
	for _, p := range m.procs {
		ps = append(ps, p)
	}
	m.mu.Unlock()
	for _, p := range ps {
		m.parar(p)
	}
}

type anotado struct {
	PID        int
	URL, Clave string
}

func (m *Motor) anotarProcesos() {
	m.mu.Lock()
	as := []anotado{}
	for _, p := range m.procs {
		as = append(as, anotado{p.cmd.Process.Pid, p.url, p.clave})
	}
	m.mu.Unlock()
	m.app.apuntar(escribirJSON(filepath.Join(m.dir, "procesos.json"), as))
}

// Si la aplicación se cerró de golpe, su motor puede seguir ocupando memoria.
// Solo se cierra si responde a la clave que le dimos: así no se mata a otro programa con el mismo número.
func (m *Motor) matarHuerfanos() {
	var as []anotado
	leerJSON(filepath.Join(m.dir, "procesos.json"), &as)
	for _, a := range as {
		ctx, c := context.WithTimeout(context.Background(), time.Second)
		req, err := http.NewRequestWithContext(ctx, "GET", a.URL+"/props", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+a.Clave)
			if res, err := clienteHTTP.Do(req); err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					if p, err := os.FindProcess(a.PID); err == nil {
						p.Kill()
					}
				}
			}
		}
		c()
	}
	os.Remove(filepath.Join(m.dir, "procesos.json"))
}

// --- Medición ---

const (
	turnoLee     = 900.0 // tokens que se leen y escriben en un turno típico
	turnoEscribe = 180.0
)

func (p *Proceso) post(ctx context.Context, ruta string, cuerpo, dst any) error {
	b, _ := json.Marshal(cuerpo)
	req, err := http.NewRequestWithContext(ctx, "POST", p.url+ruta, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.clave)
	res, err := clienteHTTP.Do(req)
	if err != nil {
		if !p.vivo() {
			return errors.New(p.registro.error())
		}
		return errors.New("el motor no contestó a tiempo")
	}
	defer res.Body.Close()
	r, err := io.ReadAll(res.Body)
	if err != nil {
		return errors.New("el motor se cerró a mitad de la prueba")
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("respondió %d: %s", res.StatusCode, mensajeError(r))
	}
	return json.Unmarshal(r, dst)
}

var textoPrueba = strings.Repeat("El herrero calienta el acero hasta que toma el color de la cereza, lo golpea sobre el yunque y vuelve a la fragua antes de que se enfríe. ", 14)

func (m *Motor) medir(ctx context.Context, v Variante, mod ModeloLocal) Medida {
	r := Medida{Variante: v.ID, Nombre: v.Nombre}
	fallo := func(err error) Medida { r.Error = err.Error(); return r }
	p, err := m.arrancar(ctx, v, mod)
	if err != nil {
		return fallo(err)
	}
	defer m.parar(p)
	ctx, c := context.WithTimeout(ctx, 4*time.Minute)
	defer c()
	var x struct {
		Timings struct {
			Lee     float64 `json:"prompt_per_second"`
			Escribe float64 `json:"predicted_per_second"`
		}
	}
	// La primera pasada compila los programas de la GPU; no cuenta.
	if err := p.post(ctx, "/completion", map[string]any{"prompt": "Hola", "n_predict": 8, "ignore_eos": true}, &x); err != nil {
		return fallo(err)
	}
	if err := p.post(ctx, "/completion", map[string]any{"prompt": textoPrueba, "n_predict": 40, "ignore_eos": true, "temperature": 0, "cache_prompt": false}, &x); err != nil {
		return fallo(err)
	}
	r.Lee, r.Escribe = x.Timings.Lee, x.Timings.Escribe
	if r.Lee <= 0 || r.Escribe <= 0 {
		return fallo(errors.New("no dio una velocidad válida"))
	}
	r.Turno = turnoLee/r.Lee + turnoEscribe/r.Escribe
	var y struct {
		Choices []struct{ Message struct{ Content string } }
	}
	err = p.post(ctx, "/v1/chat/completions", map[string]any{"temperature": 0, "max_tokens": 24, "chat_template_kwargs": map[string]any{"enable_thinking": false},
		"messages": []Rol{{"user", "¿Cuánto es 2 + 2? Responde solo con el número."}}}, &y)
	if err != nil {
		return fallo(err)
	}
	r.Acierta = len(y.Choices) > 0 && strings.Contains(y.Choices[0].Message.Content, "4")
	return r
}

// Primero las que aciertan, y entre ellas la que menos tarda. Un controlador defectuoso puede ser
// rápido y devolver texto sin sentido: si otra variante acierta, la que no acierta queda detrás.
func ordenar(ms []Medida) {
	sort.SliceStable(ms, func(i, j int) bool {
		a, b := ms[i], ms[j]
		if (a.Error == "") != (b.Error == "") {
			return a.Error == ""
		}
		if a.Acierta != b.Acierta {
			return a.Acierta
		}
		return a.Turno < b.Turno
	})
}

func (m *Motor) medicion(mod ModeloLocal) (Medicion, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, ok := m.datos.Mediciones[mod.Nombre]
	return x, ok && x.Firma == m.equipo.firma() && x.Version == versionMotor && x.Bytes == mod.bytes && len(x.Orden) > 0 && x.Orden[0].Error == ""
}

// Instala, mide y guarda el orden. completa incluye los motores específicos de cada fabricante.
func (m *Motor) preparar(ctx context.Context, mod ModeloLocal, completa bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.listo:
	}
	m.pararTodo()
	var ms []Medida
	for _, v := range m.variantes() {
		if !completa && v.especifica() && v.Falta > 0 {
			continue
		}
		err := m.instalar(ctx, v)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			ms = append(ms, Medida{Variante: v.ID, Nombre: v.Nombre, Error: err.Error()})
			continue
		}
		m.poner("Midiendo la velocidad con "+v.Nombre, -1)
		r := m.medir(ctx, v, mod)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ms = append(ms, r)
	}
	if len(ms) == 0 {
		return errors.New("no hay motor local para este sistema")
	}
	ordenar(ms)
	m.mu.Lock()
	m.datos.Mediciones[mod.Nombre] = Medicion{m.equipo.firma(), versionMotor, mod.bytes, completa, ms}
	m.guardar()
	m.mu.Unlock()
	if runtime.GOOS != "android" {
		m.limpiar(ms)
	}
	if ms[0].Error != "" {
		return fmt.Errorf("ningún motor ha podido con %s. %s: %s", mod.Nombre, ms[0].Nombre, ms[0].Error)
	}
	return nil
}

// Algunos motores ocupan más de 2 GB: los que no funcionan en este equipo se borran.
func (m *Motor) limpiar(ms []Medida) {
	sirve := map[string]bool{}
	vs := m.variantes()
	for _, v := range vs {
		for _, x := range ms {
			if x.Variante == v.ID && x.Error == "" {
				sirve[m.carpeta(v)] = true
			}
		}
	}
	for _, v := range vs {
		if !sirve[m.carpeta(v)] {
			os.RemoveAll(m.carpeta(v))
		}
	}
}

func (m *Motor) caben(nuevo int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	total := nuevo
	for _, p := range m.procs {
		total += p.bytes
	}
	libre := int64(m.equipo.RAM) * 6 / 10
	for _, g := range m.equipo.GPUs {
		if g.MB > 1024 { // con menos es memoria compartida con el sistema
			libre = min(libre, int64(g.MB)*9/10)
			break
		}
	}
	return total*13/10>>20 < libre
}

// Devuelve la dirección de un motor en marcha con ese modelo, preparándolo si hace falta.
func (m *Motor) asegurar(ctx context.Context, nombre string) (Destino, error) {
	mod, err := m.app.modeloLocal(nombre)
	if err != nil {
		return Destino{}, &ErrLLM{Msg: mayuscula(err.Error()) + ".", Estado: 424}
	}
	m.turno.Lock()
	defer m.turno.Unlock()
	select {
	case <-ctx.Done():
		return Destino{}, ctx.Err()
	case <-m.listo:
	}
	dar := func(p *Proceso, v Variante) Destino {
		// Se reservan 2600 tokens para las instrucciones, el cuaderno y la respuesta.
		return Destino{Nombre: v.Nombre, URL: p.url + "/v1", Clave: p.clave, Modelo: nombre, Local: true, Caracteres: max(2500, (m.contexto(v)-2600)*3)}
	}
	porID := map[string]Variante{}
	for _, v := range m.variantes() {
		porID[v.ID] = v
	}
	m.mu.Lock()
	p := m.procs[nombre]
	m.mu.Unlock()
	if p != nil && p.vivo() {
		return dar(p, porID[p.variante]), nil
	}
	if p != nil {
		m.parar(p)
	}
	med, ok := m.medicion(mod)
	if !ok {
		err := m.preparar(ctx, mod, true)
		m.acabar(err)
		if err != nil {
			if ctx.Err() != nil {
				return Destino{}, ctx.Err()
			}
			return Destino{}, &ErrLLM{Msg: mayuscula(err.Error()) + ".", Estado: 424}
		}
		med, _ = m.medicion(mod)
	}
	if !m.caben(mod.bytes) {
		m.pararTodo()
	}
	err = nil
	for _, x := range med.Orden {
		v, hay := porID[x.Variante]
		if !hay || x.Error != "" {
			continue
		}
		if err = m.instalar(ctx, v); err != nil {
			continue
		}
		m.poner("Cargando "+nombre+" con "+v.Nombre, -1)
		p, err = m.arrancar(ctx, v, mod)
		if err != nil && ctx.Err() == nil { // quizá no cabe junto al modelo del otro agente
			m.pararTodo()
			p, err = m.arrancar(ctx, v, mod)
		}
		if ctx.Err() != nil {
			m.acabar(nil)
			return Destino{}, ctx.Err()
		}
		if err == nil {
			m.acabar(nil)
			return dar(p, v), nil
		}
	}
	m.acabar(err)
	return Destino{}, &ErrLLM{Msg: fmt.Sprintf("El motor local no arranca con %s: %v.", nombre, err), Estado: 424}
}

func mayuscula(s string) string {
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// Tareas que se piden desde la pantalla: descargar un modelo o medir de nuevo.
func (m *Motor) tarea(f func(ctx context.Context) error) error {
	if !m.turno.TryLock() {
		return errOcupado
	}
	ctx, c := context.WithCancel(m.app.ctx)
	m.mu.Lock()
	m.cancelar = c
	m.mu.Unlock()
	m.poner("Empezando", -1)
	m.app.trabajo(1)
	go func() {
		defer m.app.trabajo(-1)
		defer m.turno.Unlock()
		defer c()
		m.acabar(f(ctx))
	}()
	return nil
}

var errOcupado = errors.New("el motor local está ocupado. Espera a que acabe")

func (m *Motor) parada() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancelar != nil {
		m.cancelar()
	}
}

func (m *Motor) bajarModelo(enlace string) error {
	u, n, err := enlaceModelo(enlace)
	if err != nil {
		return err
	}
	destino := filepath.Join(m.app.carpetasModelos()[0], n)
	if _, err := os.Stat(destino); err == nil {
		return errors.New("ese modelo ya está en este equipo")
	}
	return m.tarea(func(ctx context.Context) error {
		return descargar(ctx, u, destino, sumaHF(ctx, u), func(a, b int64) {
			m.poner(fmt.Sprintf("Descargando %s: %.1f de %.1f GB", n, float64(a)/1e9, float64(b)/1e9), float64(a)/float64(max(b, 1)))
		})
	})
}
