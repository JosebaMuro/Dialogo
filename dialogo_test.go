package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type banco struct {
	t   *testing.T
	a   *App
	url string
	mu  sync.Mutex
	pet []map[string]any
	ses []string
}

func montar(t *testing.T, pausa time.Duration, modelo http.Handler) *banco {
	esperaBase = 5 * time.Millisecond
	b := &banco{t: t}
	if modelo == nil {
		modelo = modeloFalso(pausa, func(r *http.Request, c map[string]any) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.pet, b.ses = append(b.pet, c), append(b.ses, r.Header.Get("X-Session-Id"))
		})
	}
	llm := httptest.NewServer(modelo)
	ctx, c := context.WithCancel(context.Background())
	a, err := nuevaApp(ctx, t.TempDir(), "español")
	if err != nil {
		t.Fatal(err)
	}
	a.alm.conexion("freellmapi").URL = llm.URL + "/v1"
	s := httptest.NewServer(a.rutas())
	b.a, b.url = a, s.URL
	t.Cleanup(func() {
		c()
		s.CloseClientConnections()
		llm.CloseClientConnections()
		time.Sleep(30 * time.Millisecond)
	})
	return b
}

func (b *banco) api(metodo, ruta string, cuerpo any, dst any) int {
	j, _ := json.Marshal(cuerpo)
	req, _ := http.NewRequest(metodo, b.url+"/api/"+ruta, strings.NewReader(string(j)))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	if dst != nil {
		json.NewDecoder(res.Body).Decode(dst)
	}
	return res.StatusCode
}

func (b *banco) esperar(id, estado string) *Conversacion {
	b.t.Helper()
	for fin := time.Now().Add(8 * time.Second); time.Now().Before(fin); time.Sleep(10 * time.Millisecond) {
		c := &Conversacion{}
		b.api("GET", "conversaciones/"+id, nil, c)
		if c.Estado == estado {
			time.Sleep(20 * time.Millisecond)
			return c
		}
	}
	b.t.Fatal("no llegó a " + estado)
	return nil
}

func (b *banco) empezar(turnos, repaso int) string {
	var x struct{ ID string }
	if e := b.api("POST", "conversaciones", map[string]any{"tema": "Cómo aprender un oficio", "modo": "clase", "turnos": fmt.Sprint(turnos), "repaso": repaso, "pausa": "0"}, &x); e != 200 {
		b.t.Fatal("estado", e)
	}
	return x.ID
}

func quien(c *Conversacion) (s string) {
	for _, m := range c.Mensajes {
		s += m.De[:1]
	}
	return
}

func TestAprendenElUnoDelOtro(t *testing.T) {
	b := montar(t, 0, nil)
	c := b.esperar(b.empezar(6, 1), "terminada")
	if strings.ReplaceAll(quien(c), "r", "") != "ababab" {
		t.Fatal("no alternan:", quien(c))
	}
	s, err := abrirAlmacen(b.a.dir) // la memoria está en disco
	if err != nil {
		t.Fatal(err)
	}
	for id, otro := range map[string]string{"a": "Bruno", "b": "Vera"} {
		if len(s.Lecciones[id]) < 2 {
			t.Fatal(id, "no aprende")
		}
		for _, l := range s.Lecciones[id] {
			ok := false
			for _, m := range c.Mensajes {
				ok = ok || m.Nombre == otro && strings.Contains(m.Texto, l.Cita)
			}
			if l.De != otro || !ok {
				t.Fatal("cita inventada", l)
			}
		}
	}
	b.mu.Lock()
	n := len(b.pet)
	if b.ses[0] == b.ses[1] {
		t.Fatal("cada agente necesita su sesión")
	}
	b.mu.Unlock()
	b.esperar(b.empezar(2, 1), "terminada")
	if x, _ := json.Marshal(b.pet[n]); !strings.Contains(string(x), "N1 (confianza") {
		t.Fatal("no usa lo aprendido")
	}
}

