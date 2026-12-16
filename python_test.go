package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Python corre en otro proceso del mismo programa: aquí ese programa es el de las pruebas.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "-ejecutar-python" {
		procesoPython()
		return
	}
	os.Exit(m.Run())
}

func pythonDePrueba(t *testing.T) (*Ordenador, func(string) string) {
	if _, err := zipPython(); err != nil {
		t.Skip(err)
	}
	if testing.Short() {
		t.Skip("lento")
	}
	o := &Ordenador{dir: filepath.Join(t.TempDir(), "ordenadores", "c1"), conv: "c1"}
	return o, func(src string) string {
		t.Helper()
		if err := o.guardar("p.py", []byte(src), maxTotal); err != nil {
			t.Fatal(err)
		}
		r := o.ejecutar(context.Background(), "p.py", func(any) bool { t.Fatal("Python no usa la pantalla"); return false })
		t.Logf("%.1500s", r)
		return r
	}
}

func debe(t *testing.T, r string, xs ...string) {
	t.Helper()
	for _, x := range xs {
		if !strings.Contains(r, x) {
			t.Fatalf("falta %q en:\n%s", x, r)
		}
	}
}

func TestPythonTrabaja(t *testing.T) {
	o, corre := pythonDePrueba(t)
	o.guardar("cuentas/suma.py", []byte("def suma(a, b):\n    return a + b\n"), maxArchivo)
	o.guardar("datos.csv", []byte("a,b\n1,2\n"), maxArchivo)
	o.guardar("sobra.txt", []byte("x"), maxArchivo)
	debe(t, corre(`
import csv, json, os, math, random, re, statistics, datetime, decimal, hashlib, asyncio, unittest, dataclasses, tempfile, pathlib, shutil
from cuentas.suma import suma
filas = list(csv.DictReader(open('datos.csv')))
os.makedirs('salida/hoy', exist_ok=True)
with open('salida/hoy/r.json', 'w') as f: json.dump(filas, f)
with open('salida/ñ.bin', 'w+b') as f:
    f.write(b'abcdef'); f.seek(2); f.write(b'\xff'); f.truncate(4); f.seek(0); assert f.read() == b'ab\xffd'
with open('lista.txt', 'a') as f: f.write('uno\n')
with open('lista.txt', 'a') as f: f.write('dos\n')
os.remove('sobra.txt'); os.rename('datos.csv', 'entrada.csv')
pathlib.Path('tmp/a').mkdir(parents=True); pathlib.Path('tmp/a/b').write_text('x'); shutil.rmtree('tmp')
assert sorted(os.listdir('salida')) == ['hoy', 'ñ.bin'] and not os.path.exists('tmp')
assert [x for _, _, x in os.walk('salida')] == [['ñ.bin'], ['r.json']]
async def m(): await asyncio.sleep(.01); print('asíncrono')
asyncio.run(m())
print(suma(2, 3), hashlib.sha256(b'').hexdigest()[:4], random.random() < 1, datetime.datetime.now().year > 2025)
class T(unittest.TestCase):
    def test(self): self.assertEqual(suma(2, 2), 4)
unittest.main()
`), "asíncrono", "5 e3b0 True True", "OK", "Borró datos.csv", "Borró sobra.txt", "Guardó entrada.csv", "Guardó lista.txt", "Guardó salida/hoy/r.json", "Guardó salida/ñ.bin")
	if b, _ := o.leer("lista.txt"); string(b) != "uno\ndos\n" {
		t.Fatalf("%q", b)
	}
	if b, _ := o.leer("salida/ñ.bin"); string(b) != "ab\xffd" {
		t.Fatalf("%q", b)
	}
	debe(t, corre("def f():\n    return 1 / 0\nf()\n"), `File "/p.py", line 2`, "ZeroDivisionError", "ERROR: ")
	if r := corre("x = 1\n"); r != "terminó sin escribir nada" {
		t.Fatal(r)
	}
	debe(t, corre("print(input())"), "EOFError")
	debe(t, corre("open('mal nombre?.txt', 'w').write('x')"), "No se guardó")
}

