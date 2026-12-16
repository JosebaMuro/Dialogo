package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// FreeLLMAPI dentro del APK. Trae su propio Node; arranca la primera vez que alguien lo necesita,
// crea su cuenta y toma su clave sin que haya que hacer nada. Solo faltan las claves de los proveedores.

const incluido = "incluido"

type FreeLLM struct {
	app  *App
	dir  string
	node string // ejecutable de Node
	apk  string // de dónde salen el servidor, los certificados y la lista de bibliotecas

	turno sync.Mutex // un solo arranque a la vez
	mu    sync.Mutex
	cmd   *exec.Cmd
	fin   chan struct{}
	url   string
	ficha string // sesión del panel
	reg   *cola

	cuenta struct {
		Correo, Contrasena string
		Cifrado            string // protege en disco las claves de los proveedores; si se pierde, hay que volver a ponerlas
		Clave              string
	}
}

func nuevoFreeLLM(a *App) (*FreeLLM, error) {
	f := &FreeLLM{app: a, dir: filepath.Join(a.dir, "freellmapi"), node: filepath.Join(os.Getenv("DIALOGO_LIBS"), "libnode_exec.so"), apk: os.Getenv("DIALOGO_APK")}
	if f.apk == "" {
		return nil, nil
	}
	if _, err := os.Stat(f.node); err != nil {
		return nil, nil
	}
	for _, d := range []string{"datos", "casa", "tmp"} {
		if err := os.MkdirAll(filepath.Join(f.dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	if err := leerJSON(f.rutaCuenta(), &f.cuenta); err != nil {
		return nil, err
	}
	if f.cuenta.Cifrado == "" {
		k := make([]byte, 32)
		rand.Read(k)
		f.cuenta.Correo, f.cuenta.Contrasena, f.cuenta.Cifrado = "movil@dialogo.local", nuevoID(), hex.EncodeToString(k)
		if err := escribirJSON(f.rutaCuenta(), f.cuenta); err != nil {
			return nil, err
		}
	}
	f.matarHuerfano()
	return f, nil
}

func (f *FreeLLM) rutaCuenta() string { return filepath.Join(f.dir, "cuenta.json") }
func (f *FreeLLM) rutaPID() string    { return filepath.Join(f.dir, "proceso") }
func (f *FreeLLM) indice() string {
	return filepath.Join(f.dir, "servidor", "server", "dist", "index.js")
}

// Si la aplicación murió de golpe, su Node puede seguir vivo. Se reconoce por la orden con la que se lanzó.
func (f *FreeLLM) matarHuerfano() {
	pid := 0
	fmt.Sscan(leerTexto(f.rutaPID()), &pid)
	if pid > 1 && strings.Contains(leerTexto(fmt.Sprintf("/proc/%d/cmdline", pid)), f.indice()) {
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
	}
	os.Remove(f.rutaPID())
}

func leerDelAPK(z *zip.ReadCloser, nombre string, w io.Writer) error {
	for _, e := range z.File {
		if e.Name == nombre {
			r, err := e.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			_, err = io.Copy(w, r)
			return err
		}
	}
	return errors.New("la aplicación no trae " + nombre)
}

// Extrae el servidor la primera vez y tras cada actualización, y enlaza las bibliotecas de Node.
func (f *FreeLLM) preparar() (version string, err error) {
	z, err := zip.OpenReader(f.apk)
	if err != nil {
		return "", err
	}
	defer z.Close()
	var sello, mapa bytes.Buffer
	if err := leerDelAPK(z, "assets/freellmapi/server.version", &sello); err != nil {
		return "", err
	}
	version = strings.Fields(sello.String())[0]
	if err := leerDelAPK(z, "assets/freellmapi/nodelibs.txt", &mapa); err != nil {
		return "", err
	}
	// La carpeta de bibliotecas cambia con cada actualización de la aplicación: se enlazan siempre.
	libs := filepath.Join(f.dir, "bibliotecas")
	os.RemoveAll(libs)
	if err := os.MkdirAll(libs, 0o700); err != nil {
		return "", err
	}
	for _, l := range strings.Split(mapa.String(), "\n") {
		if c := strings.Fields(l); len(c) == 2 && !strings.HasPrefix(l, "#") {
			if filepath.Base(c[0]) != c[0] || filepath.Base(c[1]) != c[1] {
				return "", errors.New("lista de bibliotecas no válida")
			}
			if err := os.Symlink(filepath.Join(filepath.Dir(f.node), c[1]), filepath.Join(libs, c[0])); err != nil {
				return "", err
			}
		}
	}
	marca := filepath.Join(f.dir, "servidor", ".completo")
	if leerTexto(marca) == strings.TrimSpace(sello.String()) {
		return version, nil
	}
	f.app.motor.poner("Instalando FreeLLMAPI, solo la primera vez", -1)
	tmp := filepath.Join(f.dir, "servidor.tmp")
	os.RemoveAll(tmp)
	arch := filepath.Join(f.dir, "server.zip")
	w, err := os.Create(arch)
	if err != nil {
		return "", err
	}
	err = errors.Join(leerDelAPK(z, "assets/freellmapi/server.zip", w), w.Close())
	if err == nil {
		err = extraer(arch, tmp)
	}
	os.Remove(arch)
	if err != nil {
		return "", err
	}
	var cert bytes.Buffer
	if err := leerDelAPK(z, "assets/freellmapi/cacert.pem", &cert); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(f.dir, "cacert.pem"), cert.Bytes(), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, ".completo"), sello.Bytes(), 0o600); err != nil {
		return "", err
	}
	os.RemoveAll(filepath.Join(f.dir, "servidor"))
	return version, os.Rename(tmp, filepath.Join(f.dir, "servidor"))
}

func (f *FreeLLM) vivo() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cmd == nil {
		return false
	}
	select {
	case <-f.fin:
		return false
	default:
		return true
	}
}

