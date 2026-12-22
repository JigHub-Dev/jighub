package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"jighub/internal/issues"
	"jighub/internal/tope"
)

// session son las herramientas de una petición MCP: quién llama y cómo hablar con la API en su nombre.
type session struct {
	d Deps
	c caller
	// req es el contexto de la petición HTTP: ahí está la memoria apartada para ella (tope.Carry).
	req context.Context
}

type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Message }

type recorder struct {
	h      http.Header
	status int
	body   bytes.Buffer
	kept   *kept
	// max, si no es 0, es cuánto se guarda de una respuesta buena; size cuenta lo que escribió la API.
	max, size int
}

// Keep recibe lo que la API apartó en memoria para esta respuesta: lo que se decodifica de ella sigue vivo al volver de la
// llamada, así que se suelta cuando acaba la petición MCP.
func (r *recorder) Keep(release func()) { r.kept.add(release) }

type keptKey struct{}

// kept son las reservas de una petición MCP, hasta que su respuesta está escrita.
type kept struct {
	mu       sync.Mutex
	done     bool
	releases []func()
}

// add guarda una reserva; sin petición que la guarde, o ya contestada, la suelta.
func (k *kept) add(release func()) {
	if k != nil {
		k.mu.Lock()
		defer k.mu.Unlock()
		if !k.done {
			k.releases = append(k.releases, release)
			return
		}
	}
	release()
}

func (k *kept) release() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.done = true
	for _, f := range k.releases {
		f()
	}
	k.releases = nil
}

// drop suelta lo apartado hasta ahora: para una herramienta que ya pasó a texto lo que leyó y va a pedir otra cosa grande, que si
// no podría quedarse esperando el sitio que ella misma ocupa.
func (s *session) drop() {
	if s.req == nil {
		return
	}
	if k, ok := s.req.Value(keptKey{}).(*kept); ok && k != nil {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, f := range k.releases {
			f()
		}
		k.releases = nil
	}
}

func (r *recorder) Header() http.Header { return r.h }
func (r *recorder) WriteHeader(s int)   { r.status = s }
func (r *recorder) Write(p []byte) (int, error) {
	r.size += len(p)
	if r.max > 0 && r.status < 300 && r.size > r.max {
		return len(p), nil
	}
	return r.body.Write(p)
}

// call hace una petición a la API. path empieza por /api/v1. out puede ser nil.
func (s *session) call(ctx context.Context, method, path string, in, out any) error {
	rec, err := s.send(ctx, method, path, in, 0)
	if err != nil || out == nil || rec.body.Len() == 0 {
		return err
	}
	return json.Unmarshal(rec.body.Bytes(), out)
}

// download pide a la API un archivo y devuelve su tipo y su tamaño. Si pasa de max no se guarda: data no sirve y size dice
// cuánto pesa.
func (s *session) download(ctx context.Context, path string, max int) (data []byte, mime string, size int, err error) {
	rec, err := s.send(ctx, http.MethodGet, path, nil, max)
	if err != nil {
		return nil, "", 0, err
	}
	return rec.body.Bytes(), rec.h.Get("Content-Type"), rec.size, nil
}

// send hace la petición; un estado de error sale como apiError.
func (s *session) send(ctx context.Context, method, path string, in any, max int) (*recorder, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(s.d.Internal(s.held(ctx), s.c.pr, s.c.ip), method, path, body)
	if err != nil {
		return nil, err
	}
	// JoinHostPort: una IPv6 va entre corchetes, o la API no sabría separar la dirección del puerto.
	req.RemoteAddr = net.JoinHostPort(s.c.ip, "0")
	if raw := s.c.raw.reveal(); raw != "" { // quién llama lo decide Internal; la cabecera es para volver a ver que el token sigue valiendo
		req.Header.Set("Authorization", "Bearer "+raw)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &recorder{h: http.Header{}, status: http.StatusOK, max: max}
	if s.req != nil {
		rec.kept, _ = s.req.Value(keptKey{}).(*kept)
	}
	s.d.API.ServeHTTP(rec, req)
	if rec.status >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(rec.body.Bytes(), &e) != nil || e.Error.Message == "" {
			e.Error.Code, e.Error.Message = "error", "jighub contestó "+http.StatusText(rec.status)+"."
		}
		// Un error puede citar una ruta o un nombre que puso otra persona: en una línea y sin lo que no se ve.
		msg, _ := issues.VisibleLine(e.Error.Message)
		return nil, &apiError{Status: rec.status, Code: e.Error.Code, Message: msg}
	}
	return rec, nil
}

func (s *session) held(ctx context.Context) context.Context {
	if s.req == nil {
		return ctx
	}
	return tope.Carry(s.req, ctx)
}

func (s *session) get(ctx context.Context, path string, out any) error {
	return s.call(ctx, http.MethodGet, path, nil, out)
}

func (s *session) post(ctx context.Context, path string, in, out any) error {
	return s.call(ctx, http.MethodPost, path, in, out)
}

// projectPath convierte «organización/proyecto» en su ruta de la API.
func projectPath(project string) (string, error) {
	org, name, found := strings.Cut(strings.Trim(strings.TrimSpace(project), "/"), "/")
	bad := func(s string) bool { return s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/?#%") }
	if !found || bad(org) || bad(name) {
		return "", errors.New("«project» es organización/proyecto, por ejemplo acme/tienda")
	}
	return "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(name), nil
}