func TestPausarIntervenirSeguir(t *testing.T) {
	b := montar(t, 3*time.Millisecond, nil)
	id := b.empezar(4, 1)
	if e := b.api("POST", "conversaciones", map[string]any{"tema": "x", "modo": "clase", "turnos": 2, "repaso": 1, "pausa": 0}, nil); e != 409 {
		t.Fatal(e)
	}
	b.api("POST", "conversaciones/"+id+"/pausar", struct{}{}, nil)
	if c := b.esperar(id, "pausada"); c.hechos() > 1 {
		t.Fatal("no pausa")
	}
	b.api("POST", "conversaciones/"+id+"/decir", map[string]string{"texto": "Poned un ejemplo"}, nil)
	b.api("POST", "conversaciones/"+id+"/seguir", struct{}{}, nil)
	if c := b.esperar(id, "terminada"); !strings.Contains(quien(c), "m") || c.hechos() != 4 {
		t.Fatal(quien(c))
	}
	b.api("POST", "conversaciones/"+id+"/seguir", map[string]int{"turnos": 2}, nil)
	time.Sleep(50 * time.Millisecond)
	if c := b.esperar(id, "terminada"); c.hechos() != 6 {
		t.Fatal(c.hechos())
	}
}

func TestTerminarRepasaLoDicho(t *testing.T) {
	b := montar(t, 5*time.Millisecond, nil)
	id := b.empezar(6, 10)
	for c := (&Conversacion{}); c.hechos() < 2; time.Sleep(5 * time.Millisecond) {
		c = &Conversacion{}
		b.api("GET", "conversaciones/"+id, nil, c)
	}
	b.api("POST", "conversaciones/"+id+"/terminar", struct{}{}, nil)
	if c := b.esperar(id, "terminada"); quien(c) != "abrr" {
		t.Fatal(quien(c))
	}
}

func TestReintentaSola(t *testing.T) {
	esperaReintento = 20 * time.Millisecond
	defer func() { esperaReintento = 10 * time.Second }()
	var mu sync.Mutex
	n, buenos := 0, modeloFalso(0, nil)
	b := montar(t, 0, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		if k > 2 && k < 12 { // se cae después de dos turnos y vuelve más tarde
			http.Error(w, `{"error":{"message":"sin cuota"}}`, 429)
			return
		}
		buenos.ServeHTTP(w, r)
	}))
	if c := b.esperar(b.empezar(4, 2), "terminada"); c.hechos() != 4 || strings.ReplaceAll(quien(c), "r", "") != "abab" {
		t.Fatal(quien(c))
	}
}

func TestReintentoSePuedePararYAdelantar(t *testing.T) {
	esperaReintento = time.Hour
	defer func() { esperaReintento = 10 * time.Second }()
	n := make(chan bool, 100)
	b := montar(t, 0, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n <- true
		http.Error(w, `{"error":{"message":"sin cuota"}}`, 429)
	}))
	id := b.empezar(4, 1)
	if c := b.esperar(id, "reintentando"); !strings.Contains(c.Error, "sin cuota") || c.Reintento < time.Now().UnixMilli() || len(n) != 3 {
		t.Fatalf("%+v %d", c, len(n))
	}
	b.api("POST", "conversaciones/"+id+"/seguir", struct{}{}, nil)
	for i := 0; len(n) < 6 && i < 300; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	b.esperar(id, "reintentando")
	b.api("POST", "conversaciones/"+id+"/pausar", struct{}{}, nil)
	if c := b.esperar(id, "pausada"); c.Error != "" || c.Reintento != 0 || len(n) != 6 {
		t.Fatal(c.Error, len(n))
	}
}

func TestErrorSinArregloPausa(t *testing.T) {
	b := montar(t, 0, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "{}", 401) }))
	if c := b.esperar(b.empezar(4, 1), "pausada"); !strings.Contains(c.Error, "rechaza la clave") {
		t.Fatal(c.Error)
	}
}

func TestPausarYaCortaUnModeloAtascado(t *testing.T) {
	suelta := make(chan bool)
	b := montar(t, 0, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-suelta:
		}
	}))
	defer close(suelta)
	id := b.empezar(4, 1)
	b.esperar(id, "en marcha")
	b.api("POST", "conversaciones/"+id+"/pausar", struct{}{}, nil)
	b.api("POST", "conversaciones/"+id+"/pausar", struct{}{}, nil)
	if c := b.esperar(id, "pausada"); c.Error != "" || c.hechos() != 0 {
		t.Fatal(c.Error)
	}
}

