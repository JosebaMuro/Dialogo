package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Cliente de cualquier API compatible con OpenAI: FreeLLMAPI, Ollama, LM Studio, el motor propio…

type Destino struct {
	Nombre, URL, Clave, Modelo string
	Local                      bool // motor propio: admite formato obligatorio y hueco fijo por agente
	Caracteres                 int  // cuánta conversación cabe, aproximadamente
}

type Rol struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Peticion struct {
	Mensajes    []Rol
	Temperatura float64
	MaxTokens   int
	Sesion      string
	Hueco       int
	Esquema     string
}

// ¿Cuántas veces merece la pena volver a intentarlo más tarde?
func (e *ErrLLM) intentos() int {
	switch e.Estado {
	case 401, 403, 424:
		return 0
	case 400, 404, 413, 422: // FreeLLMAPI puede mandar el siguiente intento a otro modelo
		return 3
	}
	return 20
}

type ErrLLM struct {
	Msg     string
	Estado  int
	Esperar int
}

func (e *ErrLLM) Error() string { return e.Msg }

var (
	rePensar      = regexp.MustCompile(`(?is)<think(?:ing)?>.*?(?:</think(?:ing)?>|$)`)
	errTardanza   = errors.New("tardanza")
	esperaBase    = 1500 * time.Millisecond
	clienteHTTP   = &http.Client{}
	esperaPrimera = 5 * time.Minute
	esperaEntre   = 2 * time.Minute
)

// Algunos modelos mezclan su razonamiento en la respuesta: no forma parte de lo que dicen.
func sinPensar(s string) string { return strings.TrimLeft(rePensar.ReplaceAllString(s, ""), " \r\n\t") }