func (f *FreeLLM) arrancar(ctx context.Context) error {
	version, err := f.preparar()
	if err != nil {
		return fmt.Errorf("no se pudo instalar: %w", err)
	}
	f.app.motor.poner("Arrancando FreeLLMAPI", -1)
	// 3001 es su puerto de siempre; si ya lo usa otra aplicación, cualquiera libre.
	l, err := net.Listen("tcp", "127.0.0.1:3001")
	if err != nil {
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	puerto := l.Addr().(*net.TCPAddr).Port
	l.Close()

	c := exec.Command(f.node, f.indice())
	c.Dir = filepath.Join(f.dir, "servidor")
	for _, v := range os.Environ() { // lo que Android necesita, sin la ficha ni nada nuestro
		if !strings.HasPrefix(v, "DIALOGO_") && !strings.HasPrefix(v, "LD_LIBRARY_PATH=") {
			c.Env = append(c.Env, v)
		}
	}
	d := func(x string) string { return filepath.Join(f.dir, x) }
	c.Env = append(c.Env, "LD_LIBRARY_PATH="+d("bibliotecas"), "HOME="+d("casa"), "TMPDIR="+d("tmp"), "SSL_CERT_FILE="+d("cacert.pem"),
		"NODE_ENV=production", "NODE_OPTIONS=--no-warnings=ExperimentalWarning", fmt.Sprint("PORT=", puerto), "HOST=127.0.0.1",
		"FREEAPI_DB_PATH="+d("datos/freeapi.db"), "FREEAPI_ENV_PATH="+d("datos/.env"), "ENCRYPTION_KEY="+f.cuenta.Cifrado,
		"FREELLMAPI_INSTALL_METHOD=android-apk", "FREEAPI_DB_DIR_HARDENING=1", "FREEAPI_VERSION="+version)
	reg := &cola{}
	if w, err := os.Create(d("registro.txt")); err == nil {
		reg.f = w
	}
	c.Stdout, c.Stderr = reg, reg
	if err := c.Start(); err != nil {
		return err
	}
	fin := make(chan struct{})
	go func() { c.Wait(); close(fin) }()
	f.mu.Lock()
	f.cmd, f.fin, f.reg, f.url, f.ficha = c, fin, reg, fmt.Sprintf("http://127.0.0.1:%d", puerto), ""
	f.mu.Unlock()
	f.app.apuntar(os.WriteFile(f.rutaPID(), []byte(fmt.Sprint(c.Process.Pid)), 0o600))

	limite := time.After(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			f.parar()
			return ctx.Err()
		case <-fin:
			return errors.New(reg.error())
		case <-limite:
			f.parar()
			return errors.New("tarda demasiado en arrancar")
		case <-time.After(200 * time.Millisecond):
			if res, err := clienteHTTP.Get(f.url + "/api/ping"); err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					return nil
				}
			}
		}
	}
}