func TestOrdenadorCompartido(t *testing.T) {
	var mu sync.Mutex
	var vistos []string
	guion := []string{
		"Empiezo.\n```archivo suma.js\nmodule.exports = (a, b) => a + b;\n```\n```ejecutar prueba.js\n```",
		"Faltaba la prueba.\n```archivo prueba.js\nconsole.log(require('./suma.js')(2, 3));\n```\n```ejecutar prueba.js\n```",
		"Da 5. Te toca.",
		"Lo reviso.\n```archivo ../fuera.js\nx\n```\n```archivo LEEME.txt\nhecho\n```",
	}
	n := 0
	b := montar(t, 0, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c struct{ Messages []Rol }
		json.NewDecoder(r.Body).Decode(&c)
		mu.Lock()
		defer mu.Unlock()
		x := `{"nuevas":[],"cambios":[]}`
		if !strings.Contains(c.Messages[0].Content, `"nuevas"`) {
			j, _ := json.Marshal(c.Messages)
			vistos = append(vistos, string(j))
			x = guion[n]
			n++
		}
		j, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": x}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(j)
	}))
	// Hace de pantalla: contesta a lo que se manda ejecutar.
	res, err := http.Get(b.url + "/api/eventos")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go func() {
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		for ev := ""; sc.Scan(); {
			if e, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				ev = e
			} else if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok && ev == "ejecutar" {
				var x struct {
					ID       string
					Archivos map[string]string
				}
				json.Unmarshal([]byte(d), &x)
				r := map[string]any{"salida": "5", "escritos": map[string]string{"salida/r.txt": "5", "../mal": "x"}}
				if x.Archivos["suma.js"] == "" {
					r = map[string]any{"error": "falta suma.js"}
				}
				b.api("POST", "ejecuciones/"+x.ID, r, nil)
			}
		}
	}()
	var y struct{ ID string }
	b.api("POST", "conversaciones", map[string]any{"tema": "una suma", "modo": "equipo", "turnos": 2, "repaso": 5, "pausa": 0, "ordenador": true}, &y)
	c := b.esperar(y.ID, "terminada")
	if c.hechos() != 2 || !strings.HasPrefix(quien(c), "aoaoabo") {
		t.Fatal("turnos", c.hechos(), quien(c))
	}
	if x := c.Mensajes[1].Texto; !strings.Contains(x, "suma.js guardado") || !strings.Contains(x, "no existe") {
		t.Fatal(x)
	}
	if x := c.Mensajes[3].Texto; !strings.Contains(x, "\n5\n") || !strings.Contains(x, "Guardó salida/r.txt") || !strings.Contains(x, "No se guardó ../mal") {
		t.Fatal(x)
	}
	if x := c.Mensajes[6].Texto; !strings.Contains(x, "../fuera.js no se ha guardado") {
		t.Fatal(x)
	}
	if !strings.Contains(vistos[1], "[Ordenador] suma.js guardado") || !strings.Contains(vistos[3], "prueba.js (") {
		t.Fatal("los agentes no ven el ordenador")
	}
	var ls []Archivo
	b.api("GET", "conversaciones/"+y.ID+"/archivos", nil, &ls)
	if len(ls) != 4 {
		t.Fatal(ls)
	}
	dir := b.a.ordenador(y.ID).dir
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "fuera.js")); err == nil {
		t.Fatal("ha escrito fuera")
	}
	b.api("DELETE", "conversaciones/"+y.ID, nil, nil)
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("no se borra con la conversación")
	}
}

