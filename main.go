// Diálogo: dos agentes de IA conversan y aprenden uno del otro, con modelos locales o por API.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const version = "1.3.0"

func variable(n, def string) string {
	if v := os.Getenv(n); v != "" {
		return v
	}
	return def
}

func carpetaDatos() string {
	if d := os.Getenv("DIALOGO_DATOS"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Dialogo")
		}
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "dialogo")
	}
	casa, err := os.UserHomeDir()
	if err != nil {
		return "dialogo-datos"
	}
	return filepath.Join(casa, ".local", "share", "dialogo")
}

func navegador(u string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "android":
		return
	default:
		c = exec.Command("xdg-open", u)
	}
	if c.Start() == nil {
		go c.Wait()
	}
}

// Android no tiene /etc/resolv.conf: la aplicación pasa los servidores DNS del móvil.
func prepararRed() {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 0
	if s := strings.Split(os.Getenv("DIALOGO_DNS"), ","); s[0] != "" {
		i := 0
		d := &net.Dialer{Timeout: 10 * time.Second, Resolver: &net.Resolver{PreferGo: true,
			Dial: func(ctx context.Context, red, _ string) (net.Conn, error) {
				i++
				return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, red, net.JoinHostPort(s[i%len(s)], "53"))
			}}}
		t.DialContext = d.DialContext
	}
	clienteHTTP.Transport = t
}

func yaAbierto(u string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	res, err := c.Get(u + "/api/ping")
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var x struct{ App string }
	return json.NewDecoder(res.Body).Decode(&x) == nil && x.App == "dialogo"
}

func fatal(f string, x ...any) {
	fmt.Fprintf(os.Stderr, f+"\n", x...)
	if runtime.GOOS == "windows" { // que dé tiempo a leerlo si se abrió con doble clic
		time.Sleep(15 * time.Second)
	}
	os.Exit(1)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-ejecutar-python" { // uso interno: ver python.go
		procesoPython()
		return
	}
	puerto := flag.String("puerto", variable("DIALOGO_PUERTO", "4000"), "puerto de la página")
	host := flag.String("host", variable("DIALOGO_HOST", "127.0.0.1"), "dirección en la que escucha; no hay contraseña, así que no la abras a una red en la que no confíes")
	datos := flag.String("datos", carpetaDatos(), "carpeta de memoria, conversaciones y modelos")
	idioma := flag.String("idioma", variable("DIALOGO_IDIOMA", "español"), "idioma en el que hablan los agentes")
	sinNav := flag.Bool("sin-navegador", os.Getenv("DIALOGO_SIN_NAVEGADOR") != "", "no abrir el navegador")
	demo := flag.Bool("demo", false, "demostración con respuestas de guion, sin IA real y con memoria aparte")
	ver := flag.Bool("version", false, "mostrar la versión")
	hw := flag.Bool("hardware", false, "mostrar el hardware detectado y los motores que se probarían")
	flag.Parse()
	if *ver {
		fmt.Println("Diálogo", version, "con llama.cpp", versionMotor, "y Python", versionPython)
		return
	}
	if *hw {
		e := detectar()
		b, _ := json.MarshalIndent(map[string]any{"equipo": e, "variantes": variantes(e)}, "", "  ")
		fmt.Println(string(b))
		return
	}
	prepararRed()
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()

	u := "http://localhost:" + *puerto
	l, err := net.Listen("tcp", net.JoinHostPort(*host, *puerto))
	if err != nil {
		if yaAbierto(u) {
			fmt.Println("Diálogo ya estaba abierto en", u)
			navegador(u)
			return
		}
		fatal("El puerto %s está ocupado. Prueba con otro: dialogo -puerto 4001", *puerto)
	}
	dir, err := filepath.Abs(*datos)
	if err != nil {
		fatal("%v", err)
	}
	if *demo {
		dir = filepath.Join(dir, "demo")
	}
	a, err := nuevaApp(ctx, dir, *idioma)
	if err != nil {
		fatal("%v", err)
	}
	a.ficha, a.salir = os.Getenv("DIALOGO_FICHA"), parar
	if *demo {
		a.ponerDemo(35 * time.Millisecond)
	}
	srv := &http.Server{Handler: a.rutas(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
	fmt.Println("Diálogo abierto en", u)
	fmt.Println("Datos en", dir)
	if runtime.GOOS != "android" {
		fmt.Println("Para cerrarlo, cierra esta ventana o pulsa Ctrl+C.")
	}
	if runtime.GOOS == "android" { // al morir la aplicación se cierra esta tubería y con ella el motor
		go func() { io.Copy(io.Discard, os.Stdin); parar() }()
	}
	if !*sinNav {
		navegador(u)
	}
	<-ctx.Done()
	a.motor.parada()
	a.motor.pararTodo()
	if a.freellm != nil {
		a.freellm.parar()
	}
	fin, c := context.WithTimeout(context.Background(), 2*time.Second)
	defer c()
	srv.Shutdown(fin)
}