func (f *FreeLLM) api(ctx context.Context, metodo, ruta, ficha string, cuerpo, dst any) (int, error) {
	ctx, c := context.WithTimeout(ctx, 20*time.Second)
	defer c()
	var r io.Reader
	if cuerpo != nil {
		b, _ := json.Marshal(cuerpo)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, metodo, f.url+"/api/"+ruta, r)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if ficha != "" {
		req.Header.Set("Authorization", "Bearer "+ficha)
	}
	res, err := clienteHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("FreeLLMAPI respondió %d", res.StatusCode)
	}
	return res.StatusCode, json.NewDecoder(res.Body).Decode(dst)
}

// Crea la cuenta la primera vez y entra en ella las demás.
func (f *FreeLLM) entrar(ctx context.Context) error {
	quien := map[string]string{"email": f.cuenta.Correo, "password": f.cuenta.Contrasena}
	var s struct{ Token string }
	e, err := f.api(ctx, "POST", "auth/setup", "", quien, &s)
	if e == 409 {
		_, err = f.api(ctx, "POST", "auth/login", "", quien, &s)
	}
	if err == nil {
		f.mu.Lock()
		f.ficha = s.Token
		f.mu.Unlock()
	}
	return err
}

// Se pide en cada turno: en el panel se puede cambiar.
func (f *FreeLLM) clave(ctx context.Context) error {
	var k struct{ APIKey string }
	_, err := f.api(ctx, "GET", "settings/api-key", f.ficha, nil, &k)
	if err != nil {
		if err = f.entrar(ctx); err == nil {
			_, err = f.api(ctx, "GET", "settings/api-key", f.ficha, nil, &k)
		}
	}
	if err != nil {
		if f.cuenta.Clave != "" { // se cambió la contraseña en el panel: vale la última clave conocida
			return nil
		}
		return err
	}
	if k.APIKey != f.cuenta.Clave {
		f.cuenta.Clave = k.APIKey
		f.app.apuntar(escribirJSON(f.rutaCuenta(), f.cuenta))
	}
	return nil
}

func (f *FreeLLM) asegurar(ctx context.Context) (Destino, error) {
	f.turno.Lock()
	defer f.turno.Unlock()
	var err error
	if !f.vivo() {
		err = f.arrancar(ctx)
		f.app.motor.acabar(nil)
	}
	if err == nil {
		err = f.clave(ctx)
	}
	if err != nil {
		if ctx.Err() != nil {
			return Destino{}, ctx.Err()
		}
		return Destino{}, &ErrLLM{Msg: "FreeLLMAPI no arranca: " + err.Error() + "."}
	}
	return Destino{Nombre: "FreeLLMAPI", URL: f.url + "/v1", Clave: f.cuenta.Clave, Caracteres: 24000}, nil
}

func (f *FreeLLM) parar() {
	f.mu.Lock()
	c, fin := f.cmd, f.fin
	f.cmd = nil
	f.mu.Unlock()
	if c == nil {
		return
	}
	if runtime.GOOS == "windows" || c.Process.Signal(syscall.SIGTERM) != nil { // guarda su base de datos y sale
		c.Process.Kill()
	}
	select {
	case <-fin:
	case <-time.After(6 * time.Second):
		c.Process.Kill()
		<-fin
	}
	os.Remove(f.rutaPID())
}

func (f *FreeLLM) reiniciar() {
	f.turno.Lock()
	defer f.turno.Unlock()
	f.parar()
}

// Los agentes recién instalados, o que nunca llegaron a configurarse, pasan a usar el que viene dentro.
func (a *App) adoptarIncluido() {
	c := a.alm.conexion("freellmapi")
	if a.freellm == nil || c == nil || c.Clave != "" || c.URL != "http://localhost:3001/v1" {
		return
	}
	for _, g := range a.alm.Agentes {
		if g.Conexion == "freellmapi" {
			g.Conexion = incluido
		}
	}
	a.alm.Conexiones = a.alm.sinConexion("freellmapi")
	if err := errors.Join(a.alm.guardarAgentes(), a.alm.guardarConexiones()); err != nil {
		log.Println("No se pudo guardar:", err)
	}
}
