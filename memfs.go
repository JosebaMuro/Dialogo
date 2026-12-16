package main

import (
	"bytes"
	"io"
	"io/fs"
	"path"
	"sort"
	"time"

	wsys "github.com/tetratelabs/wazero/experimental/sys"
	"github.com/tetratelabs/wazero/sys"
)

// Disco en memoria para los programas de Python. No abre nunca un archivo del equipo: lo que no está
// en este mapa no existe, así que no hay carpeta de la que salirse ni enlaces que seguir.

type nodo struct {
	ino    uint64
	dir    map[string]*nodo // nil si es un archivo
	datos  []byte
	vago   func() []byte // se carga al abrirlo
	tam    int64
	cuando int64
}

type memFS struct {
	wsys.UnimplementedFS
	raiz     *nodo
	ino      uint64
	usado    int64
	tope     int64
	nodos    int
	soloLeer bool
}

const maxNodos = 5000

func nuevaMemFS(tope int64) *memFS {
	m := &memFS{tope: tope}
	m.raiz = m.nuevo(true)
	return m
}

func (m *memFS) nuevo(dir bool) *nodo {
	m.ino++
	m.nodos++
	n := &nodo{ino: m.ino, cuando: time.Now().UnixNano()}
	if dir {
		n.dir = map[string]*nodo{}
	}
	return n
}

func partes(p string) []string {
	var out []string
	for p = rutaLimpia(p); p != ""; {
		i := 0
		for i < len(p) && p[i] != '/' {
			i++
		}
		out = append(out, p[:i])
		p = p[min(i+1, len(p)):]
	}
	return out
}

func (m *memFS) buscar(p string) (*nodo, wsys.Errno) {
	n := m.raiz
	for _, x := range partes(p) {
		if n.dir == nil {
			return nil, wsys.ENOTDIR
		}
		if n = n.dir[x]; n == nil {
			return nil, wsys.ENOENT
		}
	}
	return n, 0
}

// La carpeta que contiene p, y el nombre de p en ella.
func (m *memFS) padre(p string) (*nodo, string, wsys.Errno) {
	p = rutaLimpia(p)
	if p == "" {
		return nil, "", wsys.EPERM
	}
	if len(p) > 1000 {
		return nil, "", wsys.EINVAL
	}
	d, e := m.buscar(path.Dir(p))
	if e == 0 && d.dir == nil {
		e = wsys.ENOTDIR
	}
	return d, path.Base(p), e
}

func (m *memFS) colocar(p string, n *nodo) {
	d := m.raiz
	ps := partes(p)
	for _, x := range ps[:len(ps)-1] {
		if d.dir[x] == nil {
			d.dir[x] = m.nuevo(true)
		}
		d = d.dir[x]
	}
	d.dir[ps[len(ps)-1]] = n
}

func (m *memFS) poner(p string, b []byte) {
	n := m.nuevo(false)
	n.datos, n.tam = bytes.Clone(b), int64(len(b))
	m.usado += n.tam
	m.colocar(p, n)
}

func (m *memFS) ponerVago(p string, tam int64, f func() []byte) {
	n := m.nuevo(false)
	n.vago, n.tam = f, tam
	m.colocar(p, n)
}

// Lo que ha cambiado respecto a lo que había.
func (m *memFS) resultado(antes map[string][]byte) (escritos map[string][]byte, borrados []string) {
	escritos = map[string][]byte{}
	hay := map[string]bool{}
	var ver func(string, *nodo)
	ver = func(p string, n *nodo) {
		for x, h := range n.dir {
			q := path.Join(p, x)
			if h.dir != nil {
				ver(q, h)
				continue
			}
			hay[q] = true
			if b, ok := antes[q]; !ok || !bytes.Equal(b, h.datos) {
				escritos[q] = append([]byte{}, h.datos...)
			}
		}
	}
	ver("", m.raiz)
	for p := range antes {
		if !hay[p] {
			borrados = append(borrados, p)
		}
	}
	return
}

func (m *memFS) estado(n *nodo) sys.Stat_t {
	s := sys.Stat_t{Dev: 1, Ino: n.ino, Nlink: 1, Mode: 0o600, Size: n.tam, Atim: n.cuando, Mtim: n.cuando, Ctim: n.cuando}
	if n.dir != nil {
		s.Mode, s.Size = fs.ModeDir|0o700, 0
	}
	return s
}

func (m *memFS) Stat(p string) (sys.Stat_t, wsys.Errno) {
	n, e := m.buscar(p)
	if e != 0 {
		return sys.Stat_t{}, e
	}
	return m.estado(n), 0
}

