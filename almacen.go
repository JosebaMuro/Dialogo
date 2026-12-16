package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Persistencia en ficheros JSON: fácil de leer, copiar y editar a mano.

type Agente struct {
	ID           string  `json:"id"`
	Nombre       string  `json:"nombre"`
	Personalidad string  `json:"personalidad"`
	Conexion     string  `json:"conexion"`
	Modelo       string  `json:"modelo"`
	Temperatura  float64 `json:"temperatura"`
}

type Conexion struct {
	ID     string `json:"id"`
	Nombre string `json:"nombre"`
	URL    string `json:"url"`
	Clave  string `json:"clave,omitempty"`
}

type Mensaje struct {
	ID      string   `json:"id"`
	Hora    string   `json:"hora"`
	De      string   `json:"de"` // a, b, mod o repaso
	Nombre  string   `json:"nombre,omitempty"`
	Texto   string   `json:"texto,omitempty"`
	Via     string   `json:"via,omitempty"`
	Notas   []string `json:"notas,omitempty"`
	Agente  string   `json:"agente,omitempty"`
	Cambios []Cambio `json:"cambios,omitempty"`
	Fallo   bool     `json:"fallo,omitempty"`
	Paso    bool     `json:"paso,omitempty"` // el agente espera al ordenador y sigue él: aún no es un turno completo
}

func (m Mensaje) esTurno() bool { return m.De == "a" || m.De == "b" }

type Conversacion struct {
	ID        string         `json:"id"`
	Tema      string         `json:"tema"`
	Modo      string         `json:"modo"`
	Turnos    int            `json:"turnos"`
	Repaso    int            `json:"repaso"`
	Pausa     float64        `json:"pausa"`
	Creada    string         `json:"creada"`
	Estado    string         `json:"estado"`
	Error     string         `json:"error,omitempty"`
	Reintento int64          `json:"reintento,omitempty"` // cuándo se volverá a intentar, en milisegundos
	Ordenador bool           `json:"ordenador,omitempty"`
	Mensajes  []Mensaje      `json:"mensajes"`
	Repasado  map[string]int `json:"repasado"`
}

func (c *Conversacion) hechos() (n int) {
	for _, m := range c.Mensajes {
		if m.esTurno() && !m.Paso {
			n++
		}
	}
	return
}

type Almacen struct {
	dir        string
	Agentes    map[string]*Agente
	Lecciones  map[string][]Leccion
	Conexiones []Conexion
}

func nuevoID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func ahora() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

var reID = regexp.MustCompile(`^[\w-]{1,64}$`)

func escribirJSON(ruta string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(ruta+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(ruta+".tmp", ruta) // un corte a mitad no estropea el fichero bueno
}

func leerJSON(ruta string, v any) error {
	b, err := os.ReadFile(ruta)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		return fmt.Errorf("no se puede leer %s: %w", ruta, err)
	}
	return nil
}

func abrirAlmacen(dir string) (*Almacen, error) {
	if err := os.MkdirAll(filepath.Join(dir, "conversaciones"), 0o700); err != nil {
		return nil, err
	}
	s := &Almacen{dir: dir,
		Agentes: map[string]*Agente{
			"a": {ID: "a", Nombre: "Vera", Conexion: "freellmapi", Modelo: "auto", Temperatura: 0.8,
				Personalidad: "Piensas como una científica: pides pruebas, buscas el contraejemplo y prefieres los números a las metáforas."},
			"b": {ID: "b", Nombre: "Bruno", Conexion: "freellmapi", Modelo: "auto", Temperatura: 0.9,
				Personalidad: "Piensas como un artesano: partes de la experiencia práctica, explicas con ejemplos cotidianos y desconfías de las teorías que nadie ha probado."},
		},
		Lecciones: map[string][]Leccion{"a": {}, "b": {}},
		Conexiones: []Conexion{
			{ID: "freellmapi", Nombre: "FreeLLMAPI", URL: "http://localhost:3001/v1"},
			{ID: "ollama", Nombre: "Ollama", URL: "http://localhost:11434/v1"},
			{ID: "lmstudio", Nombre: "LM Studio", URL: "http://localhost:1234/v1"},
		},
	}
	if err := leerJSON(s.ruta("agentes"), &s.Agentes); err != nil {
		return nil, err
	}
	if err := leerJSON(s.ruta("conexiones"), &s.Conexiones); err != nil {
		return nil, err
	}
	for _, id := range []string{"a", "b"} {
		if s.Agentes[id] == nil {
			return nil, fmt.Errorf("falta el agente %s en %s", id, s.ruta("agentes"))
		}
		l := []Leccion{}
		if err := leerJSON(s.ruta("cuaderno-"+id), &l); err != nil {
			return nil, err
		}
		s.Lecciones[id] = l
	}
	return s, nil
}

func (s *Almacen) ruta(n string) string { return filepath.Join(s.dir, n+".json") }
func (s *Almacen) rutaConv(id string) string {
	return filepath.Join(s.dir, "conversaciones", id+".json")
}
func (s *Almacen) guardarAgentes() error    { return escribirJSON(s.ruta("agentes"), s.Agentes) }
func (s *Almacen) guardarConexiones() error { return escribirJSON(s.ruta("conexiones"), s.Conexiones) }
func (s *Almacen) guardarLecciones(id string, l []Leccion) error {
	s.Lecciones[id] = l
	return escribirJSON(s.ruta("cuaderno-"+id), l)
}
func (s *Almacen) guardarConv(c *Conversacion) error { return escribirJSON(s.rutaConv(c.ID), c) }

func (s *Almacen) conversacion(id string) *Conversacion {
	if !reID.MatchString(id) {
		return nil
	}
	c := &Conversacion{}
	if leerJSON(s.rutaConv(id), c) != nil || c.ID == "" {
		return nil
	}
	if c.Repasado == nil {
		c.Repasado = map[string]int{}
	}
	return c
}

func (s *Almacen) conversaciones() []*Conversacion {
	fs, _ := os.ReadDir(filepath.Join(s.dir, "conversaciones"))
	out := []*Conversacion{}
	for _, f := range fs {
		if n, ok := strings.CutSuffix(f.Name(), ".json"); ok {
			if c := s.conversacion(n); c != nil {
				out = append(out, c)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Creada > out[j].Creada })
	return out
}

func (s *Almacen) sinConexion(id string) []Conexion {
	out := []Conexion{}
	for _, c := range s.Conexiones {
		if c.ID != id {
			out = append(out, c)
		}
	}
	return out
}

func (s *Almacen) conexion(id string) *Conexion {
	for i := range s.Conexiones {
		if s.Conexiones[i].ID == id {
			return &s.Conexiones[i]
		}
	}
	return nil
}
