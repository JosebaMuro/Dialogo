package main

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Prueba el servidor que va en el APK con el Node de este equipo (22.13 o posterior), haciéndole creer que está en Android.
// DIALOGO_PRUEBA_FREELLM=salida/freellmapi go test -run FreeLLMReal -v
func TestFreeLLMReal(t *testing.T) {
	dir := os.Getenv("DIALOGO_PRUEBA_FREELLM")
	if dir == "" {
		t.Skip("falta DIALOGO_PRUEBA_FREELLM")
	}
	tmp := t.TempDir()
	apk := filepath.Join(tmp, "x.apk")
	w, _ := os.Create(apk)
	z := zip.NewWriter(w)
	for _, n := range []string{"server.version", "nodelibs.txt", "server.zip", "cacert.pem"} {
		e, _ := z.Create("assets/freellmapi/" + n)
		r, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(e, r)
		r.Close()
	}
	z.Close()
	w.Close()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("falta Node")
	}
	os.WriteFile(filepath.Join(tmp, "android.js"), []byte("Object.defineProperty(process,'platform',{value:'android'})"), 0o600)
	os.WriteFile(filepath.Join(tmp, "libnode_exec.so"), []byte(fmt.Sprintf("#!/bin/sh\nunset LD_LIBRARY_PATH\nexec %s --require %s/android.js \"$@\"\n", node, tmp)), 0o700)
	t.Setenv("DIALOGO_APK", apk)
	t.Setenv("DIALOGO_LIBS", tmp)

	llm := httptest.NewServer(modeloFalso(0, nil))
	defer llm.Close()
	t.Setenv("FREEAPI_CONFIG_JSON", fmt.Sprintf(`{"customProviders":[{"baseUrl":"%s/v1","label":"prueba","apiKey":"k","models":[{"model":"demo","displayName":"demo"}]}]}`, llm.URL))

	ctx, c := context.WithCancel(context.Background())
	defer c()
	datos := t.TempDir()
	a, err := nuevaApp(ctx, datos, "español")
	if err != nil {
		t.Fatal(err)
	}
	if a.alm.Agentes["a"].Conexion != incluido || a.alm.conexion("freellmapi") != nil {
		t.Fatal("no adopta el incluido")
	}
	srv := httptest.NewServer(a.rutas())
	defer func() { srv.CloseClientConnections(); srv.Close() }()
	b := &banco{t: t, a: a, url: srv.URL}
	ini := time.Now()
	var ms []string
	if e := b.api("GET", "conexiones/incluido/modelos", nil, &ms); e != 200 || len(ms) < 4 {
		_, err := a.freellm.asegurar(ctx)
		t.Fatal("modelos", e, ms, err, string(a.freellm.reg.b))
	}
	t.Logf("primer arranque en %s, %d modelos", time.Since(ini).Round(time.Millisecond), len(ms))
	conv := func(m string) *Conversacion {
		a.mu.Lock()
		for _, g := range a.alm.Agentes {
			g.Modelo = m
		}
		a.mu.Unlock()
		id := b.empezar(2, 1)
		for i := 0; i < 1200; i++ {
			x := &Conversacion{}
			b.api("GET", "conversaciones/"+id, nil, x)
			if x.Estado == "terminada" || x.Estado == "pausada" {
				time.Sleep(50 * time.Millisecond)
				return x
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("no acaba")
		return nil
	}
	x := conv("demo")
	if x.Estado != "terminada" || x.Mensajes[0].Via != "custom/demo" {
		t.Fatalf("%+v", x)
	}
	t.Log("conversación a través de", x.Mensajes[0].Via)
	var p struct{ URL, Ficha string }
	if e := b.api("POST", "freellm/panel", struct{}{}, &p); e != 200 || p.Ficha == "" {
		t.Fatal("panel", e)
	}
	req, _ := http.NewRequest("GET", p.URL+"/api/keys", nil)
	req.Header.Set("Authorization", "Bearer "+p.Ficha)
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 200 {
		t.Fatal("la ficha no abre el panel")
	}
	if r, _ := http.Get(p.URL + "/api/keys"); r.StatusCode != 401 {
		t.Fatal("el panel se abre sin ficha", r.StatusCode)
	}

	// Se cae y vuelve; después, cierre limpio y segundo arranque con la misma cuenta y clave.
	clave := a.freellm.cuenta.Clave
	a.freellm.cmd.Process.Kill()
	<-a.freellm.fin
	if y := conv("demo"); y.Estado != "terminada" {
		t.Fatal("no se recupera", y.Error)
	}
	ini = time.Now()
	a.freellm.parar()
	t.Logf("cierre en %s", time.Since(ini).Round(time.Millisecond))
	a2, err := nuevaApp(ctx, datos, "español")
	if err != nil {
		t.Fatal(err)
	}
	ini = time.Now()
	if _, err := a2.freellm.asegurar(ctx); err != nil || a2.freellm.cuenta.Clave != clave {
		t.Fatal("segundo arranque", err)
	}
	t.Logf("segundo arranque en %s", time.Since(ini).Round(time.Millisecond))
	// Huérfano: otra instancia debe reconocerlo y cerrarlo.
	if _, err := nuevaApp(ctx, datos, "español"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a2.freellm.fin:
	case <-time.After(5 * time.Second):
		a2.freellm.parar()
		t.Fatal("no cierra el huérfano")
	}

	// Sin ningún proveedor, el motivo debe entenderse.
	t.Setenv("FREEAPI_CONFIG_JSON", "")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	a3, err := nuevaApp(ctx, t.TempDir(), "español")
	if err != nil {
		t.Fatal(err)
	}
	defer a3.freellm.parar()
	d, err := a3.freellm.asegurar(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d.Modelo = "auto"
	_, _, err = chat(ctx, d, Peticion{Mensajes: []Rol{{"user", "hola"}}, MaxTokens: 20}, nil)
	t.Log("sin claves:", err)
	if err == nil || !strings.Contains(err.Error(), "añádelas en su panel") {
		t.Fatal(err)
	}
}
