package main

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
)

// El cuaderno de cada agente: qué ha aprendido, de qué frase del otro y cuánto se fía.

type Leccion struct {
	ID           string   `json:"id"`
	Texto        string   `json:"texto"`
	Tema         string   `json:"tema"`
	Cita         string   `json:"cita"`
	Confianza    int      `json:"confianza"`
	De           string   `json:"de"`
	Conversacion string   `json:"conversacion"`
	Creada       string   `json:"creada"`
	Actualizada  string   `json:"actualizada"`
	Antes        []string `json:"antes,omitempty"`
}

type Cambio struct {
	Tipo  string `json:"tipo"`
	Texto string `json:"texto"`
}

type Repaso struct {
	Nuevas []struct {
		Texto, Tema, Cita string
		Confianza         json.Number
	}
	Cambios []struct{ Nota, Accion, Texto, Cita string }
}

const maxLecciones = 300

var (
	sinTildes = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e", "í", "i", "ì", "i", "î", "i", "ï", "i",
		"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o", "ú", "u", "ù", "u", "û", "u", "ü", "u", "ñ", "n", "ç", "c")
	rePalabra = regexp.MustCompile(`[\p{L}\p{N}]+`)
	vacias    = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields("que como para por con una uno unos unas los las del este esta estos estas eso esa pero mas muy sin sobre " +
		"entre cuando donde tambien porque son ser hay han era fue puede pueden cada todo toda todos todas otro otra " +
		"the and for with that this are was from have not but") {
		vacias[w] = true
	}
}

type conjunto map[string]bool

func fichas(texto string) conjunto {
	c := conjunto{}
	for _, w := range rePalabra.FindAllString(sinTildes.Replace(strings.ToLower(texto)), -1) {
		r := []rune(w)
		if len(r) <= 2 || vacias[w] {
			continue
		}
		if len(r) > 6 {
			w = string(r[:6]) // raíz aproximada: «aprender» ≈ «aprenden»
		}
		c[w] = true
	}
	return c
}

func comunes(a, b conjunto) (n int) {
	for w := range a {
		if b[w] {
			n++
		}
	}
	return
}

func parecido(a, b string) float64 {
	A, B := fichas(a), fichas(b)
	if len(A) == 0 || len(B) == 0 {
		return 0
	}
	n := comunes(A, B)
	return float64(n) / float64(len(A)+len(B)-n)
}

// ¿La cita que aporta el agente está de verdad en lo que dijo el otro?
func citaReal(cita, dicho string) bool {
	q := fichas(cita)
	return len(q) >= 2 && float64(comunes(q, fichas(dicho)))/float64(len(q)) >= 0.7
}

func limpio(s string, max int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

// Las lecciones más útiles para lo que se está hablando, no el cuaderno entero.
func recordar(ls []Leccion, contexto string, k int) []Leccion {
	quiero := fichas(contexto)
	df := map[string]int{}
	docs := make([]conjunto, len(ls))
	for i, l := range ls {
		docs[i] = fichas(l.Tema + " " + l.Texto)
		for w := range docs[i] {
			df[w]++
		}
	}
	type punt struct {
		l Leccion
		p float64
	}
	var ps []punt
	for i, d := range docs {
		s := 0.0
		for w := range d {
			if quiero[w] {
				s += math.Log(1 + float64(len(docs))/float64(df[w]))
			}
		}
		if s > 0 {
			ps = append(ps, punt{ls[i], s + float64(ls[i].Confianza)*0.15})
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].p > ps[j].p })
	out := []Leccion{}
	for i := 0; i < len(ps) && i < k; i++ {
		out = append(out, ps[i].l)
	}
	return out
}

