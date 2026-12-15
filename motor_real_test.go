package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Prueba con los motores oficiales de verdad. Descarga mucho, así que solo corre si se pide:
// DIALOGO_PRUEBA_MODELO=/ruta/modelo.gguf DIALOGO_PRUEBA_GPU=amd,intel go test -run MotorReal -v -timeout 60m
func TestMotorReal(t *testing.T) {
	ruta := os.Getenv("DIALOGO_PRUEBA_MODELO")
	if ruta == "" {
		t.Skip("falta DIALOGO_PRUEBA_MODELO")
	}
	dir := os.Getenv("DIALOGO_PRUEBA_DATOS")
	if dir == "" {
		dir = t.TempDir()
	}
	ctx, c := context.WithCancel(context.Background())
	defer c()
	a, err := nuevaApp(ctx, dir, "español")
	if err != nil {
		t.Fatal(err)
	}
	m := a.motor
	<-m.listo
	if g := os.Getenv("DIALOGO_PRUEBA_GPU"); g != "" {
		m.equipo.GPUs = nil
		for _, f := range strings.Split(g, ",") {
			m.equipo.GPUs = append(m.equipo.GPUs, GPU{Nombre: f, Fabricante: f})
		}
		m.equipo.CUDA, m.equipo.Compute, m.equipo.ROCm, m.equipo.OneAPI, m.equipo.NPU = 13.5, 8.6, "-", "-", os.Getenv("DIALOGO_PRUEBA_NPU")
	}
	m.datos.Rutas = []string{ruta}
	ini := time.Now()
	d, err := m.asegurar(ctx, filepath.Base(ruta))
	defer m.pararTodo()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range m.datos.Mediciones[filepath.Base(ruta)].Orden {
		t.Logf("%-24s lee %.0f, escribe %.0f, turno %.2f s, error: %s", x.Nombre, x.Lee, x.Escribe, x.Turno, x.Error)
	}
	t.Logf("elegido %s en %s", d.Nombre, time.Since(ini).Round(time.Second))
	if _, _, err := chat(ctx, d, Peticion{Mensajes: []Rol{{"user", "hola"}}, MaxTokens: 400, Esquema: esquemaRepaso}, nil); err != nil {
		t.Fatal(err)
	}
}