func (m *memFS) Lstat(p string) (sys.Stat_t, wsys.Errno) { return m.Stat(p) }

func (m *memFS) OpenFile(p string, o wsys.Oflag, _ fs.FileMode) (wsys.File, wsys.Errno) {
	escribe := o&(wsys.O_RDWR|wsys.O_WRONLY) != 0
	if m.soloLeer && (escribe || o&(wsys.O_CREAT|wsys.O_TRUNC) != 0) {
		return nil, wsys.EROFS
	}
	n, e := m.buscar(p)
	switch {
	case e == wsys.ENOENT && o&wsys.O_CREAT != 0:
		d, x, e := m.padre(p)
		if e != 0 {
			return nil, e
		}
		if m.nodos >= maxNodos {
			return nil, wsys.EPERM
		}
		n = m.nuevo(false)
		d.dir[x] = n
	case e != 0:
		return nil, e
	case o&wsys.O_CREAT != 0 && o&wsys.O_EXCL != 0:
		return nil, wsys.EEXIST
	case n.dir == nil && o&wsys.O_DIRECTORY != 0:
		return nil, wsys.ENOTDIR
	case n.dir != nil && escribe:
		return nil, wsys.EISDIR
	}
	if n.vago != nil {
		n.datos, n.vago = n.vago(), nil
	}
	f := &memArchivo{m: m, n: n, lee: o&wsys.O_WRONLY == 0, escribe: escribe, añade: o&wsys.O_APPEND != 0}
	if o&wsys.O_TRUNC != 0 && n.dir == nil {
		m.medir(n, 0)
	}
	return f, 0
}

// Cambia el tamaño de un archivo sin pasarse del tope del disco.
func (m *memFS) medir(n *nodo, tam int64) wsys.Errno {
	if tam < 0 {
		return wsys.EINVAL
	}
	if tam > m.tope || m.usado+tam-n.tam > m.tope {
		return wsys.EIO
	}
	if tam > int64(len(n.datos)) {
		n.datos = append(n.datos, make([]byte, tam-int64(len(n.datos)))...)
	} else {
		n.datos = n.datos[:tam]
	}
	m.usado += tam - n.tam
	n.tam, n.cuando = tam, time.Now().UnixNano()
	return 0
}

func (m *memFS) Mkdir(p string, _ fs.FileMode) wsys.Errno {
	if m.soloLeer {
		return wsys.EROFS
	}
	if _, e := m.buscar(p); e == 0 {
		return wsys.EEXIST
	}
	d, x, e := m.padre(p)
	if e != 0 {
		return e
	}
	if m.nodos >= maxNodos {
		return wsys.EPERM
	}
	d.dir[x] = m.nuevo(true)
	return 0
}

func (m *memFS) quitar(p string, carpeta bool) wsys.Errno {
	if m.soloLeer {
		return wsys.EROFS
	}
	d, x, e := m.padre(p)
	if e != 0 {
		return e
	}
	n := d.dir[x]
	switch {
	case n == nil:
		return wsys.ENOENT
	case carpeta && n.dir == nil:
		return wsys.ENOTDIR
	case !carpeta && n.dir != nil:
		return wsys.EISDIR
	case len(n.dir) > 0:
		return wsys.ENOTEMPTY
	}
	delete(d.dir, x)
	m.usado -= n.tam
	n.tam = 0 // si sigue abierto, ya no cuenta
	n.datos = nil
	m.nodos--
	return 0
}

func (m *memFS) Unlink(p string) wsys.Errno { return m.quitar(p, false) }
func (m *memFS) Rmdir(p string) wsys.Errno  { return m.quitar(p, true) }

func (m *memFS) Rename(de, a string) wsys.Errno {
	if m.soloLeer {
		return wsys.EROFS
	}
	d1, x1, e := m.padre(de)
	if e != 0 {
		return e
	}
	n := d1.dir[x1]
	if n == nil {
		return wsys.ENOENT
	}
	d2, x2, e := m.padre(a)
	if e != 0 {
		return e
	}
	if n.dir != nil && contiene(n, d2) {
		return wsys.EINVAL
	}
	if y := d2.dir[x2]; y == n {
		return 0
	} else if y != nil {
		if n.dir != nil && y.dir == nil {
			return wsys.ENOTDIR
		}
		if e := m.quitar(a, n.dir != nil); e != 0 {
			return e
		}
	}
	delete(d1.dir, x1)
	d2.dir[x2] = n
	return 0
}

func contiene(n, x *nodo) bool {
	if n == x {
		return true
	}
	for _, h := range n.dir {
		if h.dir != nil && contiene(h, x) {
			return true
		}
	}
	return false
}