func TestOrdenadorNoSale(t *testing.T) {
	base := t.TempDir()
	o := &Ordenador{dir: filepath.Join(base, "pc")}
	os.WriteFile(filepath.Join(base, "secreto.txt"), []byte("s"), 0o600)
	o.guardar("a.txt", []byte("x"), 10)
	os.Symlink(filepath.Join(base, "secreto.txt"), filepath.Join(o.dir, "enlace.txt"))
	for _, n := range []string{"../secreto.txt", "a/../../secreto.txt", filepath.Join(base, "secreto.txt"), "enlace.txt", "", ".", "..", ".oculto", "a\\b", "a/b/c/d/e/f/g"} {
		if b, err := o.leer(n); err == nil {
			t.Error("lee", n, string(b))
		}
		if n != "enlace.txt" && o.guardar(n, []byte("x"), 10) == nil {
			t.Error("escribe", n)
		}
	}
	if o.guardar("enlace.txt", []byte("pisado"), 10); string(must(os.ReadFile(filepath.Join(base, "secreto.txt")))) != "s" {
		t.Error("escribe a través de un enlace")
	}
	if o.guardar("grande", make([]byte, 11), 10) == nil {
		t.Error("no limita el tamaño")
	}
	for i := 0; i < maxArchivos+5; i++ {
		o.guardar(fmt.Sprint("f", i), []byte("x"), 10)
	}
	if n := len(o.lista()); n > maxArchivos {
		t.Error("no limita la cantidad", n)
	}
}

func must(b []byte, _ error) []byte { return b }

func TestLeerAcciones(t *testing.T) {
	as := leerAcciones("Hola\n```js archivo ./a.js\nlet x = 1;\n```\n```ejecutar a.js\n```leer `b.txt`\n```\n```js\nsolo un ejemplo\n```\n```archivo c.js\na medias")
	s := ""
	for _, a := range as {
		s += fmt.Sprint(a.Orden, ":", a.Nombre, ":", a.Cortado, " ")
	}
	if s != "archivo:a.js:false ejecutar:a.js:true leer:b.txt:false archivo:c.js:true " || as[0].Texto != "let x = 1;\n" {
		t.Fatal(s)
	}
	if r := resumirArchivos("a\n```archivo x.js\n1\n2\n```\nb\n```js\nc\n```"); r != "a\n(guardó x.js)\nb\n```js\nc\n```" {
		t.Fatal(r)
	}
}

func TestSeguridad(t *testing.T) {
	b := montar(t, 0, nil)
	prueba := func(f func(*http.Request)) int {
		r, _ := http.NewRequest("DELETE", b.url+"/api/agentes/a/lecciones", nil)
		f(r)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if e := prueba(func(r *http.Request) { r.Header.Set("Origin", "http://malo.example") }); e != 403 {
		t.Fatal("origen ajeno", e)
	}
	if e := prueba(func(r *http.Request) { r.Host = "malo.example" }); e != 403 {
		t.Fatal("dominio ajeno", e)
	}
	// La clave no sale nunca, y no viaja a otro servidor al cambiar la dirección.
	b.api("PUT", "conexiones/ollama", map[string]string{"nombre": "X", "url": "http://uno:1/v1", "clave": "SECRETA"}, nil)
	var todo json.RawMessage
	b.api("GET", "estado", nil, &todo)
	if strings.Contains(string(todo), "SECRETA") || !strings.Contains(string(todo), `"tieneClave":true`) {
		t.Fatal("la clave se ve")
	}
	b.api("PUT", "conexiones/ollama", map[string]string{"nombre": "X", "url": "http://uno:1/v2"}, nil)
	if b.a.alm.conexion("ollama").Clave == "" {
		t.Fatal("se perdió la clave")
	}
	b.api("PUT", "conexiones/ollama", map[string]string{"nombre": "X", "url": "http://dos:1/v1"}, nil)
	if b.a.alm.conexion("ollama").Clave != "" {
		t.Fatal("la clave acabaría en otro servidor")
	}
	b.a.ficha = "f1"
	if e := prueba(func(*http.Request) {}); e != 403 {
		t.Fatal("sin ficha", e)
	}
	if e := prueba(func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "ficha", Value: "f1"}) }); e != 200 {
		t.Fatal("con ficha", e)
	}
}

