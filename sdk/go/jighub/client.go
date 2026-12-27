package jighub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Version es la versión del SDK; va en el User-Agent.
const Version = "0.1.0"

const (
	defaultMaxRetries = 3
	defaultMaxWait    = 60 * time.Second
	maxResponseBytes  = 64 << 20
	maxCacheEntries   = 256
)

// Client habla con una instalación de jighub. Es seguro usarlo desde varias goroutines. Los servicios (c.Changes, c.Issues…)
// salen de la especificación y están en services_gen.go.
type Client struct {
	apiServices

	base       string
	token      string
	hc         *http.Client
	userAgent  string
	maxRetries int
	maxWait    time.Duration
	cache      *etagCache
	sleep      func(ctx context.Context, d time.Duration) error // sustituible en las pruebas
}

// Option ajusta el cliente al crearlo.
type Option func(*Client)

// WithToken manda `Authorization: Bearer <token>` (`jh_pat_…` de una persona o `jh_agt_…` de un agente). Sin token el cliente es
// anónimo y solo lee proyectos públicos.
func WithToken(token string) Option { return func(c *Client) { c.token = strings.TrimSpace(token) } }

// WithHTTPClient usa otro *http.Client (tiempos, proxy, transporte propio). Por defecto, uno con 30 s de tiempo máximo.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.hc = hc } }

// WithUserAgent añade un nombre a tu aplicación al User-Agent.
func WithUserAgent(ua string) Option {
	return func(c *Client) { c.userAgent = strings.TrimSpace(ua) + " " + c.userAgent }
}

// WithMaxRetries fija cuántas veces se reintenta una petición que recibió 429 (3 por defecto; 0 no reintenta nunca). Las
// creaciones se repiten además ante un 409 `request_in_progress`. Con la instalación reiniciándose (502, 503 o conexión
// cortada) se repite hasta 30 s en total: las lecturas, las creaciones con su Idempotency-Key y, de lo demás que escribe, solo
// lo que consta que no llegó o no se hizo.
func WithMaxRetries(n int) Option { return func(c *Client) { c.maxRetries = max(n, 0) } }

// WithMaxRetryWait fija lo más que el cliente espera en un reintento (60 s por defecto). Si Retry-After pide más, no espera y
// devuelve el error como *Error, con RetryAfter.
func WithMaxRetryWait(d time.Duration) Option { return func(c *Client) { c.maxWait = d } }

// WithETagCache hace que el cliente guarde en memoria las lecturas con su ETag y las revalide con If-None-Match: un 304 se
// contesta con lo guardado. Es opcional; para controlarlo a mano usa WithIfNoneMatch en cada llamada.
func WithETagCache() Option { return func(c *Client) { c.cache = &etagCache{m: map[string]cached{}} } }

// New crea un cliente de la instalación en `baseURL` (por ejemplo `https://hub.example.com`).
func New(baseURL string, opts ...Option) *Client {
	c := &Client{
		base:       strings.TrimRight(baseURL, "/"),
		hc:         &http.Client{Timeout: 30 * time.Second},
		userAgent:  "jighub-go/" + Version,
		maxRetries: defaultMaxRetries,
		maxWait:    defaultMaxWait,
		sleep:      sleepCtx,
	}
	for _, o := range opts {
		o(c)
	}
	c.apiServices = newServices(c)
	return c
}

// RequestOption ajusta una sola llamada.
type RequestOption func(*requestConfig)

type requestConfig struct {
	ifNoneMatch string
	resp        *Response
	header      http.Header
}

// WithIfNoneMatch manda If-None-Match con un ETag que ya tienes. Si el contenido no cambió, la llamada devuelve ErrNotModified.
func WithIfNoneMatch(etag string) RequestOption {
	return func(r *requestConfig) { r.ifNoneMatch = etag }
}

