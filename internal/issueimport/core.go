// Package issueimport importa issues desde GitHub o GitLab a un proyecto de jighub con sus API REST públicas.
//
// El motor (paginación, límites, idempotencia, progreso, autoría «sistema» y neutralización de `#N` y `@usuario`) es
// común; cada origen es un Provider (github.go, gitlab.go) que lee su API y entrega issues y comentarios en un modelo
// neutro (model.go).
//
// Sin token usa el límite anónimo del origen. Con token (modo prueba) sube el límite: el token vive solo en memoria, en el
// cliente de una importación; no se guarda en la base, no va en la URL y no se escribe en registros ni en mensajes de error.
package issueimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/netguard"
	"jighub/internal/textos"
)

// UserAgent no lleva datos de nadie.
const UserAgent = "jighub-import"

// Familias de error que la web distingue con errors.Is. Cada origen les pone su propio texto (originErr).
var (
	ErrRepoName = errors.New("nombre de repositorio no válido")
	ErrServer   = errors.New("servidor no válido")
	ErrOrigin   = errors.New("origen no válido")
	ErrNotFound = errors.New("no encontrado")
	ErrAuth     = errors.New("token rechazado")
)

// originErr es un error con el texto de un origen que cuenta como una de las familias de arriba.
type originErr struct {
	kind error
	msg  string
}

func (e *originErr) Error() string { return e.msg }
func (e *originErr) Unwrap() error { return e.kind }

func newErr(kind error, say Frase) error {
	return &bilingual{say, &originErr{kind: kind, msg: say.es()}}
}

// RateLimitError es el límite de peticiones agotado: Reset es cuándo se libera.
type RateLimitError struct {
	Origin        string // GitHub, GitLab
	Anonymous     string // cómo se describe el límite sin token
	Reset         time.Time
	Authenticated bool
	now           time.Time
	anon          idioma.Texto // Anonymous en los dos idiomas
}

func (e *RateLimitError) Error() string { return Frase(e.Mensaje).es() }

// Mensaje es el aviso en la lengua de quien mira.
func (e *RateLimitError) Mensaje(ctx context.Context) string {
	limite := e.Anonymous
	if e.anon != (idioma.Texto{}) {
		limite = e.anon.T(ctx)
	}
	if e.Authenticated {
		limite = textos.IssuesIImpLimiteToken.T(ctx)
	}
	used := textos.IssuesIImpAgoto.T(ctx, e.Origin, limite)
	if e.Reset.IsZero() {
		return used + textos.IssuesIImpEspera.T(ctx)
	}
	return used + textos.IssuesIImpSeLibera.T(ctx, e.Reset.UTC().Format("15:04"), humanWait(ctx, e.Reset.Sub(e.now)))
}

func humanWait(ctx context.Context, d time.Duration) string {
	switch {
	case d <= 0:
		return textos.IssuesIImpYa.T(ctx)
	case d < 90*time.Second:
		return textos.IssuesIImpMenosDeUnMinuto.T(ctx)
	case d < 90*time.Minute:
		return textos.IssuesIImpEnMin.T(ctx, int(d.Round(time.Minute)/time.Minute))
	}
	return textos.IssuesIImpEnHoras.T(ctx, int(d.Round(time.Hour)/time.Hour))
}

// Limit es lo que una respuesta dice del cupo de peticiones.
type Limit struct {
	Remaining int       // -1 si la respuesta no lo dice
	Reset     time.Time // cero si no lo dice
	Ignore    bool      // la respuesta tiene cupo aparte (la búsqueda de GitHub): no cuenta
}

// spec es lo que cambia de un origen a otro en la capa HTTP.
type spec struct {
	headers   func(h http.Header, token string)
	limits    func(h http.Header) Limit
	notFound  error
	auth      error
	forbidden bool  // un 403 que no es de límite es de acceso: se informa como token rechazado
	scope     error // el 403 «Resource not accessible» de un token al que le falta un permiso (GitHub)
	underBase bool  // además de la máquina, la dirección tiene que colgar de la ruta de Base (una instalación bajo una subruta)
	perMinute int   // lo más que se pide en un minuto; 0 sin freno propio
	anonymous idioma.Texto
}

// Core es la capa HTTP común: guarda el token, lleva la cuenta del cupo y traduce los fallos. Un Core es de una importación.
type Core struct {
	// Base es la dirección de la API; las pruebas la apuntan a un servidor local.
	Base string
	HTTP *http.Client
	// Hop es el transporte de las redirecciones al descargar un adjunto (adjuntos.go): solo direcciones públicas. Las
	// pruebas lo cambian.
	Hop http.RoundTripper
	// Now es el reloj (las pruebas lo cambian).
	Now func() time.Time
	// Max son los topes (topes.go).
	Max Limits

	name  string
	token string
	spec  spec

	mu        sync.Mutex
	remaining int // -1 si no se conoce
	reset     time.Time
	requests  int
	bytes     int64 // descargados
	oversized int
	sent      []time.Time // las peticiones del último minuto (perMinute)
	slowed    bool        // el origen pidió ir más despacio: no se adelanta más

	ahead *early // lo pedido por delante (adelanto.go); nil, no se adelanta
}

