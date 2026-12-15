package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Descarga con reanudación y comprobación SHA-256. avance recibe bytes hechos y totales.
func descargar(ctx context.Context, url, destino, suma string, avance func(a, b int64)) error {
	parcial := destino + ".parcial"
	var err error
	for i := 0; i < 5; i++ {
		if i > 0 {
			if e := dormir(ctx, time.Duration(i)*2*time.Second); e != nil {
				return e
			}
		}
		var definitivo bool
		if definitivo, err = bajarTrozo(ctx, url, parcial, avance); err == nil || definitivo || ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if suma != "" {
		f, err := os.Open(parcial)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != suma {
			os.Remove(parcial)
			return fmt.Errorf("%s ha llegado dañado y se ha descartado. Vuelve a intentarlo", filepath.Base(destino))
		}
	}
	return os.Rename(parcial, destino)
}

func bajarTrozo(ctx context.Context, url, parcial string, avance func(a, b int64)) (definitivo bool, err error) {
	ctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	guardia := time.AfterFunc(time.Minute, cancelar) // sin datos durante un minuto: se corta y se reintenta
	defer guardia.Stop()
	f, err := os.OpenFile(parcial, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true, err
	}
	defer f.Close()
	hecho, _ := f.Seek(0, io.SeekEnd)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return true, err
	}
	if hecho > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", hecho))
	}
	res, err := clienteHTTP.Do(req)
	if err != nil {
		return false, errors.New("no se puede descargar: comprueba la conexión a internet")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == 416 && hecho > 0: // ya estaba entero
		return false, nil
	case res.StatusCode == 206:
	case res.StatusCode == 200:
		hecho = 0
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			err = f.Truncate(0)
		}
		if err != nil {
			return true, err
		}
	default:
		return res.StatusCode < 500, fmt.Errorf("la descarga respondió %d", res.StatusCode)
	}
	total := hecho + res.ContentLength
	b := make([]byte, 256<<10)
	ultimo := time.Time{}
	for {
		n, e := res.Body.Read(b)
		guardia.Reset(time.Minute)
		if n > 0 {
			if _, err := f.Write(b[:n]); err != nil {
				return true, fmt.Errorf("no se puede guardar la descarga: %w", err)
			}
			hecho += int64(n)
			if time.Since(ultimo) > 300*time.Millisecond {
				ultimo = time.Now()
				avance(hecho, total)
			}
		}
		if e == io.EOF {
			if res.ContentLength > 0 && hecho < total {
				return false, errors.New("la descarga se cortó")
			}
			avance(hecho, total)
			return false, nil
		}
		if e != nil {
			return false, errors.New("la descarga se cortó")
		}
	}
}

// Extrae .zip o .tar.gz sin dejar que nada escape de la carpeta.
func extraer(archivo, dir string) error {
	dentro := func(n string) (string, error) {
		n = filepath.FromSlash(n)
		if !filepath.IsLocal(n) {
			return "", fmt.Errorf("ruta no permitida en %s", filepath.Base(archivo))
		}
		return filepath.Join(dir, n), nil
	}
	escribir := func(ruta string, r io.Reader, modo os.FileMode) error {
		if err := os.MkdirAll(filepath.Dir(ruta), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(ruta, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, modo)
		if err != nil {
			return err
		}
		if _, err = io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	if strings.HasSuffix(archivo, ".zip") {
		z, err := zip.OpenReader(archivo)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, e := range z.File {
			if e.FileInfo().IsDir() {
				continue
			}
			ruta, err := dentro(e.Name)
			if err != nil {
				return err
			}
			r, err := e.Open()
			if err != nil {
				return err
			}
			err = escribir(ruta, r, 0o700)
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(archivo)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	t := tar.NewReader(g)
	for {
		e, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		ruta, err := dentro(e.Name)
		if err != nil {
			return err
		}
		switch e.Typeflag {
		case tar.TypeReg:
			err = escribir(ruta, t, 0o700)
		case tar.TypeSymlink:
			// Solo enlaces a un fichero de la misma carpeta, como libllama.so -> libllama.so.1
			if filepath.Base(e.Linkname) != e.Linkname {
				return fmt.Errorf("enlace no permitido en %s", filepath.Base(archivo))
			}
			if err = os.MkdirAll(filepath.Dir(ruta), 0o700); err == nil {
				os.Remove(ruta)
				err = os.Symlink(e.Linkname, ruta)
			}
		}
		if err != nil {
			return err
		}
	}
}