// WithResponse deja en `into` los datos de la respuesta (estado, ETag, límites de uso) además del resultado.
func WithResponse(into *Response) RequestOption { return func(r *requestConfig) { r.resp = into } }

// WithHeader añade una cabecera a esta llamada.
func WithHeader(key, value string) RequestOption {
	return func(r *requestConfig) {
		if r.header == nil {
			r.header = http.Header{}
		}
		r.header.Add(key, value)
	}
}

// Response son los datos de la respuesta HTTP que no están en el resultado tipado.
type Response struct {
	StatusCode int
	Header     http.Header
	ETag       string // para volver a pedir con WithIfNoneMatch
	RequestID  string
	Attempts   int // peticiones hechas (más de una si hubo reintentos)
}

// RateLimit lee X-RateLimit-*: el tope por minuto, lo que queda y cuándo se renueva. ok es false si la respuesta no los trae.
func (r *Response) RateLimit() (limit, remaining int, reset time.Time, ok bool) {
	l, err1 := strconv.Atoi(r.Header.Get("X-RateLimit-Limit"))
	rem, err2 := strconv.Atoi(r.Header.Get("X-RateLimit-Remaining"))
	rs, err3 := strconv.ParseInt(r.Header.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, time.Time{}, false
	}
	return l, rem, time.Unix(rs, 0), true
}

// expandPath rellena `{nombre}` de una ruta con los valores dados (pares nombre, valor), escapados.
func expandPath(tmpl string, kv ...string) (string, error) {
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			return "", fmt.Errorf("jighub: falta el parámetro de ruta %q", kv[i])
		}
		tmpl = strings.Replace(tmpl, "{"+kv[i]+"}", url.PathEscape(kv[i+1]), 1)
	}
	return tmpl, nil
}

// do hace una petición, la reintenta si toca y decodifica la respuesta en `out` (si no es nil). Las creaciones llevan una
// Idempotency-Key nueva por llamada, salvo que quien llama ponga la suya con WithHeader.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any, ros []RequestOption) error {
	var rc requestConfig
	for _, o := range ros {
		o(&rc)
	}
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("jighub: no se pudo codificar el cuerpo: %w", err)
		}
		body = b
	}
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	useCache := c.cache != nil && method == http.MethodGet && rc.ifNoneMatch == ""
	var hit cached
	if useCache {
		hit = c.cache.get(u)
		rc.ifNoneMatch = hit.etag
	}
	creation := isCreation(method, path)
	var key string
	if creation && rc.header.Get(idempotencyHeader) == "" {
		k, err := newIdempotencyKey()
		if err != nil {
			return err
		}
		key = k
	}

	at := &attempts{read: method == http.MethodGet || method == http.MethodHead, keyed: creation, start: time.Now()}
	throttled := 0 // 429 y 409 `request_in_progress`, que van por WithMaxRetries
	for attempt := 1; ; attempt++ {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return fmt.Errorf("jighub: petición inválida: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if rc.ifNoneMatch != "" {
			req.Header.Set("If-None-Match", rc.ifNoneMatch)
		}
		for k, vs := range rc.header {
			for _, v := range vs {
				req.Header.Add(k, v)
			}
		}
		if key != "" {
			req.Header.Set(idempotencyHeader, key)
		}
		res, data, err := c.send(req)
		if err != nil {
			if c.maxRetries == 0 || ctx.Err() != nil || isCertificate(err) {
				return at.doubted(0, err)
			}
			sent, repeatable := !notSent(err), at.read || at.keyed
			if sent && !at.read {
				err = explain(unknownText, err)
				if at.doubt == nil {
					at.doubt = err
				}
			}
			if sent && !repeatable {
				return err
			}
			if !likeRestart(err) {
				if !repeatable || at.odd > 0 {
					return at.doubted(0, err)
				}
				at.odd++
			}
			wait, ok := at.wait(0, c.maxWait)
			if !ok {
				if !sent {
					err = explain(downText, err)
				}
				return at.doubted(0, err)
			}
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}
		if rc.resp != nil {
			*rc.resp = Response{StatusCode: res.StatusCode, Header: res.Header, ETag: res.Header.Get("ETag"), RequestID: res.Header.Get("X-Request-Id"), Attempts: attempt}
		}

		switch {
		case res.StatusCode == http.StatusTooManyRequests,
			creation && res.StatusCode == http.StatusConflict && parseError(res, data).Code == "request_in_progress":
			wait, ok := retryAfter(res.Header, throttled+1)
			if throttled < c.maxRetries && ok && wait <= c.maxWait {
				throttled++
				if err := c.sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
			e := parseError(res, data)
			e.RetryAfter = wait
			status := res.StatusCode
			if status == http.StatusConflict { // sigue en curso: tampoco aclara nada
				status = 0
			}
			return at.doubted(status, e)
		case res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusServiceUnavailable:
			applied, stop := outage(data)
			e := parseError(res, data)
			e.RetryAfter = asked(res.Header)
			notDone := applied == "no"
			said := explain(downText, e)
			if !at.read && !notDone {
				said = explain(unknownText, e)
				if at.doubt == nil {
					at.doubt = said
				}
			}
			if stop {
				return at.doubted(res.StatusCode, e)
			}
			if c.maxRetries == 0 || (!at.read && !at.keyed && !notDone) {
				return at.doubted(res.StatusCode, said)
			}
			wait, ok := at.wait(e.RetryAfter, c.maxWait)
			if !ok {
				return at.doubted(res.StatusCode, said)
			}
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
			continue
		case res.StatusCode == http.StatusNotModified:
			if useCache && hit.etag != "" {
				return decode(hit.body, out)
			}
			return ErrNotModified
		case res.StatusCode < 200 || res.StatusCode > 299:
			return at.doubted(res.StatusCode, parseError(res, data))
		}
		if useCache && res.Header.Get("ETag") != "" {
			c.cache.put(u, cached{etag: res.Header.Get("ETag"), body: data})
		}
		return decode(data, out)
	}
}