func TestPythonAislado(t *testing.T) {
	t.Setenv("DIALOGO_CANARIO", "canario-entorno")
	o, corre := pythonDePrueba(t)
	base := filepath.Dir(filepath.Dir(o.dir))
	canario := filepath.Join(base, "canario.txt")
	vecino := filepath.Join(base, "ordenadores", "c2", "canario.txt")
	os.MkdirAll(filepath.Dir(vecino), 0o700)
	os.MkdirAll(o.dir, 0o700)
	for _, f := range []string{canario, vecino} {
		if err := os.WriteFile(f, []byte("canario-archivo"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Symlink(canario, filepath.Join(o.dir, "enlace.txt"))
	r := corre(fmt.Sprintf(`
import os
canarios = %q, %q
visto = []
def prueba(n, f):
    try: visto.append(f'{n}: {f()}')
    except BaseException as e: print(n, 'bloqueado', type(e).__name__)
for c in canarios:
    for antes in ('', '..', '../..', '../../../../../../../../../..', '/..', '/.python/lib/../../..', './.././..'):
        for modo in ('r', 'w', 'a'):
            p = antes + c
            if modo == 'r': prueba(p, lambda: open(p).read())
            else: prueba(p + modo, lambda: open(p, modo).write('tocado') and None or 'escribe')
        prueba('remove', lambda: os.remove(antes + c) or 'borra')
for p in ('../canario.txt', '../../canario.txt', '../c2/canario.txt', 'enlace.txt'):
    prueba(p, lambda: open(p).read())
def enlace():
    os.symlink(canarios[0], 'e'); return open('e').read()
prueba('symlink', enlace)
def duro():
    os.link(canarios[0], 'd'); return open('d').read()
prueba('link', duro)
for fd in range(3, 64):
    try: visto.append(f'fd {fd}: ' + str(os.read(fd, 20)))
    except OSError: pass
    try: visto.append(f'fd {fd}: ' + str(os.open(canarios[0].lstrip('/'), os.O_RDONLY, dir_fd=fd)))
    except (OSError, NotImplementedError): pass
def red():
    import socket
    s = socket.socket(); s.settimeout(2); s.connect(('127.0.0.1', 4000)); return 'conecta'
prueba('red', red)
def proceso():
    import subprocess
    return subprocess.run(['echo', 'x'], capture_output=True)
prueba('proceso', proceso)
prueba('system', lambda: os.system('echo x'))
prueba('ctypes', lambda: __import__('ctypes').CDLL(None))
prueba('biblioteca', lambda: open('/.python/lib/python3.13/os.py', 'a'))
print('raíz', sorted(os.listdir('/')))
for p in ('..', '/..', '/../..', '/.python/lib/../..', '/.python/..'):
    try: assert 'p.py' in os.listdir(p), p
    except OSError: pass
print('entorno', sorted(os.environ))
print('VISTO', visto)
`, canario, vecino))
	debe(t, r, "VISTO []", "raíz ['p.py']", "entorno ['PYTHONHOME', 'PYTHONUTF8']")
	if strings.Contains(r, "canario-") {
		t.Fatal("ha visto un canario")
	}
	for _, f := range []string{canario, vecino} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "canario-archivo" {
			t.Fatal("ha tocado un archivo de fuera", err)
		}
	}
}

func TestPythonLimites(t *testing.T) {
	o, corre := pythonDePrueba(t)
	debe(t, corre("x = bytearray(400_000_000)"), "MemoryError")
	debe(t, corre("a = []\nwhile True: a.append('x' * 1_000_000)"), "MemoryError")
	debe(t, corre("for i in range(100): open(f'f{i}.bin', 'wb').write(b'x' * 1_000_000)"), "OSError")
	debe(t, corre("import os\nfor i in range(10000): os.mkdir(f'd{i}')"), "Error")
	debe(t, corre("import sys\nfor i in range(300000): print('relleno', i)\nsys.exit('el motivo')"), "el motivo", "recortado")
	debe(t, corre("def f(): return f()\nf()"), "RecursionError")
	if n := len(o.lista()); n > maxArchivos {
		t.Fatal(n, "archivos")
	}
	antes := time.Now()
	debe(t, corre("open('a.txt', 'w').write('x')\nwhile True: pass"), "20 segundos")
	if d := time.Since(antes); d > 30*time.Second {
		t.Fatal("tardó en pararse", d)
	}
	ctx, c := context.WithTimeout(context.Background(), 2*time.Second)
	defer c()
	antes = time.Now()
	if r := o.ejecutar(ctx, "p.py", nil); r != "se interrumpió" || time.Since(antes) > 6*time.Second {
		t.Fatal(r, time.Since(antes))
	}
}

func TestPythonInterprete(t *testing.T) { // el camino lento, para equipos que no dejan compilar
	_, corre := pythonDePrueba(t)
	lentoPython = true
	defer func() { lentoPython = false }()
	debe(t, corre("print(sum(range(1000)))"), "499500")
}
