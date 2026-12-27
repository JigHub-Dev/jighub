package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"jighub/internal/averia"
	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/obs"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// session son las herramientas de una petición MCP: quién llama y cómo hablar con la API en su nombre.
type session struct {
	d Deps
	c caller
	// req es el contexto de la petición HTTP: ahí está la memoria apartada para ella (tope.Carry).
	req context.Context
	// agent es el nombre con que trabaja quien llama, si lo dice; errandsDue, que la API avisó de recados, y errands, los ya
	// traídos para este resultado (recados.go).
	agent      string
	readOnly   bool // la conexión solo lleva herramientas de lectura (conjuntos.go)
	errandsDue bool
	errands    []errandOut
	// orgOnce marca las llamadas internas de este mensaje para el cupo de organización (Deps.OncePerOrg).
	orgOnce func(context.Context) context.Context
	// accept es el Accept-Language de la petición; language, el idioma en que se le escriben los errores (idioma.go).
	accept   string
	langOnce sync.Once
	language idioma.Lengua
}

type apiError struct {
	Status  int
	Code    string
	Message string
	// Details es `error.details` tal como lo mandó la API; lleva texto sin limpiar.
	Details json.RawMessage
	// RetryAfter son los segundos de la cabecera Retry-After; 0 si no vino.
	RetryAfter int
	// fault es, en un 5xx, si pudo quedar aplicado, si se puede repetir y con qué identificador buscarlo (internal/averia).
	fault string
}

func (e *apiError) Error() string { return e.Message + e.fault }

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

// cuttableFile es download para un CSV que la API puede mandar cortado: cuando la respuesta lo avisa (X-Truncated o
// X-Jighub-Truncado), la última línea dice que hay más. what nombra el archivo y hint es cómo pedir menos cada vez.
func (s *session) cuttableFile(ctx context.Context, path string, max int, what, hint string) (string, error) {
	out, notice, err := s.cutFile(ctx, path, max, what, hint)
	if err != nil || notice == "" {
		return out, err
	}
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out + notice, nil
}

// cutFile es cuttableFile con el aviso de que viene cortado aparte del archivo; vacío si viene entero.
func (s *session) cutFile(ctx context.Context, path string, max int, what, hint string) (file, notice string, err error) {
	rec, err := s.send(ctx, http.MethodGet, path, nil, max)
	if err != nil {
		return "", "", err
	}
	if rec.size > max {
		return "", "", errTooLong(what, max, hint)
	}
	if rec.h.Get("X-Truncated") == "true" || rec.h.Get("X-Jighub-Truncado") == "true" {
		notice = "Hay más: el archivo está cortado; " + hint + "."
	}
	return rec.body.String(), notice, nil
}

// rawBody es un cuerpo que va tal cual, sin pasar a JSON.
type rawBody struct {
	kind string // su Content-Type
	data []byte
}