// Extrae el objeto JSON aunque el modelo lo envuelva en texto o en ```json.
func leerRepaso(s string) (*Repaso, bool) {
	a, b := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if a < 0 || b <= a {
		return nil, false
	}
	var crudo map[string]json.RawMessage
	if json.Unmarshal([]byte(s[a:b+1]), &crudo) != nil {
		return nil, false
	}
	// Cada entrada se lee por separado: una mal formada no estropea las demás.
	r := &Repaso{}
	var lista []json.RawMessage
	if json.Unmarshal(crudo["nuevas"], &lista) == nil {
		for _, x := range lista {
			var n struct {
				Texto, Tema, Cita string
				Confianza         json.Number
			}
			if json.Unmarshal(x, &n) == nil {
				r.Nuevas = append(r.Nuevas, n)
			}
		}
	}
	lista = nil
	if json.Unmarshal(crudo["cambios"], &lista) == nil {
		for _, x := range lista {
			var c struct{ Nota, Accion, Texto, Cita string }
			if json.Unmarshal(x, &c) == nil {
				r.Cambios = append(r.Cambios, c)
			}
		}
	}
	return r, true
}

// Aplica al cuaderno lo que el agente dice haber aprendido. Solo entra lo que se apoya
// en una frase real del otro; lo repetido refuerza la nota existente.
// vistas son las lecciones que tenía delante, numeradas N1, N2…
func aplicarRepaso(ls []Leccion, r *Repaso, vistas []Leccion, dicho, de, conv, hora string) ([]Leccion, []Cambio) {
	out := append([]Leccion{}, ls...)
	cambios := []Cambio{}
	for n, c := range r.Cambios {
		if n == 8 {
			break
		}
		num := 0
		for _, d := range c.Nota {
			if d >= '0' && d <= '9' && num < 1000 {
				num = num*10 + int(d-'0')
			}
		}
		if num < 1 || num > len(vistas) || !citaReal(c.Cita, dicho) {
			continue
		}
		i := -1
		for j := range out {
			if out[j].ID == vistas[num-1].ID {
				i = j
			}
		}
		if i < 0 {
			continue
		}
		l := &out[i]
		switch texto := limpio(c.Texto, 400); {
		case c.Accion == "reforzar":
			l.Confianza = min(l.Confianza+1, 5)
			cambios = append(cambios, Cambio{"reforzada", l.Texto})
		case c.Accion == "dudar":
			l.Confianza--
			if l.Confianza < 1 {
				cambios = append(cambios, Cambio{"olvidada", l.Texto})
				out = append(out[:i], out[i+1:]...)
				continue
			}
			cambios = append(cambios, Cambio{"en duda", l.Texto})
		case c.Accion == "corregir" && texto != "":
			l.Antes = append(append([]string{}, l.Antes...), l.Texto)
			l.Antes = l.Antes[max(0, len(l.Antes)-5):]
			l.Texto, l.Cita, l.Confianza = texto, limpio(c.Cita, 300), min(l.Confianza, 3)
			cambios = append(cambios, Cambio{"corregida", l.Texto})
		default:
			continue
		}
		l.Actualizada = hora
	}
	for n, x := range r.Nuevas {
		if n == 3 {
			break
		}
		texto, cita := limpio(x.Texto, 400), limpio(x.Cita, 300)
		if len([]rune(texto)) < 12 || !citaReal(cita, dicho) {
			continue
		}
		igual := -1
		for i := range out {
			if parecido(out[i].Texto, texto) >= 0.65 {
				igual = i
				break
			}
		}
		if igual >= 0 {
			l := &out[igual]
			ya := false
			for _, c := range cambios {
				ya = ya || c.Texto == l.Texto
			}
			if !ya {
				l.Confianza, l.Actualizada = min(l.Confianza+1, 5), hora
				cambios = append(cambios, Cambio{"reforzada", l.Texto})
			}
			continue
		}
		f, _ := x.Confianza.Float64()
		out = append(out, Leccion{ID: nuevoID(), Texto: texto, Tema: limpio(x.Tema, 60), Cita: cita,
			Confianza: max(1, min(4, int(math.Round(f)))), De: de, Conversacion: conv, Creada: hora, Actualizada: hora})
		cambios = append(cambios, Cambio{"nueva", texto})
	}
	// Cuaderno lleno: se olvidan antes las notas menos fiables y más antiguas.
	for len(out) > maxLecciones {
		peor := 0
		for i, l := range out {
			if l.Confianza < out[peor].Confianza || l.Confianza == out[peor].Confianza && l.Actualizada < out[peor].Actualizada {
				peor = i
			}
		}
		out = append(out[:peor], out[peor+1:]...)
	}
	return out, cambios
}
