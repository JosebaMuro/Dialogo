package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Qué hay en este equipo. Solo decide qué motores merece la pena probar; quién gana lo dice la medición.

type GPU struct {
	Nombre     string `json:"nombre"`
	Fabricante string `json:"fabricante"` // nvidia, amd, intel, qualcomm, otro
	MB         int    `json:"mb,omitempty"`
}

type Equipo struct {
	Sistema string   `json:"sistema"`
	CPU     string   `json:"cpu"`
	Hilos   int      `json:"hilos"`
	RAM     int      `json:"ram"` // MB
	GPUs    []GPU    `json:"gpus"`
	NPU     string   `json:"npu,omitempty"`
	CUDA    float64  `json:"cuda,omitempty"`
	Compute float64  `json:"-"`
	ROCm    string   `json:"rocm,omitempty"`   // carpeta de sus bibliotecas en Linux, o "-" si ya están a la vista
	OneAPI  string   `json:"oneapi,omitempty"` // igual, para Intel
	Driver  string   `json:"-"`
	Avisos  []string `json:"avisos,omitempty"`
}

func (e Equipo) tiene(f string) bool {
	for _, g := range e.GPUs {
		if g.Fabricante == f {
			return true
		}
	}
	return false
}

// Si cambia algo de esto, las mediciones guardadas dejan de valer.
func (e Equipo) firma() string {
	s := []string{e.CPU, e.NPU, e.Driver, e.ROCm, e.OneAPI, fmt.Sprint(e.CUDA)}
	for _, g := range e.GPUs {
		s = append(s, g.Nombre)
	}
	return strings.Join(s, "|")
}

func salida(nombre string, args ...string) string {
	ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
	defer c()
	b, err := exec.CommandContext(ctx, nombre, args...).Output()
	if err != nil {
		return ""
	}
	return string(b)
}

func fabricante(n string) string {
	n = strings.ToLower(n)
	for _, p := range [][2]string{{"nvidia", "nvidia"}, {"geforce", "nvidia"}, {"quadro", "nvidia"}, {"amd", "amd"}, {"radeon", "amd"}, {"intel", "intel"}, {"qualcomm", "qualcomm"}, {"adreno", "qualcomm"}} {
		if strings.Contains(n, p[0]) {
			return p[1]
		}
	}
	return "otro"
}

func leerTexto(ruta string) string { b, _ := os.ReadFile(ruta); return strings.TrimSpace(string(b)) }

func memInfo() int {
	for _, l := range strings.Split(leerTexto("/proc/meminfo"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.Atoi(f[1])
			return n / 1024
		}
	}
	return 0
}

// Núcleos rápidos: en un móvil, sumar los lentos frena a todos los demás.
func nucleosRapidos(base string) int {
	fs, _ := filepath.Glob(filepath.Join(base, "cpu[0-9]*/cpufreq/cpuinfo_max_freq"))
	var v []int
	for _, f := range fs {
		if n, err := strconv.Atoi(leerTexto(f)); err == nil {
			v = append(v, n)
		}
	}
	if len(v) == 0 {
		return max(1, runtime.NumCPU()/2)
	}
	sort.Ints(v)
	n := 0
	for _, x := range v {
		if x > v[0] {
			n++
		}
	}
	if n == 0 {
		n = len(v) // todos iguales
	}
	return n
}

var reCUDA = regexp.MustCompile(`CUDA[^:|]*Version\s*:\s*([\d.]+)`)

func nvidia(e *Equipo) {
	t := salida("nvidia-smi", "--query-gpu=name,memory.total,driver_version,compute_cap", "--format=csv,noheader,nounits")
	if t == "" {
		return
	}
	var gs []GPU
	for _, l := range strings.Split(strings.TrimSpace(t), "\n") {
		f := strings.Split(l, ",")
		if len(f) < 4 {
			continue
		}
		mb, _ := strconv.Atoi(strings.TrimSpace(f[1]))
		gs = append(gs, GPU{strings.TrimSpace(f[0]), "nvidia", mb})
		e.Driver = strings.TrimSpace(f[2])
		e.Compute, _ = strconv.ParseFloat(strings.TrimSpace(f[3]), 64)
	}
	if len(gs) == 0 {
		return
	}
	for _, g := range e.GPUs {
		if g.Fabricante != "nvidia" {
			gs = append(gs, g)
		}
	}
	e.GPUs = gs
	if m := reCUDA.FindStringSubmatch(salida("nvidia-smi")); m != nil {
		e.CUDA, _ = strconv.ParseFloat(m[1], 64)
	}
}

func detectar() Equipo {
	e := Equipo{Sistema: runtime.GOOS + "/" + runtime.GOARCH, Hilos: runtime.NumCPU(), GPUs: []GPU{}}
	switch runtime.GOOS {
	case "android":
		e.CPU, e.RAM = os.Getenv("DIALOGO_SOC"), memInfo()
		e.Hilos = nucleosRapidos("/sys/devices/system/cpu")
		if s := strings.ToLower(e.CPU); strings.Contains(s, "qualcomm") || strings.Contains(s, "qti") || strings.Contains(s, "qcom") {
			e.GPUs = append(e.GPUs, GPU{Nombre: "Adreno", Fabricante: "qualcomm"})
			e.NPU = "Hexagon"
		}
	case "windows":
		detectarWindows(&e)
		nvidia(&e)
	default:
		detectarLinux(&e, "/sys")
		nvidia(&e)
	}
	return e
}