// send hace la petición; un estado de error sale como apiError.
func (s *session) send(ctx context.Context, method, path string, in any, max int) (*recorder, error) {
	var body io.Reader
	ctype := "application/json"
	if z, raw := in.(zipBody); raw {
		body, ctype = bytes.NewReader(z), "application/zip"
	} else if v, raw := in.(rawBody); raw {
		body, ctype = bytes.NewReader(v.data), v.kind
	} else if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	held := s.held(ctx)
	if s.req != nil && obs.RequestID(s.req) != "" { // la llamada de dentro sale en el registro con el id de la de /mcp
		held = obs.WithRequestID(held, obs.RequestID(s.req))
	}
	inside := s.d.Internal(held, s.c.pr, s.c.ip)
	if s.orgOnce != nil {
		inside = s.orgOnce(inside)
	}
	req, err := http.NewRequestWithContext(inside, method, path, body)
	if err != nil {
		return nil, err
	}
	if req.Body == nil { // como en un servidor de verdad: quien atiende puede leerlo siempre
		req.Body = http.NoBody
	}
	// JoinHostPort: una IPv6 va entre corchetes, o la API no sabría separar la dirección del puerto.
	req.RemoteAddr = net.JoinHostPort(s.c.ip, "0")
	if raw := s.c.raw.reveal(); raw != "" { // quién llama lo decide Internal; la cabecera es para volver a ver que el token sigue valiendo
		req.Header.Set("Authorization", "Bearer "+raw)
	}
	if in != nil {
		req.Header.Set("Content-Type", ctype)
	}
	if s.accept != "" { // los errores de dentro salen en el mismo idioma que los de fuera
		req.Header.Set("Accept-Language", s.accept)
	}
	if s.agent != "" {
		req.Header.Set(agentHeader, s.agent)
	}
	call, _ := ctx.Value(idemCtxKey{}).(*idemCall) // reintentos.go
	if call != nil && method == http.MethodPost {
		req.Header.Set("Idempotency-Key", call.key)
	}
	if v, _ := ctx.Value(ifMatchKey{}).(string); v != "" && method != http.MethodGet && method != http.MethodPost { // sin_pisar.go
		req.Header.Set("If-Match", v)
	}
	rec := &recorder{h: http.Header{}, status: http.StatusOK, max: max}
	if s.req != nil {
		rec.kept, _ = s.req.Value(keptKey{}).(*kept)
	}
	s.d.API.ServeHTTP(rec, req)
	if rec.h.Get(errandsHeader) != "" {
		s.errandsDue = true
	}
	if call != nil && rec.h.Get("Idempotency-Replayed") == "true" {
		call.replayed = true
	}
	if rec.status >= 300 {
		var e struct {
			Error struct {
				Code, Message string
				Details       json.RawMessage
				RequestID     string `json:"request_id"`
				Applied       string
				Retry         *averia.Retry
			} `json:"error"`
		}
		if json.Unmarshal(rec.body.Bytes(), &e) != nil || e.Error.Message == "" {
			e.Error.Code, e.Error.Message = "error", fmt.Sprintf(textos.MCPContesto.En(s.lang()), http.StatusText(rec.status))
		}
		// Un error puede citar una ruta o un nombre que puso otra persona: en una línea y sin lo que no se ve.
		msg, _ := issues.VisibleLine(e.Error.Message)
		retry, _ := strconv.Atoi(rec.h.Get("Retry-After"))
		if hint := setHint(e.Error.Details); hint != "" { // confirmar.go
			msg += " " + textos.ErrorDeMCP(s.lang(), strings.TrimPrefix(hint, " "))
		}
		// Un 429 a mitad de una herramienta dice siempre cuándo volver, también si el mensaje de la ruta no lo traía.
		if low := strings.ToLower(msg); rec.status == http.StatusTooManyRequests && retry > 0 && !strings.Contains(low, "espera") && !strings.Contains(low, "wait") {
			msg += " " + fmt.Sprintf(textos.MCPEspera.En(s.lang()), retry)
		}
		if nota := campoerr.Nota(msg, e.Error.Details); nota != "" {
			if !strings.HasSuffix(msg, ".") {
				msg += "."
			}
			msg += " " + textos.ErrorDeMCP(s.lang(), nota)
		}
		fault := ""
		if rec.status >= http.StatusInternalServerError {
			if n := averia.Nota(e.Error.Applied, e.Error.Retry); n != "" {
				n, _ = issues.VisibleLine(textos.ErrorDeMCP(s.lang(), n))
				fault = " " + n
			}
			if id, _ := issues.VisibleLine(e.Error.RequestID); id != "" {
				fault += " " + fmt.Sprintf(textos.MCPPeticion.En(s.lang()), id)
			}
		}
		return nil, &apiError{Status: rec.status, Code: e.Error.Code, Message: msg, Details: e.Error.Details, RetryAfter: retry, fault: fault}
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

// pending son las organizaciones propias que faltan en una lista (cabeceras de la API).
type pending struct{ sso, strong []string }

// getMine es get para las listas que pueden venir sin alguna organización propia: devuelve además cuáles y por qué.
func (s *session) getMine(ctx context.Context, path string, out any) (p pending, err error) {
	rec, err := s.send(ctx, http.MethodGet, path, nil, 0)
	if err != nil {
		return p, err
	}
	if h := rec.h.Get("X-Jighub-SSO-Pendiente"); h != "" {
		p.sso = strings.Split(h, ",")
	}
	if h := rec.h.Get("X-Jighub-Dos-Pasos-Pendiente"); h != "" {
		p.strong = strings.Split(h, ",")
	}
	if rec.body.Len() == 0 {
		return p, nil
	}
	return p, json.Unmarshal(rec.body.Bytes(), out)
}

// pending dice qué falta para ver esas organizaciones.
func (t *text) pending(p pending) {
	for _, org := range p.sso {
		o := t.inline(org, 80)
		t.line("Falta lo privado de %s: exige inicio de sesión único (SSO) y este token no está autorizado. Se autoriza en la web, en /orgs/%s/autorizaciones (el de un agente, quien responde por él: díselo).", o, o)
	}
	for _, org := range p.strong {
		t.line("Falta lo de %s: exige verificación en dos pasos o una passkey y la cuenta no tiene ninguna. Se activa en la web, en /ajustes/seguridad (la de quien responde por ti, si eres un agente: díselo).", t.inline(org, 80))
	}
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
