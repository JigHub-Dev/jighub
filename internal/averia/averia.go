// Package averia completa lo que se contesta cuando algo falla por nuestra parte (5xx) en la API y en /mcp: el identificador
// con que el fallo sale en el registro (`error.request_id`, el mismo de X-Request-Id), si la operación pudo quedar aplicada
// (`error.applied`) y si es seguro repetirla, cuándo y con qué Idempotency-Key (`error.retry`). Está aquí una sola vez: Wrap
// va por fuera de la web y de las llamadas internas de /mcp, así que cubre también los frenos y los pánicos, que no son de la
// API. Lo que no salga como el JSON de la API (una página, texto suelto) no se reenvía tal cual.
package averia

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/obs"
)

// Los valores de `error.applied`.
const (
	No    = "no"      // no se hizo nada
	Quiza = "unknown" // pudo quedar hecho
)

// Retry es `error.retry`.
type Retry struct {
	Safe           bool   `json:"safe"`
	AfterSeconds   int    `json:"after_seconds,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// Nota dice lo mismo en una frase, para quien lee texto (MCP y `jh`); «» si la respuesta no lo traía.
func Nota(applied string, r *Retry) string {
	if applied == "" || r == nil {
		return ""
	}
	s := "Puede que sí se haya aplicado." // idioma: no
	if applied == No {
		s = "No se aplicó nada." // idioma: no
	}
	if !r.Safe {
		return s + " Antes de repetirlo, comprueba si se hizo: a ciegas puede quedar dos veces." // idioma: no
	}
	s += " Es seguro repetirlo" // idioma: no
	if r.IdempotencyKey != "" {
		s += " con la misma clave de idempotencia (" + r.IdempotencyKey + ")" // idioma: no
	}
	if r.AfterSeconds > 0 {
		s += " pasados " + strconv.Itoa(r.AfterSeconds) + " s"
	}
	return s + "."
}

// keyHeader es la marca de KeyProtects; Wrap la quita antes de contestar.
const keyHeader = "X-Jighub-Clave-Protege"

// KeyProtects la llama la ruta que entrega su Idempotency-Key a jig: repetir con la misma, aun tras un 5xx, no duplica. En las
// demás la clave solo recuerda lo que salió bien.
func KeyProtects(w http.ResponseWriter) { w.Header().Set(keyHeader, "1") }

// nothingDone son los `error.code` con los que consta que no se hizo nada.
var nothingDone = map[string]bool{"server_busy": true, "busy": true, "disk_full": true, "installation_full": true, "maintenance": true}

// NothingDone dice si consta que una escritura que falló por nuestra parte no aplicó nada: por su `error.code` o porque a jigd
// no le llegó nada de la petición. Con lo mismo se contesta `error.applied` y se decide si se suelta una Idempotency-Key.
func NothingDone(ctx context.Context, code string) bool {
	return nothingDone[code] || jigd.NothingSent(ctx)
}

// noTime son los que no se arreglan solos esperando unos segundos.
var noTime = map[string]bool{"disk_full": true, "installation_full": true}

const generic = "Es un fallo de jighub, no tuyo. Si vuelve a pasar, avisa a quien administra esta instalación y dale el identificador de la petición." // idioma: no

// maxHeld es lo más que se guarda de una respuesta de fallo.
const maxHeld = 1 << 20

// keeper es la grabadora de /mcp (internal/api, bufWriter.send): hay que seguir enseñándola por fuera del envoltorio.
type keeper interface{ Keep(release func()) }

type writer struct {
	http.ResponseWriter
	r           *http.Request
	status      int
	held        bool
	keyProtects bool
	body        bytes.Buffer
}

type keeperWriter struct {
	*writer
	keeper
}

func (w *writer) mark(code int) {
	w.status = code
	h := w.ResponseWriter.Header()
	w.keyProtects = h.Get(keyHeader) != ""
	h.Del(keyHeader)
}

func (w *writer) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	if code < http.StatusOK {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.mark(code)
	if code >= http.StatusInternalServerError {
		w.held = true
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writer) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.mark(http.StatusOK)
	}
	if !w.held {
		return w.ResponseWriter.Write(p)
	}
	if w.body.Len()+len(p) <= maxHeld {
		w.body.Write(p)
	}
	return len(p), nil
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *writer) Flush() {
	if w.held {
		return
	}
	if w.status == 0 {
		w.mark(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Wrap completa los 5xx de /api/v1/ y de /mcp. Lo demás pasa sin tocar.
func Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" && !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		aw := &writer{ResponseWriter: w, r: r}
		var out http.ResponseWriter = aw
		if k, ok := w.(keeper); ok {
			out = keeperWriter{aw, k}
		}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler || aw.status != 0 {
					panic(v)
				}
				slog.ErrorContext(r.Context(), "pánico en una ruta", "ruta", r.URL.Path, "error", v, "pila", string(debug.Stack()))
				aw.WriteHeader(http.StatusInternalServerError)
			}
			aw.finish()
		}()
		next.ServeHTTP(out, r)
	})
}

func (w *writer) finish() {
	h := w.ResponseWriter.Header()
	if w.status == 0 {
		h.Del(keyHeader)
	}
	if !w.held {
		return
	}
	id := obs.RequestID(w.r.Context())
	if id == "" {
		id = h.Get(obs.RequestIDHeader)
	}
	if id == "" {
		id = obs.NewRequestID()
	}
	h.Set(obs.RequestIDHeader, id)
	body, code, applied, ok := w.complete(id)
	if ok {
		h.Set("Content-Type", "application/json; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Del("Content-Length")
		h.Del("ETag")
	}
	// En el registro, con el mismo identificador: las llamadas internas de /mcp no salen en la línea «http».
	level := slog.LevelError
	if w.status == http.StatusServiceUnavailable {
		level = slog.LevelWarn
	}
	slog.Log(w.r.Context(), level, "respuesta de fallo nuestro", "método", obs.Method(w.r.Method), "ruta", w.r.URL.Path,
		"código", w.status, "error_code", code, "aplicado", applied) // idioma: no
	w.ResponseWriter.WriteHeader(w.status)
	if w.r.Method != http.MethodHead {
		_, _ = w.ResponseWriter.Write(body)
	}
}

// complete arma el cuerpo. ok falso: es un JSON que no es un error de la API y sale como venía.
func (w *writer) complete(id string) (body []byte, code, applied string, ok bool) {
	body = w.body.Bytes()
	h := w.ResponseWriter.Header()
	var env map[string]any
	if json.Unmarshal(body, &env) != nil {
		code, msg := "server_error", generic
		if w.status == http.StatusServiceUnavailable {
			code = "unavailable"
			// El texto de un freno (mantenimiento, acceso sin comprobar) está escrito para quien pide.
			if t := strings.TrimSpace(string(body)); strings.HasPrefix(h.Get("Content-Type"), "text/plain") && t != "" && len(t) <= 500 {
				msg = t
			}
		}
		env = map[string]any{"error": map[string]any{"code": code, "message": msg}}
	}
	e, isError := env["error"].(map[string]any)
	if !isError {
		return body, "", "", false
	}
	code, _ = e["code"].(string)
	// Se quedó sin jigd a medias: no es un fallo sin explicación, y quien pide tiene que saber si pudo quedar hecho.
	if lost := jigd.Unanswered(w.r.Context()); lost != nil && code == "server_error" {
		w.status, code = http.StatusServiceUnavailable, "unavailable"
		if jigd.MaybeDone(lost) {
			w.status, code = http.StatusBadGateway, "unknown_outcome"
		}
		e["code"], e["message"] = code, jigd.Plain(lost)
	}
	m := w.r.Method
	reads := m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
	applied = Quiza
	// En /mcp un 5xx sale antes de llegar a ninguna herramienta.
	if reads || w.r.URL.Path == "/mcp" || NothingDone(w.r.Context(), code) {
		applied = No
	}
	key := w.r.Header.Get("Idempotency-Key")
	retry := Retry{Safe: applied == No || m == http.MethodPut || m == http.MethodDelete || (w.keyProtects && key != "")}
	if retry.Safe && !noTime[code] {
		retry.AfterSeconds, _ = strconv.Atoi(h.Get("Retry-After"))
		if retry.AfterSeconds <= 0 {
			retry.AfterSeconds = 30
			if w.status != http.StatusInternalServerError {
				retry.AfterSeconds = 5
			}
			if w.status == http.StatusServiceUnavailable {
				h.Set("Retry-After", strconv.Itoa(retry.AfterSeconds))
			}
		}
	}
	if retry.Safe && applied != No && w.keyProtects {
		retry.IdempotencyKey = key
	}
	e["request_id"], e["applied"], e["retry"] = id, applied, retry
	out, err := json.Marshal(env)
	if err != nil {
		return body, code, applied, false
	}
	return append(out, '\n'), code, applied, true
}
