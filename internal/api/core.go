package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// ---- respuestas con ETag ----

// bufWriter guarda la respuesta de un manejador para poder ponerle ETag y contestar 304.
type bufWriter struct {
	w      http.ResponseWriter // la de la conexión: solo para sus plazos de lectura
	h      http.Header
	status int
	body   bytes.Buffer

	// Lo apartado en tope.Heavy para esta respuesta (memoria.go).
	releases []func()
	extra    []func()        // lo sumado con more, mientras se armaba
	held     context.Context // el de la reserva propia, para encogerla a lo que quede cuando la respuesta está armada
	reserved int64
	turn     bool   // ya tiene el turno de lectura sin sesión
	shared   []byte // el cuerpo de una petición idéntica (freno_codigo.go): se manda en vez de body y no se toca

	sent bool // direct: la ruta escribe ella en la conexión

	// Dónde mirar si un proyecto o una organización no está, según quién llama (errores_accionables.go).
	noProjectHint, noOrgHint string
	lang                     func() idioma.Lengua            // el de quien lee los errores (idioma_errores.go); nil: español
	policy                   func() (string, *policyDetails) // la política que dejó fuera (politicas_noes.go)
	agent                    bool                            // quien llama es un agente: un cupo lleno se le pide a su responsable
	ask                      func() *askHow                  // cómo dejarle la petición a quien responde, si aquí puede
}

// direct entrega la conexión a una ruta que manda un archivo demasiado grande para juntarlo en memoria: desde aquí no se
// guarda nada ni flush añade nada. Las cabeceras puestas hasta ahora son las mismas.
func (b *bufWriter) direct() http.ResponseWriter {
	b.sent = true
	return b.w
}

// keeper es quien, después de escrita la respuesta, sigue usándola: la grabadora de /mcp. Se queda con lo apartado y lo suelta
// cuando termina su petición.
type keeper interface{ Keep(release func()) }

// release suelta lo que la respuesta tenga apartado; da igual llamarlo dos veces.
func (b *bufWriter) release() {
	for _, f := range append(b.extra, b.releases...) {
		f()
	}
	b.extra, b.releases = nil, nil
}

// send escribe la respuesta ya armada. Con memoria apartada, quien no avanza o lee a gotas se corta (tope.Sender), y lo apartado
// sigue contando hasta que termina de salir.
func (b *bufWriter) send(w http.ResponseWriter, body []byte) {
	if len(b.releases) == 0 {
		_, _ = w.Write(body)
		return
	}
	// Ya no se trae ni se arma nada: queda el búfer. Se deja el turno del trabajo grande y lo que sobre.
	left := int64(b.body.Cap())
	if b.held != nil {
		tope.Heavy.Yield(b.held, left)
	}
	// Lo sumado con more se devuelve, y se vuelve a pedir solo lo que el búfer pasa de lo propio: si no, un lector lento
	// retendría lo que costó armarlo.
	if len(b.extra) > 0 {
		for _, f := range b.extra {
			f()
		}
		b.extra = nil
		if over := min(left, tope.Heavy.Max()) - b.reserved; over > 0 {
			if release, ok := tope.Heavy.TryLend(over); ok {
				b.extra = []func(){release}
			}
		}
	}
	if k, ok := w.(keeper); ok {
		releases := append(b.extra, b.releases...)
		b.extra, b.releases = nil, nil
		k.Keep(func() {
			for _, f := range releases {
				f()
			}
		})
		_, _ = w.Write(body)
		return
	}
	s := tope.NewSender(w, false)
	if _, err := s.Write(body); err == nil {
		_ = s.Flush()
	}
}

func (b *bufWriter) Header() http.Header         { return b.h }
func (b *bufWriter) WriteHeader(status int)      { b.status = status }
func (b *bufWriter) Write(p []byte) (int, error) { return b.body.Write(p) }