// send es un solo envío, con la respuesta leída entera.
func (c *Client) send(req *http.Request) (*http.Response, []byte, error) {
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("jighub: no se pudo leer la respuesta: %w", err)
	}
	return res, data, nil
}

func decode(data []byte, out any) error {
	if raw, ok := out.(*[]byte); ok { // respuestas que no son JSON (Code.FileRaw)
		*raw = data
		return nil
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("jighub: respuesta que no se entiende: %w", err)
	}
	return nil
}

func parseError(res *http.Response, data []byte) *Error {
	e := &Error{Status: res.StatusCode, RequestID: res.Header.Get("X-Request-Id")}
	var env struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
			Details   any    `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &env) == nil && (env.Error.Code != "" || env.Error.Message != "") {
		e.Code, e.Message, e.Details = env.Error.Code, env.Error.Message, env.Error.Details
		if env.Error.RequestID != "" {
			e.RequestID = env.Error.RequestID
		}
	} else {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		e.Message = msg
		if msg == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
	}
	return e
}

// retryAfter lee Retry-After (segundos o fecha). Sin la cabecera espera 1 s, 2 s, 4 s… ok es false si el valor no se entiende.
func retryAfter(h http.Header, attempt int) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return time.Second << min(attempt-1, 6), true
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0), true
	}
	return 0, false
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type cached struct {
	etag string
	body []byte
}

type etagCache struct {
	mu sync.Mutex
	m  map[string]cached
}

func (e *etagCache) get(key string) cached {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.m[key]
}

func (e *etagCache) put(key string, v cached) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.m[key]; !ok && len(e.m) >= maxCacheEntries {
		for k := range e.m { // se saca una cualquiera: es una caché de apoyo, no un almacén
			delete(e.m, k)
			break
		}
	}
	e.m[key] = v
}