func newCore(name, base, token string, s spec) *Core {
	c := &Core{Base: base, Now: time.Now, Max: DefaultLimits, name: name, token: strings.TrimSpace(token), spec: s, remaining: -1}
	// El cliente común de salida (netguard): admite la red interna porque la dirección es la fija del origen; con un servidor que
	// escribe quien importa se llama a BlockPrivate. El token solo viaja a la base: una redirección a otro sitio, o de https a
	// http, no se sigue.
	c.HTTP = netguard.NewClient(netguard.Options{AllowPrivate: true, Timeout: 30 * time.Second, MaxRedirects: 4})
	c.setTransport(netguard.Transport(true))
	c.Hop = netguard.Transport(false)
	return c
}

var errPrivateServer = newErr(ErrServer, textos.IssuesIImpRedInterna.T)

// BlockPrivate deja al cliente hablar solo con direcciones públicas, comprobadas al conectar. Es para un servidor que escribe
// quien importa.
func (c *Core) BlockPrivate() { c.setTransport(netguard.Transport(false)) }

func (c *Core) setTransport(tr *http.Transport) {
	tr.MaxResponseHeaderBytes = maxHeaders
	c.HTTP.Transport = tr
}

// Authenticated dice si hay token.
func (c *Core) Authenticated() bool { return c.token != "" }

// Requests es cuántas peticiones se hicieron.
func (c *Core) Requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.requests
}

// String no deja ver el token si alguien imprime el cliente.
func (c *Core) String() string { return "issueimport.Core{" + c.Base + "}" }

// GoString idem para %#v.
func (c *Core) GoString() string { return c.String() }

func (c *Core) rateLimit(reset time.Time) *RateLimitError {
	return &RateLimitError{Origin: c.name, Anonymous: c.spec.anonymous.En(idioma.ES), anon: c.spec.anonymous, Reset: reset, Authenticated: c.Authenticated(), now: c.Now()}
}

func (c *Core) checkLimit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.remaining == 0 && c.Now().Before(c.reset) {
		return c.rateLimit(c.reset)
	}
	return nil
}

// get hace una petición GET y decodifica el JSON en out. Devuelve las cabeceras para paginar.
func (c *Core) get(ctx context.Context, rawURL string, out any) (http.Header, error) {
	h, body, err := c.fetch(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return nil, c.unreadable(err)
	}
	return h, nil
}

// fetch hace la petición y devuelve el cuerpo, con sus topes.
// fetch suelta el turno y la memoria mientras espera al origen y los vuelve a pedir antes de procesar lo que llegó.
func (c *Core) fetch(ctx context.Context, rawURL string) (http.Header, []byte, error) {
	return c.exchange(ctx, rawURL, nil)
}

// exchange es fetch con cuerpo: con payload la petición es un POST de JSON (GraphQL), con las mismas defensas.
func (c *Core) exchange(ctx context.Context, rawURL string, payload []byte) (http.Header, []byte, error) {
	l := leaseOf(ctx)
	l.drop()
	h, body, err := c.awaited(ctx, rawURL, payload)
	if herr := l.hold(ctx); herr != nil && err == nil {
		return nil, nil, herr
	}
	if err == nil && ctx.Value(chainKey{}) != nil {
		c.prefetch(nextLink(h.Values("Link")))
	}
	return h, body, err
}

// awaited es download usando lo que ya se hubiera pedido por delante.
func (c *Core) awaited(ctx context.Context, rawURL string, payload []byte) (http.Header, []byte, error) {
	if c.ahead != nil && payload == nil && ctx.Value(acceptKey{}) == nil && ctx.Value(smallKey{}) == nil {
		r, ok, err := c.ahead.take(ctx, addressKey(rawURL))
		if err != nil {
			return nil, nil, c.transport(ctx, err)
		}
		if ok {
			return r.header, r.body, r.err
		}
	}
	return c.download(ctx, rawURL, payload)
}

type smallKey struct{}

// acceptKey lleva en el contexto otro Accept para una petición (GitHub: pedir el HTML de un texto).
type acceptKey struct{}

// checkBytes es lo más que se lee al comprobar un origen antes de tener turno.
const checkBytes = 1 << 20