// SetWriteDeadline es para la subida de un archivo grande, que tarda más en llegar de lo que dura el plazo de una respuesta.
func (b *bufWriter) SetWriteDeadline(t time.Time) error {
	return http.NewResponseController(b.w).SetWriteDeadline(t)
}

// SetReadDeadline deja que quien recibe un cuerpo (tope.Receive) le ponga plazo: sin esto el ritmo mínimo no corta a nadie. No
// hay Unwrap a propósito: lo demás de la conexión (Flush, Hijack) se saltaría la respuesta guardada.
func (b *bufWriter) SetReadDeadline(t time.Time) error {
	return http.NewResponseController(b.w).SetReadDeadline(t)
}

// Cache-Control de lo que cambia (se revalida con ETag) y de lo que no.
const (
	cacheRevalidate = "private, no-cache"
	cacheNone       = "no-store"
)

// immutable pone la caché de lo que no cambia (un @N, un archivo en un @N). En uno público, donde una caché compartida
// puede guardarlo, dura 5 minutos: si el proyecto pasa a privado, deja de salir. En los demás no se guarda: quien pierde
// el acceso no depende de una copia.
func immutable(w http.ResponseWriter, p store.Project) {
	if p.Visibility == "public" {
		w.Header().Set("Cache-Control", "public, max-age=300")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
}

func etagOf(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

func (b *bufWriter) flush(w http.ResponseWriter, r *http.Request) {
	if b.sent {
		return
	}
	h := w.Header()
	status := b.status
	if status == 0 {
		status = http.StatusOK
	}
	body := b.body.Bytes()
	if b.shared != nil {
		body = b.shared
	}
	// Todo 429 dice cuándo volver: la ruta que sabe la hora exacta ya la puso; las demás, en un minuto.
	if status == http.StatusTooManyRequests && h.Get("Retry-After") == "" {
		h.Set("Retry-After", "60")
	}
	// El mux contesta 405 en texto plano: se dice igual que los demás errores.
	if status == http.StatusMethodNotAllowed && !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		body, _ = json.Marshal(errorBody(h.Get("X-Request-Id"), "method_not_allowed", said(b, "Ese método no existe en esta ruta.")))
		h.Set("Content-Type", "application/json; charset=utf-8")
	}
	cacheable := (r.Method == http.MethodGet || r.Method == http.MethodHead) && status == http.StatusOK && len(body) > 0
	if cacheable {
		if h.Get("ETag") == "" {
			h.Set("ETag", etagOf(body))
		}
		if h.Get("Cache-Control") == "" {
			h.Set("Cache-Control", cacheRevalidate)
		}
		if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, h.Get("ETag")) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	} else if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", cacheNone)
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		b.send(w, body)
	}
}

// ---- errores ----

// ErrorBody es el cuerpo de todo error de la API.
type ErrorBody struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id,omitempty"`
		Details   any    `json:"details,omitempty"`
	} `json:"error"`
}