func detectarWindows(e *Equipo) {
	t := salida("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`[Console]::OutputEncoding=[Text.Encoding]::UTF8;`+
			`@{gpu=@(Get-CimInstance Win32_VideoController|ForEach-Object{@{n=$_.Name;d=$_.DriverVersion}});`+
			`cpu=(Get-CimInstance Win32_Processor|Select-Object -First 1).Name;`+
			`ram=[long]((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory/1MB);`+
			`npu=@(Get-CimInstance Win32_PnPEntity|Where-Object{$_.Name -match 'AI Boost|\bNPU\b|Hexagon'}|ForEach-Object{$_.Name})}|ConvertTo-Json -Depth 4 -Compress`)
	var x struct {
		GPU []struct{ N, D string }
		CPU string
		RAM int
		NPU []string
	}
	if json.Unmarshal([]byte(t), &x) != nil {
		e.Avisos = append(e.Avisos, "Windows no ha dicho qué gráfica hay; se probará Vulkan y la CPU.")
		e.GPUs = append(e.GPUs, GPU{Nombre: "Gráfica sin identificar", Fabricante: "otro"})
		return
	}
	e.CPU, e.RAM = strings.TrimSpace(x.CPU), x.RAM
	for _, g := range x.GPU {
		if n := strings.ToLower(g.N); strings.Contains(n, "microsoft") || strings.Contains(n, "virtual") || strings.Contains(n, "parsec") || n == "" {
			continue
		}
		e.GPUs = append(e.GPUs, GPU{Nombre: g.N, Fabricante: fabricante(g.N)})
		e.Driver += g.D + ";"
	}
	if len(x.NPU) > 0 {
		e.NPU = x.NPU[0]
	}
}

func buscarBiblioteca(nombre, conocidas string, donde ...string) string {
	if strings.Contains(conocidas, nombre) {
		return "-"
	}
	for _, d := range append(filepath.SplitList(os.Getenv("LD_LIBRARY_PATH")), donde...) {
		if fs, _ := filepath.Glob(filepath.Join(d, nombre)); len(fs) > 0 {
			return filepath.Dir(fs[len(fs)-1])
		}
	}
	return ""
}

func detectarLinux(e *Equipo, sys string) {
	e.RAM = memInfo()
	for _, l := range strings.Split(leerTexto("/proc/cpuinfo"), "\n") {
		if strings.HasPrefix(l, "model name") {
			e.CPU = strings.TrimSpace(l[strings.Index(l, ":")+1:])
			break
		}
	}
	nombres := map[string]string{}
	for _, l := range strings.Split(salida("lspci", "-D"), "\n") {
		if r, d, ok := strings.Cut(l, " "); ok {
			if _, n, ok := strings.Cut(d, ": "); ok {
				nombres[r] = n
			}
		}
	}
	ds, _ := filepath.Glob(filepath.Join(sys, "class/drm/card[0-9]*/device/vendor"))
	visto := map[string]bool{}
	for _, v := range ds {
		dir := filepath.Dir(v)
		real, _ := filepath.EvalSymlinks(dir)
		if visto[real] {
			continue // las salidas de vídeo (card0-HDMI…) apuntan a la misma tarjeta
		}
		visto[real] = true
		f := map[string]string{"0x10de": "nvidia", "0x1002": "amd", "0x8086": "intel"}[leerTexto(v)]
		if f == "" {
			f = "otro"
		}
		n := nombres[filepath.Base(real)]
		if n == "" {
			n = map[string]string{"nvidia": "NVIDIA", "amd": "AMD Radeon", "intel": "Intel"}[f] + " " + leerTexto(filepath.Join(dir, "device"))
		}
		mb, _ := strconv.Atoi(leerTexto(filepath.Join(dir, "mem_info_vram_total")))
		e.GPUs = append(e.GPUs, GPU{Nombre: strings.TrimSpace(n), Fabricante: f, MB: mb >> 20})
	}
	conocidas := salida("ldconfig", "-p") + salida("/sbin/ldconfig", "-p")
	e.ROCm = buscarBiblioteca("libamdhip64.so.7", conocidas, "/opt/rocm/lib", "/opt/rocm-*/lib", "/opt/rocm*/lib64")
	e.OneAPI = buscarBiblioteca("libsycl.so.9", conocidas, "/opt/intel/oneapi/compiler/*/lib")
	if strings.HasPrefix(e.OneAPI, "/") { // sus piezas están repartidas en varias carpetas
		e.OneAPI = ""
		ds, _ := filepath.Glob("/opt/intel/oneapi/*/latest/lib")
		e.OneAPI = strings.Join(ds, ":")
	}
	if c := leerTexto(filepath.Join(sys, "firmware/devicetree/base/compatible")); strings.Contains(c, "qcom") {
		e.GPUs, e.NPU = append(e.GPUs, GPU{Nombre: "Adreno", Fabricante: "qualcomm"}), "Hexagon"
	}
	if vs, _ := filepath.Glob(filepath.Join(sys, "class/accel/accel*/device/vendor")); len(vs) > 0 && leerTexto(vs[0]) == "0x8086" {
		e.NPU = "Intel NPU"
	}
}