func dormir(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func pedir(ctx context.Context, d Destino, metodo, ruta string, cuerpo any, sesion string) (*http.Response, error) {
	var r io.Reader
	if cuerpo != nil {
		b, err := json.Marshal(cuerpo)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, metodo, strings.TrimRight(d.URL, "/")+ruta, r)
	if err != nil {
		return nil, &ErrLLM{Msg: fmt.Sprintf("La dirección de %s no es válida.", d.Nombre), Estado: 424}
	}
	req.Header.Set("Content-Type", "application/json")
	if d.Clave != "" {
		req.Header.Set("Authorization", "Bearer "+d.Clave)
	}
	if sesion != "" {
		req.Header.Set("X-Session-Id", sesion)
	}
	res, err := clienteHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ErrLLM{Msg: fmt.Sprintf("No hay conexión con %s en %s. Comprueba que está en marcha.", d.Nombre, d.URL)}
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	e := &ErrLLM{Estado: res.StatusCode}
	e.Esperar, _ = strconv.Atoi(res.Header.Get("Retry-After"))
	detalle := mensajeError(b)
	if strings.Contains(detalle, "usable provider key") { // reintentar no lo arregla
		return nil, &ErrLLM{Msg: d.Nombre + " aún no tiene claves de proveedores: añádelas en su panel.", Estado: 424}
	}
	switch res.StatusCode {
	case 401, 403:
		e.Msg = fmt.Sprintf("%s rechaza la clave. Revísala en Conexiones.", d.Nombre)
	default:
		e.Msg = fmt.Sprintf("%s respondió %d", d.Nombre, res.StatusCode)
		if detalle != "" {
			e.Msg += ": " + detalle
		}
	}
	return nil, e
}

func mensajeError(b []byte) string {
	var x struct{ Error json.RawMessage }
	if json.Unmarshal(b, &x) != nil || len(x.Error) == 0 {
		return ""
	}
	var o struct{ Message string }
	if json.Unmarshal(x.Error, &o) == nil && o.Message != "" {
		return limpio(o.Message, 300)
	}
	var s string
	json.Unmarshal(x.Error, &s)
	return limpio(s, 300)
}

func chatUna(ctx context.Context, d Destino, p Peticion, alTexto func(string)) (texto, via string, err error) {
	ctx, cancelar := context.WithCancelCause(ctx)
	defer cancelar(nil)
	guardia := time.AfterFunc(esperaPrimera, func() { cancelar(errTardanza) })
	defer guardia.Stop()
	defer func() {
		if err != nil && context.Cause(ctx) == errTardanza {
			err = &ErrLLM{Msg: fmt.Sprintf("%s tardó demasiado en responder.", d.Nombre), Estado: 504}
		}
	}()

	cuerpo := map[string]any{"model": d.Modelo, "messages": p.Mensajes, "temperature": p.Temperatura, "max_tokens": p.MaxTokens, "stream": true}
	if d.Local {
		cuerpo["id_slot"] = p.Hueco
		cuerpo["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
		if p.Esquema != "" {
			cuerpo["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "repaso", "schema": json.RawMessage(p.Esquema)}}
		}
	}
	var res *http.Response
	for i := 0; ; i++ {
		res, err = pedir(ctx, d, "POST", "/chat/completions", cuerpo, p.Sesion)
		var e *ErrLLM
		if i < 2 && errors.As(err, &e) && e.Estado == 400 {
			// Los modelos más nuevos de OpenAI no aceptan estos dos parámetros clásicos.
			if _, hay := cuerpo["max_tokens"]; hay && strings.Contains(e.Msg, "max_completion_tokens") {
				delete(cuerpo, "max_tokens")
				cuerpo["max_completion_tokens"] = p.MaxTokens * 2
				continue
			}
			if _, hay := cuerpo["temperature"]; hay && strings.Contains(e.Msg, "temperature") {
				delete(cuerpo, "temperature")
				continue
			}
		}
		break
	}
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	if via = res.Header.Get("X-Routed-Via"); via == "" {
		via = d.Nombre + "/" + d.Modelo
	}
	var crudo strings.Builder
	type trozo struct {
		Choices []struct {
			Delta, Message struct{ Content string }
		}
		Error json.RawMessage
	}
	if strings.Contains(res.Header.Get("Content-Type"), "application/json") {
		var t trozo
		if e := json.NewDecoder(res.Body).Decode(&t); e == nil && len(t.Choices) > 0 {
			crudo.WriteString(t.Choices[0].Message.Content)
		}
	} else {
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			guardia.Reset(esperaEntre)
			dato, ok := strings.CutPrefix(sc.Text(), "data:")
			dato = strings.TrimSpace(dato)
			if !ok || dato == "" || dato == "[DONE]" {
				continue
			}
			var t trozo
			if e := json.Unmarshal([]byte(dato), &t); e != nil {
				return "", "", &ErrLLM{Msg: d.Nombre + " envió una respuesta que no se entiende.", Estado: 502}
			}
			if len(t.Error) > 0 && string(t.Error) != "null" {
				return "", "", &ErrLLM{Msg: d.Nombre + ": " + mensajeError([]byte(dato)), Estado: 502}
			}
			if len(t.Choices) > 0 && t.Choices[0].Delta.Content != "" {
				crudo.WriteString(t.Choices[0].Delta.Content)
				if alTexto != nil {
					alTexto(sinPensar(crudo.String()))
				}
			}
		}
		if e := sc.Err(); e != nil {
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			return "", "", &ErrLLM{Msg: "Se cortó la respuesta de " + d.Nombre + ".", Estado: 502}
		}
	}
	texto = strings.TrimSpace(sinPensar(crudo.String()))
	if texto == "" {
		return "", "", &ErrLLM{Msg: "El modelo devolvió una respuesta vacía.", Estado: 502}
	}
	return texto, via, nil
}

// FreeLLMAPI ya cambia de proveedor por su cuenta; aquí solo se reintenta si se agota toda la cadena.
func chat(ctx context.Context, d Destino, p Peticion, alTexto func(string)) (string, string, error) {
	for i := 0; ; i++ {
		texto, via, err := chatUna(ctx, d, p, alTexto)
		var e *ErrLLM
		if err == nil || ctx.Err() != nil || !errors.As(err, &e) || e.Estado != 429 && e.Estado < 500 || i == 2 || e.Esperar > 60 {
			return texto, via, err
		}
		if alTexto != nil {
			alTexto("")
		}
		if err := dormir(ctx, max(time.Duration(e.Esperar)*time.Second, esperaBase<<i)); err != nil {
			return "", "", err
		}
	}
}

func listarModelos(ctx context.Context, d Destino) ([]string, error) {
	ctx, c := context.WithTimeout(ctx, 15*time.Second)
	defer c()
	res, err := pedir(ctx, d, "GET", "/models", nil, "")
	if err != nil {
		if ctx.Err() != nil {
			return nil, &ErrLLM{Msg: d.Nombre + " no responde."}
		}
		return nil, err
	}
	defer res.Body.Close()
	var x struct{ Data []struct{ ID string } }
	if json.NewDecoder(res.Body).Decode(&x) != nil {
		return nil, &ErrLLM{Msg: d.Nombre + " no devolvió una lista de modelos. ¿Termina la dirección en /v1?"}
	}
	out := []string{}
	for _, m := range x.Data {
		out = append(out, m.ID)
	}
	return out, nil
}
