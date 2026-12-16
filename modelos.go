package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type ModeloCatalogo struct {
	ID     string  `json:"id"`
	Nombre string  `json:"nombre"`
	Nota   string  `json:"nota"`
	GB     float64 `json:"gb"`
	RAM    int     `json:"ram"` // MB de memoria del equipo a partir de los que va holgado
	URL    string  `json:"url"`
}

// Q4_0 es el formato que mejor aprovechan las CPU ARM, la GPU Adreno y la NPU Hexagon.
var catalogo = []ModeloCatalogo{
	{"qwen35-2b", "Qwen3.5 2B", "Para móviles y equipos modestos", 1.21, 5000, "https://huggingface.co/unsloth/Qwen3.5-2B-GGUF/resolve/main/Qwen3.5-2B-Q4_0.gguf"},
	{"qwen35-4b", "Qwen3.5 4B", "Equilibrado", 2.58, 7500, "https://huggingface.co/unsloth/Qwen3.5-4B-GGUF/resolve/main/Qwen3.5-4B-Q4_0.gguf"},
	{"gemma4-e4b", "Gemma 4 E4B", "Otra forma de pensar: buena pareja para un Qwen", 4.84, 11500, "https://huggingface.co/unsloth/gemma-4-E4B-it-GGUF/resolve/main/gemma-4-E4B-it-Q4_0.gguf"},
	{"qwen35-9b", "Qwen3.5 9B", "El más capaz de la lista", 5.68, 14000, "https://huggingface.co/unsloth/Qwen3.5-9B-GGUF/resolve/main/Qwen3.5-9B-Q4_K_M.gguf"},
	// Programación. El Qwen2.5-Coder de 3B se queda fuera: su licencia es solo para investigación.
	{"qwen25-coder-1.5b", "Qwen2.5-Coder 1.5B", "Programación, ligero: para móviles y equipos modestos", 1.07, 4500, "https://huggingface.co/Qwen/Qwen2.5-Coder-1.5B-Instruct-GGUF/resolve/main/qwen2.5-coder-1.5b-instruct-q4_0.gguf"},
	{"qwen25-coder-7b", "Qwen2.5-Coder 7B", "Programación, más capaz", 4.43, 10500, "https://huggingface.co/Qwen/Qwen2.5-Coder-7B-Instruct-GGUF/resolve/main/qwen2.5-coder-7b-instruct-q4_0.gguf"},
}

type ModeloLocal struct {
	Nombre string  `json:"nombre"`
	GB     float64 `json:"gb"`
	Propio bool    `json:"propio"` // está en una carpeta de la aplicación y se puede borrar desde ella
	ruta   string
	bytes  int64
}

// Carpetas donde se buscan modelos. La primera en la que se puede escribir recibe las descargas.
func (a *App) carpetasModelos() []string {
	var out []string
	if c := os.Getenv("DIALOGO_MODELOS"); c != "" { // en Android, la carpeta Dialogo del móvil
		if os.MkdirAll(c, 0o755) == nil {
			if f, err := os.CreateTemp(c, ".prueba"); err == nil {
				f.Close()
				os.Remove(f.Name())
				out = append(out, c)
			}
		}
	}
	p := filepath.Join(a.dir, "modelos")
	os.MkdirAll(p, 0o700)
	return append(out, p)
}

var reParte = regexp.MustCompile(`-(\d{5})-of-\d{5}\.gguf$`)

func (a *App) modelosLocales() []ModeloLocal {
	out, visto := []ModeloLocal{}, map[string]bool{}
	mirar := func(ruta string, propio bool) {
		n := filepath.Base(ruta)
		l := strings.ToLower(n)
		if !strings.HasSuffix(l, ".gguf") || strings.HasPrefix(l, "mmproj") || strings.HasPrefix(l, "mtp-") || visto[n] {
			return
		}
		if m := reParte.FindStringSubmatch(n); m != nil && m[1] != "00001" {
			return
		}
		i, err := os.Stat(ruta)
		if err != nil || i.IsDir() {
			return
		}
		visto[n] = true
		out = append(out, ModeloLocal{n, float64(i.Size()) / 1e9, propio, ruta, i.Size()})
	}
	for _, c := range a.carpetasModelos() {
		fs, _ := os.ReadDir(c)
		for _, f := range fs {
			mirar(filepath.Join(c, f.Name()), true)
		}
	}
	a.motor.mu.Lock()
	rutas := append([]string{}, a.motor.datos.Rutas...)
	a.motor.mu.Unlock()
	for _, r := range rutas {
		if i, err := os.Stat(r); err == nil && i.IsDir() {
			fs, _ := filepath.Glob(filepath.Join(r, "*.gguf"))
			mas, _ := filepath.Glob(filepath.Join(r, "*", "*.gguf"))
			mas2, _ := filepath.Glob(filepath.Join(r, "*", "*", "*.gguf")) // como los guarda LM Studio
			for _, f := range append(append(fs, mas...), mas2...) {
				mirar(f, false)
			}
		} else {
			mirar(r, false)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nombre < out[j].Nombre })
	return out
}

func (a *App) modeloLocal(n string) (ModeloLocal, error) {
	for _, m := range a.modelosLocales() {
		if m.Nombre == n {
			return m, nil
		}
	}
	if n == "" {
		return ModeloLocal{}, errors.New("elige un modelo local para cada agente")
	}
	return ModeloLocal{}, errors.New("el modelo " + n + " ya no está en este equipo. Elige otro en la ficha del agente")
}

// Acepta la página de un fichero en Hugging Face o un enlace directo a un .gguf.
func enlaceModelo(s string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", "", errors.New("pega un enlace https a un fichero .gguf")
	}
	if u.Host == "huggingface.co" {
		u.Path = strings.Replace(u.Path, "/blob/", "/resolve/", 1)
		u.RawQuery = ""
	}
	n := filepath.Base(u.Path)
	if !regexp.MustCompile(`^[\w.-]+\.gguf$`).MatchString(n) || strings.HasPrefix(n, ".") {
		return "", "", errors.New("el enlace debe terminar en un fichero .gguf")
	}
	if reParte.MatchString(n) {
		return "", "", errors.New("ese modelo está partido en varios ficheros: descárgalos tú y añade su carpeta")
	}
	return u.String(), n, nil
}

// Hugging Face publica el SHA-256 de cada fichero en la cabecera de la redirección.
func sumaHF(ctx context.Context, enlace string) string {
	ctx, c := context.WithTimeout(ctx, 20*time.Second)
	defer c()
	req, err := http.NewRequestWithContext(ctx, "HEAD", enlace, nil)
	if err != nil {
		return ""
	}
	cl := &http.Client{Transport: clienteHTTP.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(req)
	if err != nil {
		return ""
	}
	res.Body.Close()
	s := strings.Trim(res.Header.Get("X-Linked-Etag"), `"`)
	if regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(s) {
		return s
	}
	return ""
}