func (m *memFS) Chmod(p string, _ fs.FileMode) wsys.Errno {
	_, e := m.buscar(p)
	return e
}

func (m *memFS) Utimens(p string, _, mtim int64) wsys.Errno {
	n, e := m.buscar(p)
	if e == 0 {
		n.cuando = mtim
	}
	return e
}

type memArchivo struct {
	wsys.UnimplementedFile
	m                   *memFS
	n                   *nodo
	pos                 int64
	lee, escribe, añade bool
	lista               []wsys.Dirent
	cerrado             bool
}

func (f *memArchivo) Dev() (uint64, wsys.Errno)      { return 1, 0 }
func (f *memArchivo) Ino() (sys.Inode, wsys.Errno)   { return f.n.ino, 0 }
func (f *memArchivo) IsDir() (bool, wsys.Errno)      { return f.n.dir != nil, 0 }
func (f *memArchivo) IsAppend() bool                 { return f.añade }
func (f *memArchivo) SetAppend(x bool) wsys.Errno    { f.añade = x; return 0 }
func (f *memArchivo) Stat() (sys.Stat_t, wsys.Errno) { return f.m.estado(f.n), 0 }
func (f *memArchivo) Sync() wsys.Errno               { return 0 }
func (f *memArchivo) Datasync() wsys.Errno           { return 0 }
func (f *memArchivo) Close() wsys.Errno              { f.cerrado = true; return 0 }

func (f *memArchivo) Utimens(_, mtim int64) wsys.Errno {
	f.n.cuando = mtim
	return 0
}

func (f *memArchivo) Read(b []byte) (int, wsys.Errno) {
	n, e := f.Pread(b, f.pos)
	f.pos += int64(n)
	return n, e
}

func (f *memArchivo) Pread(b []byte, pos int64) (int, wsys.Errno) {
	switch {
	case f.cerrado || !f.lee:
		return 0, wsys.EBADF
	case f.n.dir != nil:
		return 0, wsys.EISDIR
	case pos < 0:
		return 0, wsys.EINVAL
	case pos >= int64(len(f.n.datos)):
		return 0, 0
	}
	return copy(b, f.n.datos[pos:]), 0
}

func (f *memArchivo) Write(b []byte) (int, wsys.Errno) {
	if f.añade {
		f.pos = int64(len(f.n.datos))
	}
	n, e := f.Pwrite(b, f.pos)
	f.pos += int64(n)
	return n, e
}

func (f *memArchivo) Pwrite(b []byte, pos int64) (int, wsys.Errno) {
	if f.cerrado || !f.escribe {
		return 0, wsys.EBADF
	}
	if pos < 0 || pos > f.m.tope {
		return 0, wsys.EINVAL
	}
	if fin := pos + int64(len(b)); fin > int64(len(f.n.datos)) {
		if e := f.m.medir(f.n, fin); e != 0 {
			return 0, e
		}
	}
	f.n.cuando = time.Now().UnixNano()
	return copy(f.n.datos[pos:], b), 0
}

func (f *memArchivo) Truncate(tam int64) wsys.Errno {
	if f.cerrado || !f.escribe {
		return wsys.EBADF
	}
	return f.m.medir(f.n, tam)
}

func (f *memArchivo) Seek(d int64, desde int) (int64, wsys.Errno) {
	if f.n.dir != nil {
		if d != 0 || desde != io.SeekStart {
			return 0, wsys.EINVAL
		}
		f.pos, f.lista = 0, nil
		return 0, 0
	}
	switch desde {
	case io.SeekStart:
	case io.SeekCurrent:
		d += f.pos
	case io.SeekEnd:
		d += int64(len(f.n.datos))
	default:
		return 0, wsys.EINVAL
	}
	if d < 0 {
		return 0, wsys.EINVAL
	}
	f.pos = d
	return d, 0
}

func (f *memArchivo) Readdir(cuantos int) ([]wsys.Dirent, wsys.Errno) {
	if f.n.dir == nil {
		return nil, wsys.ENOTDIR
	}
	if f.lista == nil && f.pos == 0 {
		for x, h := range f.n.dir {
			d := wsys.Dirent{Name: x, Ino: h.ino}
			if h.dir != nil {
				d.Type = fs.ModeDir
			}
			f.lista = append(f.lista, d)
		}
		sort.Slice(f.lista, func(i, j int) bool { return f.lista[i].Name < f.lista[j].Name })
		f.pos = 1
	}
	k := len(f.lista)
	if cuantos > 0 {
		k = min(k, cuantos)
	}
	out := f.lista[:k]
	f.lista = f.lista[k:]
	return out, 0
}