func TestValida(t *testing.T) {
	b := montar(t, 0, nil)
	for _, c := range []map[string]any{{"tema": " ", "modo": "clase", "turnos": 4, "repaso": 1, "pausa": 0}, {"tema": "x", "modo": "nada", "turnos": 4, "repaso": 1, "pausa": 0},
		{"tema": "x", "modo": "clase", "turnos": "", "repaso": 1, "pausa": 0}, {"tema": "x", "modo": "clase", "turnos": 9999, "repaso": 1, "pausa": 0}} {
		if e := b.api("POST", "conversaciones", c, nil); e != 400 {
			t.Fatal(c, e)
		}
	}
	if e := b.api("DELETE", "conexiones/freellmapi", nil, nil); e != 409 {
		t.Fatal("borra una conexión en uso", e)
	}
	if e := b.api("GET", "conversaciones/..%2f..%2fagentes", nil, nil); e != 404 {
		t.Fatal(e)
	}
}

func TestCliente(t *testing.T) {
	esperaBase = time.Millisecond
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c map[string]any
		json.NewDecoder(r.Body).Decode(&c)
		n++
		sse := func(x string) { w.Header().Set("Content-Type", "text/event-stream"); fmt.Fprint(w, x) }
		switch n {
		case 1:
			sse("data: {\"error\":{\"message\":\"roto\"}}\n\n")
		case 2:
			sse("data: {\"choices\":[{\"delta\":{\"content\":\"<think>x</think>canción\"}}]}\n\ndata: [DONE]\n\n")
		case 3:
			http.Error(w, `{"error":{"message":"Use 'max_completion_tokens' instead"}}`, 400)
		case 4:
			if c["max_completion_tokens"] == nil || c["max_tokens"] != nil {
				t.Error("no adapta el parámetro")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"content":"directo"}}]}`)
		}
	}))
	defer s.Close()
	for _, quiero := range []string{"canción", "directo"} {
		if x, _, err := chat(context.Background(), Destino{Nombre: "x", URL: s.URL, Modelo: "m"}, Peticion{MaxTokens: 5}, nil); err != nil || x != quiero {
			t.Fatal(x, err)
		}
	}
}

func TestCuaderno(t *testing.T) {
	dicho, cita := "El acero al carbono se templa mejor en aceite tibio.", "se templa mejor en aceite tibio"
	nota := func(c int) []Leccion {
		return []Leccion{{ID: "x", Texto: "El acero se templa en aceite", Tema: "temple", Confianza: c}}
	}
	usar := func(ls []Leccion, j string) ([]Leccion, []Cambio) {
		r, ok := leerRepaso("Claro: ```json\n" + j + "\n```")
		if !ok {
			t.Fatal("no lee", j)
		}
		return aplicarRepaso(ls, r, ls, dicho, "B", "c", "2026")
	}
	if l, _ := usar(nil, `{"nuevas":[{"texto":"La luna está hecha de queso curado","cita":"la luna es de queso"}]}`); len(l) != 0 {
		t.Fatal("acepta una cita falsa")
	}
	if l, _ := usar(nil, `{"nuevas":["mal",{"texto":"El acero se templa en aceite tibio","cita":"`+cita+`","confianza":"3"}]}`); len(l) != 1 || l[0].Confianza != 3 {
		t.Fatal(l)
	}
	if l, _ := usar(nota(2), `{"nuevas":[{"texto":"El acero se templa en aceite","cita":"`+cita+`"}]}`); len(l) != 1 || l[0].Confianza != 3 {
		t.Fatal("no refuerza", l)
	}
	viejas := nota(2)
	if l, _ := usar(viejas, `{"cambios":[{"nota":"N1","accion":"corregir","texto":"Se templa en aceite tibio","cita":"`+cita+`"}]}`); l[0].Antes[0] != "El acero se templa en aceite" || viejas[0].Antes != nil {
		t.Fatal("no corrige", l)
	}
	if l, _ := usar(nota(1), `{"cambios":[{"nota":"N1","accion":"dudar","cita":"`+cita+`"}]}`); len(l) != 0 {
		t.Fatal("no olvida")
	}
	if _, c := usar(nota(1), `{"cambios":[{"nota":"N9","accion":"dudar","cita":"`+cita+`"},null],"nuevas":"x"}`); len(c) != 0 {
		t.Fatal(c)
	}
	ls := append(nota(2), Leccion{ID: "y", Texto: "El pan fermenta despacio en frío", Tema: "pan"})
	if r := recordar(ls, "fermentar pan", 8); len(r) != 1 || r[0].ID != "y" {
		t.Fatal(r)
	}
}

func TestVista(t *testing.T) {
	var rs []string
	for _, r := range vista("a", "t", []Mensaje{{De: "a", Texto: "1"}, {De: "repaso"}, {De: "b", Texto: "2"}, {De: "mod", Texto: "3"}}, 1000) {
		rs = append(rs, r.Role)
	}
	if !reflect.DeepEqual(rs, []string{"user", "assistant", "user"}) {
		t.Fatal(rs)
	}
	var ms []Mensaje
	for i := 0; i < 10; i++ {
		ms = append(ms, Mensaje{De: []string{"a", "b"}[i%2], Texto: strings.Repeat("x", 100)})
	}
	if v := vista("a", "t", ms, 250); len(v) != 3 {
		t.Fatal("no respeta el espacio", len(v))
	}
}

func ids(e Equipo) (s []string) {
	for _, v := range variantes(e) {
		s = append(s, v.ID)
		if !strings.HasPrefix(e.Sistema, "android") {
			for _, f := range v.Ficheros {
				if paquetes[f].SHA256 == "" {
					panic("sin suma: " + f)
				}
			}
		}
	}
	return
}

func TestVariantesPorHardware(t *testing.T) {
	g := func(f string) []GPU { return []GPU{{Fabricante: f}} }
	for _, c := range []struct {
		e Equipo
		q string
	}{
		{Equipo{Sistema: "windows/amd64", GPUs: g("nvidia"), CUDA: 13.5, Compute: 8.6}, "cuda13 vulkan cpu"},
		{Equipo{Sistema: "windows/amd64", GPUs: g("nvidia"), CUDA: 13.1, Compute: 6.1}, "cuda12 vulkan cpu"},
		{Equipo{Sistema: "linux/amd64", GPUs: g("nvidia")}, "vulkan cpu"},
		{Equipo{Sistema: "windows/amd64", GPUs: g("amd")}, "rocm vulkan cpu"},
		{Equipo{Sistema: "linux/amd64", GPUs: g("amd")}, "vulkan cpu"},
		{Equipo{Sistema: "linux/amd64", GPUs: g("amd"), ROCm: "/opt/rocm/lib"}, "rocm vulkan cpu"},
		{Equipo{Sistema: "linux/amd64", GPUs: g("intel"), NPU: "Intel NPU"}, "openvino openvino-npu vulkan cpu"},
		{Equipo{Sistema: "linux/amd64", GPUs: g("intel"), OneAPI: "-"}, "sycl openvino vulkan cpu"},
		{Equipo{Sistema: "windows/amd64", GPUs: g("intel"), NPU: "Intel(R) AI Boost"}, "sycl openvino openvino-npu vulkan cpu"},
		{Equipo{Sistema: "windows/amd64", GPUs: append(g("amd"), g("nvidia")...), CUDA: 12.9, Compute: 8.6}, "cuda12 rocm vulkan cpu"},
		{Equipo{Sistema: "windows/amd64"}, "cpu"},
		{Equipo{Sistema: "windows/arm64", GPUs: g("qualcomm")}, "adreno vulkan cpu"},
		{Equipo{Sistema: "linux/arm64", GPUs: g("qualcomm")}, "hexagon adreno vulkan cpu"},
		{Equipo{Sistema: "android/arm64", GPUs: g("qualcomm"), Hilos: 6}, "hexagon adreno cpu cpu4"},
		{Equipo{Sistema: "android/arm64", Hilos: 4}, "cpu"},
	} {
		if r := strings.Join(ids(c.e), " "); r != c.q {
			t.Errorf("%+v\n da %s\n y no %s", c.e, r, c.q)
		}
	}
}

func TestOrden(t *testing.T) {
	ms := []Medida{{Variante: "npu", Turno: 1, Acierta: false}, {Variante: "cpu", Turno: 9, Acierta: true}, {Variante: "rota", Error: "x"}, {Variante: "gpu", Turno: 2, Acierta: true}}
	ordenar(ms)
	s := ""
	for _, m := range ms {
		s += m.Variante + " "
	}
	if s != "gpu cpu npu rota " {
		t.Fatal(s)
	}
}

func TestDeteccion(t *testing.T) {
	d := t.TempDir()
	pon := func(r, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, r)), 0o755)
		os.WriteFile(filepath.Join(d, r), []byte(s+"\n"), 0o644)
	}
	pon("class/drm/card1/device/vendor", "0x1002")
	pon("class/drm/card1/device/mem_info_vram_total", "8589934592")
	pon("class/accel/accel0/device/vendor", "0x8086")
	e := Equipo{}
	detectarLinux(&e, d)
	if !e.tiene("amd") || e.GPUs[0].MB != 8192 || e.NPU == "" {
		t.Fatalf("%+v", e)
	}
	for i, f := range []string{"1800000", "1800000", "2800000", "2800000", "2800000", "3200000"} {
		pon(fmt.Sprintf("cpu/cpu%d/cpufreq/cpuinfo_max_freq", i), f)
	}
	if n := nucleosRapidos(filepath.Join(d, "cpu")); n != 4 {
		t.Fatal(n)
	}
	for s, q := range map[string]string{"| Driver Version: 610.2  CUDA Version: 13.5 |": "13.5", "CUDA UMD Version: 13.1 |": "13.1"} {
		if m := reCUDA.FindStringSubmatch(s); m == nil || m[1] != q {
			t.Fatal(s, m)
		}
	}
}

func TestDescargaReanudaYComprueba(t *testing.T) {
	dato := []byte(strings.Repeat("hola", 5000))
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 { // corta a mitad
			w.Header().Set("Content-Length", fmt.Sprint(len(dato)))
			w.Write(dato[:7000])
			return
		}
		if r.Header.Get("Range") != "bytes=7000-" {
			t.Error("no reanuda:", r.Header.Get("Range"))
		}
		http.ServeContent(w, r, "x", time.Time{}, strings.NewReader(string(dato)))
	}))
	defer s.Close()
	f := filepath.Join(t.TempDir(), "x.gguf")
	nada := func(a, b int64) {}
	if err := descargar(context.Background(), s.URL, f, "00", nada); err == nil {
		t.Fatal("acepta una suma falsa")
	}
	n = 0
	if err := descargar(context.Background(), s.URL, f, "", nada); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != string(dato) {
		t.Fatal("contenido distinto")
	}
}

func TestExtraerNoEscapa(t *testing.T) {
	for _, h := range []tar.Header{{Name: "../fuera", Typeflag: tar.TypeReg}, {Name: "x", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}} {
		f := filepath.Join(t.TempDir(), "x.tar.gz")
		w, _ := os.Create(f)
		g := gzip.NewWriter(w)
		z := tar.NewWriter(g)
		z.WriteHeader(&h)
		z.Close()
		g.Close()
		w.Close()
		if extraer(f, t.TempDir()) == nil {
			t.Fatal("deja pasar", h.Name)
		}
	}
}

func TestEnlaces(t *testing.T) {
	if u, n, err := enlaceModelo("https://huggingface.co/a/b/blob/main/M-Q4_0.gguf?x=1"); err != nil || n != "M-Q4_0.gguf" || u != "https://huggingface.co/a/b/resolve/main/M-Q4_0.gguf" {
		t.Fatal(u, n, err)
	}
	for _, s := range []string{"http://x/m.gguf", "file:///m.gguf", "https://x/m.zip", "https://x/m-00001-of-00002.gguf", ""} {
		if _, _, err := enlaceModelo(s); err == nil {
			t.Fatal("acepta", s)
		}
	}
}

func TestCatalogo(t *testing.T) {
	visto := map[string]bool{}
	for _, m := range catalogo {
		if _, n, err := enlaceModelo(m.URL); err != nil || visto[n] || visto[m.ID] {
			t.Error(m.ID, err)
		} else {
			visto[n], visto[m.ID] = true, true
		}
		if m.GB <= 0 || float64(m.RAM) < m.GB*1000*1.5 {
			t.Error(m.ID, "memoria mal estimada")
		}
	}
}
