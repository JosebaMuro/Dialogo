package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Un modelo de mentira con respuestas escritas de antemano: sirve para la demostración y para las pruebas.

var guion = [][3]string{
	{"Repasar leyendo da sensación de saber, pero recordar sin mirar fija mejor lo aprendido. Yo mediría el recuerdo una semana después, no al terminar.", "Recordar sin mirar fija mejor lo aprendido que releer", "recordar sin mirar fija mejor lo aprendido"},
	{"En el taller nadie aprende mirando. Se aprende fallando una pieza barata antes de tocar la buena, con alguien que te corrija en el momento.", "Conviene practicar primero donde equivocarse sale barato", "Se aprende fallando una pieza barata antes de tocar la buena"},
	{"Fallar sirve si la corrección llega pronto. Además conviene espaciar la práctica: cuatro ratos en días distintos rinden más que una tarde entera.", "Espaciar la práctica en varios días rinde más que concentrarla", "cuatro ratos en días distintos rinden más que una tarde entera"},
	{"De acuerdo en espaciar, pero mezcla también los ejercicios. Si repites siempre el mismo corte, aprendes el corte y no a elegir cuál toca.", "Mezclar tipos de ejercicio enseña a elegir qué técnica usar", "Si repites siempre el mismo corte, aprendes el corte y no a elegir cuál toca"},
	{"Eso encaja con un límite mío: suelo medir si alguien ejecuta bien, no si elige bien. Cambiaría la prueba para que el problema no diga qué método usar.", "Una buena prueba no indica qué método hay que usar", "Cambiaría la prueba para que el problema no diga qué método usar"},
	{"Y yo añadiría explicar el trabajo a otro. Cuando el aprendiz me lo cuenta, los huecos aparecen solos y sé qué repetir mañana.", "Explicar algo a otra persona descubre los huecos propios", "Cuando el aprendiz me lo cuenta, los huecos aparecen solos"},
}

var reOtro = regexp.MustCompile(`Acabas de conversar con (.+?) y repasas`)

func modeloFalso(pausa time.Duration, visto func(*http.Request, map[string]any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Write([]byte(`{"data":[{"id":"demo"}]}`))
			return
		}
		var b struct{ Messages []Rol }
		var todo map[string]any
		d := json.NewDecoder(r.Body)
		var crudo json.RawMessage
		d.Decode(&crudo)
		json.Unmarshal(crudo, &b)
		json.Unmarshal(crudo, &todo)
		if visto != nil {
			visto(r, todo)
		}
		if len(b.Messages) == 0 {
			http.Error(w, `{"error":{"message":"sin mensajes"}}`, 400)
			return
		}
		texto := ""
		if m := reOtro.FindStringSubmatch(b.Messages[0].Content); m != nil {
			nuevas := []map[string]any{}
			for _, p := range strings.Split(b.Messages[len(b.Messages)-1].Content, "\n\n") {
				for _, g := range guion {
					if strings.HasPrefix(p, m[1]+":") && strings.Contains(p, g[2]) {
						nuevas = append(nuevas, map[string]any{"texto": g[1], "tema": "aprendizaje", "cita": g[2], "confianza": 3})
					}
				}
			}
			j, _ := json.Marshal(map[string]any{"nuevas": nuevas, "cambios": []any{}})
			texto = "```json\n" + string(j) + "\n```"
		} else {
			ult := -1
			for _, m := range b.Messages[1:] {
				for i, g := range guion {
					if strings.Contains(m.Content, g[2]) {
						ult = i
					}
				}
			}
			texto = guion[(ult+1)%len(guion)][0]
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Routed-Via", "demo/guion")
		for _, p := range strings.SplitAfter(texto, " ") {
			j, _ := json.Marshal(p)
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", j)
			w.(http.Flusher).Flush()
			if pausa > 0 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(pausa):
				}
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
}

func (a *App) ponerDemo(pausa time.Duration) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	go http.Serve(l, modeloFalso(pausa, nil))
	a.alm.Conexiones = []Conexion{{ID: "demo", Nombre: "Demostración", URL: "http://" + l.Addr().String() + "/v1"}}
	for _, g := range a.alm.Agentes {
		g.Conexion, g.Modelo = "demo", "demo"
	}
}