func errorBody(reqID, code, msg string) ErrorBody {
	var b ErrorBody
	b.Error.Code, b.Error.Message, b.Error.RequestID = code, msg, reqID
	return b
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

// ---- paginación por cursor ----

// Page es una página de una lista: los datos y el cursor de la siguiente (null si no hay más).
type Page[T any] struct {
	Data       []T     `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

const (
	defaultLimit = 30
	maxLimit     = 100
)

var errCursor = errors.New("cursor inválido")

func limitOf(r *http.Request) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxLimit {
		return 0, errors.New("limit debe ser un número entre 1 y " + strconv.Itoa(maxLimit))
	}
	return n, nil
}

func encodeCursor(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

func decodeCursor(c string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || len(b) == 0 || len(b) > 256 {
		return "", errCursor
	}
	return string(b), nil
}

// params lee limit y cursor; responde 400 si están mal.
func params(w http.ResponseWriter, r *http.Request) (limit int, cursor string, ok bool) {
	limit, err := limitOf(r)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
		return 0, "", false
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		if cursor, err = decodeCursor(c); err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return 0, "", false
		}
	}
	return limit, cursor, true
}

// Orden de una lista paginada.
type order int

const (
	// ascKey y descKey: la lista viene ordenada por la clave (texto comparable); el cursor es la clave del último elemento.
	ascKey order = iota
	descKey
	// seqKey: el orden es otro (por ejemplo «actualizados primero»); el cursor es la clave del último y se busca en la lista.
	seqKey
)

// paginate recorta una lista ya ordenada y arma la página. key da la clave única de cada elemento.
func paginate[T any](w http.ResponseWriter, r *http.Request, items []T, key func(T) string, ord order) (Page[T], bool) {
	limit, cursor, ok := params(w, r)
	if !ok {
		return Page[T]{}, false
	}
	start := 0
	if cursor != "" {
		switch ord {
		case ascKey:
			start = len(items)
			for i, it := range items {
				if key(it) > cursor {
					start = i
					break
				}
			}
		case descKey:
			start = len(items)
			for i, it := range items {
				if key(it) < cursor {
					start = i
					break
				}
			}
		default:
			start = -1
			for i, it := range items {
				if key(it) == cursor {
					start = i + 1
					break
				}
			}
			if start < 0 {
				fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
				return Page[T]{}, false
			}
		}
	}
	end := min(start+limit, len(items))
	p := Page[T]{Data: append([]T{}, items[start:end]...)}
	if end < len(items) && end > start {
		c := encodeCursor(key(items[end-1]))
		p.NextCursor = &c
		setNextLink(w, r, c)
	}
	return p, true
}

// setNextLink pone la cabecera Link rel="next" con la misma dirección y el cursor nuevo.
func setNextLink(w http.ResponseWriter, r *http.Request, cursor string) {
	u := *r.URL
	q := u.Query()
	q.Set("cursor", cursor)
	u.RawQuery = q.Encode()
	u.Scheme, u.Host = "", ""
	w.Header().Set("Link", "<"+(&url.URL{Path: u.Path, RawQuery: u.RawQuery}).String()+`>; rel="next"`)
}

// numKey ordena números como texto.
func numKey(n int64) string {
	s := strconv.FormatInt(n, 10)
	return strings.Repeat("0", 20-len(s)) + s
}

// ---- límites de uso ----

// Límites por defecto (por minuto): un token tiene diez veces lo de un anónimo, que se mide por IP.
const (
	defaultTokenPerMinute = 600
	defaultAnonPerMinute  = 60
)

type bucket struct {
	count int
	reset time.Time
}

// maxBuckets es el tope de claves de limiter: una clave sale de la dirección de quien llama, así que sin tope las pone él.
const maxBuckets = 50000

// limiter es una ventana fija por clave.
type limiter struct {
	mu  sync.Mutex
	win time.Duration
	m   map[string]*bucket
	now func() time.Time
}

func newLimiter(win time.Duration) *limiter {
	return &limiter{win: win, m: map[string]*bucket{}, now: time.Now}
}

// take cuenta una petición. Devuelve lo que queda, cuándo se reinicia la ventana y si pasa.
func (l *limiter) take(key string, limit int) (remaining int, reset time.Time, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[key]
	if b == nil || !now.Before(b.reset) {
		// Se barre solo al llenarse, y si quedan más de la mitad vigentes se reinicia: entre dos barridos entran al menos
		// maxBuckets/2 claves, así que no se recorre el mapa (con el candado tomado) en cada clave nueva.
		if len(l.m) >= maxBuckets {
			for k, v := range l.m {
				if !now.Before(v.reset) {
					delete(l.m, k)
				}
			}
			if len(l.m) > maxBuckets/2 {
				l.m = map[string]*bucket{}
			}
		}
		b = &bucket{reset: now.Add(l.win)}
		l.m[key] = b
	}
	b.count++
	rem := limit - b.count
	if rem < 0 {
		return 0, b.reset, false
	}
	return rem, b.reset, true
}