func (c *Core) download(ctx context.Context, rawURL string, payload []byte) (http.Header, []byte, error) {
	if err := c.checkLimit(); err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	spent := c.bytes
	c.mu.Unlock()
	if spent > c.Max.Bytes {
		say := say2(textos.IssuesIImpDescargado, c.name, int64(c.Max.Bytes>>20))
		return nil, nil, &bilingual{say, &budgetError{say.es()}}
	}
	u, err := url.Parse(rawURL)
	base, berr := url.Parse(c.Base)
	if err != nil || berr != nil || u.Host != base.Host || u.Scheme != base.Scheme || c.spec.underBase && !under(u, base) {
		return nil, nil, errors.New("la dirección no es de la API de " + c.name)
	}
	method, sent := http.MethodGet, io.Reader(nil)
	if payload != nil {
		method, sent = http.MethodPost, bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), sent)
	if err != nil {
		return nil, nil, c.unreadable(err)
	}
	req.Header.Set("User-Agent", UserAgent)
	c.spec.headers(req.Header, c.token)
	if accept, ok := ctx.Value(acceptKey{}).(string); ok {
		req.Header.Set("Accept", accept)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.spec.perMinute > 0 {
		if err := c.pace(ctx); err != nil {
			return nil, nil, err
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// El error de net/http lleva la URL, que nunca lleva el token; aun así no se pasa el error tal cual.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if errors.Is(err, netguard.ErrBlocked) {
			return nil, nil, &bilingual{func(ctx context.Context) string {
				return textos.IssuesIImpNoHable.T(ctx, c.name, idioma.Mensaje(ctx, errPrivateServer))
			}, errPrivateServer}
		}
		return nil, nil, c.transport(ctx, err)
	}
	defer resp.Body.Close()
	lim := c.spec.limits(resp.Header)
	c.mu.Lock()
	c.requests++
	if !lim.Ignore {
		if lim.Remaining >= 0 {
			c.remaining = lim.Remaining
		}
		if !lim.Reset.IsZero() {
			c.reset = lim.Reset
		}
	}
	remaining, reset := c.remaining, c.reset
	c.mu.Unlock()
	// De una respuesta que no es 200 solo interesa el mensaje.
	page := c.Max.PageBytes
	if ctx.Value(smallKey{}) != nil {
		page = min(page, checkBytes)
	}
	read := int64(page) + 1
	if resp.StatusCode != http.StatusOK {
		read = maxErrorBody
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, read))
	if err != nil {
		return nil, nil, c.transport(ctx, err)
	}
	c.mu.Lock()
	c.bytes += int64(len(body))
	c.mu.Unlock()
	switch {
	case resp.StatusCode == http.StatusOK:
		if len(body) > c.Max.PageBytes {
			say := say2(textos.IssuesIImpRespuestaGrande, c.name, int(c.Max.PageBytes>>20))
			return nil, nil, &bilingual{say, &pageError{say.es()}}
		}
	case resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && (remaining == 0 || resp.Header.Get("Retry-After") != "" || secondaryLimit(body))):
		c.mu.Lock()
		c.slowed = true
		c.mu.Unlock()
		if remaining != 0 && secondaryLimit(body) { // no es el cupo: GitHub pide esperar al menos un minuto
			reset = c.Now().Add(time.Minute)
		}
		rl := c.rateLimit(reset)
		if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			rl.Reset = c.Now().Add(time.Duration(ra) * time.Second)
		}
		return nil, nil, rl
	case resp.StatusCode == http.StatusForbidden && c.token != "" && c.spec.scope != nil && bytes.Contains(body, []byte("Resource not accessible")):
		return nil, nil, c.spec.scope
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil, c.spec.notFound
	case resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode == http.StatusForbidden && c.spec.forbidden):
		if c.token == "" { // no hay token que rechazar
			return nil, nil, newErr(ErrAuth, say1(textos.IssuesIImpPideToken, c.name))
		}
		return nil, nil, c.spec.auth
	default:
		detail := Clip(scrub(apiMessage(body), c.token), 200)
		say := func(ctx context.Context) string {
			shown := detail
			if shown == "" {
				shown = textos.IssuesIImpSinDetalle.T(ctx)
			}
			return textos.IssuesIImpRespondio.T(ctx, c.name, resp.StatusCode, shown)
		}
		var failed error = &bilingual{say, &plainErr{msg: Frase(say).es()}}
		if resp.StatusCode >= http.StatusInternalServerError {
			failed = unreachable{failed}
		}
		return nil, nil, failed
	}
	return resp.Header, body, nil
}

func apiMessage(body []byte) string {
	var m struct {
		Message json.RawMessage `json:"message"` // sin construirlo si no es un texto
	}
	var s string
	if json.Unmarshal(body, &m) == nil && json.Unmarshal(m.Message, &s) == nil && s != "" {
		return s // se recorta después de quitarle el token: cortado a la mitad no se reconocería
	}
	return ""
}

// under dice si u cuelga de base: mismo esquema y máquina, y su ruta por debajo de la de base, sin «.», «..» ni separadores
// escondidos que el otro lado pudiera entender como subir de nivel.
func under(u, base *url.URL) bool {
	if u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || strings.Contains(u.Path, `\`) {
		return false
	}
	escaped := strings.ToLower(u.EscapedPath())
	if strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%5c") || strings.Contains(escaped, "%2e") {
		return false
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return strings.HasPrefix(u.Path, strings.TrimSuffix(base.Path, "/")+"/")
}

// isLoopback dice si el servidor es de esta misma máquina (el único caso en que se acepta http).
func isLoopback(host string) bool {
	host = strings.ToLower(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
