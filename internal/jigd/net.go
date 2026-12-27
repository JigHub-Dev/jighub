package jigd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"jighub/internal/config"
	"jighub/internal/netguard"
	"jighub/internal/obs"
	"jighub/internal/scope"
	"jighub/internal/tope"
)

// Transporte de red (P5): los mismos mensajes del socket, por HTTPS.
//
//   - POST {URL}/v1/<op> con el cuerpo {"id","op","args"}; la respuesta es la misma {"id","ok","result"|"error"}.
//   - GET {URL}/v1/events?all=1 con Last-Event-ID: un solo flujo SSE con los diarios de todos los proyectos (ver StreamAll).
//   - Cada petición lleva `Authorization: DPoP <token>` y una prueba `DPoP` (RFC 9449) firmada por una clave Ed25519 propia de este
//     proceso; el token lo emite jighub (Auth) ligado a esa clave (`cnf.jkt`). Vive 5 minutos y se renueva solo; un 401 renueva y
//     reintenta una vez.
//   - Las lecturas de un @N fijo llevan ETag en jigd: se guardan en memoria y se piden con If-None-Match (304 no baja el cuerpo).
//
// Se elige por configuración (JIGHUB_JIGD_URL); sin ella se usa el socket Unix, que sigue siendo el valor por defecto.

// TokenRequest es lo que el transporte pide a Auth: un token con ese alcance para esa identidad, ligado a la clave JKT.
type TokenRequest struct {
	Handle string // persona que actúa; vacío es la identidad de servicio de jighub
	Scope  string // `<proyecto>:<clase>` separados por espacios
	JKT    string // huella RFC 7638 de la clave DPoP del cliente (cnf.jkt)
	ActAs  string // autor de un cambio ajeno que esta petición declara (`act_as` de jig); vacío casi siempre
	// Retired es el tronco de propuesta que jighub ya dio por cerrado y va a cerrar en jig sin que nadie lo firme. Solo lo pone
	// CloseRetiredTrunk; vacío en todo lo demás.
	Retired string
	// Withdraw: la persona retira lo retenido en lo que puso algo. Solo lo pone Client.Withdraw, y el alcance es el de la sola operación
	// `reject`.
	Withdraw bool
}

// Auth emite los tokens de acceso hacia jigd. Lo implementa el emisor de jighub (internal/jigdauth); aquí es una interfaz para que
// este paquete no dependa de cuentas.
type Auth interface {
	Token(ctx context.Context, r TokenRequest) (token string, expires time.Time, err error)
}

// ReasonNoRole es el `details.reason` del `Forbidden` con el que el emisor niega un token: quien lo pide no puede eso en jighub.
const ReasonNoRole = "jighub_permission"

// Identity es la persona en cuyo nombre se hace una operación. Solo importa por red: el token lleva su `sub` y su `human`, que
// es lo que jig registra como quien la hizo, y el emisor solo lo da si esa persona puede (opScopes). Por el socket se ignora.
type Identity struct{ Handle string }

type identKey struct{}

// WithIdentity marca que las llamadas hechas con ctx actúan en nombre de esa persona.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identKey{}, id)
}

func identityOf(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identKey{}).(Identity)
	return id, ok && id.Handle != ""
}

// NetConfig configura el transporte de red.
type NetConfig struct {
	URL       string // dónde se conecta: https://jigd.ejemplo.com, o http://127.0.0.1:7080 tras un proxy que termina TLS
	PublicURL string // el `public_url` de jigd (contra el que valida el htu de DPoP); por defecto, URL
	CAFile    string // CA o certificado propio para un jigd con certificado no público (opcional)
	Auth      Auth
	Timeout   time.Duration
}

type cachedRead struct {
	etag string
	body []byte
}

type netTransport struct {
	base, public string
	http         *http.Client // peticiones con tiempo máximo
	stream       *http.Client // flujos SSE: sin tiempo máximo
	auth         Auth
	key          ed25519.PrivateKey
	jwk          map[string]string
	jkt          string

	mu     sync.Mutex
	tokens map[string]tokenEntry
	etags  map[string]cachedRead
	size   int
}

type tokenEntry struct {
	tok string
	exp time.Time
}

// maxETagBytes es la memoria que ocupan las lecturas guardadas por ETag, con sus claves (llevan los argumentos, y una ruta
// larga la pone quien hace la petición).
var maxETagBytes = int(tope.OwnCaches.ETag)

// NewNet crea un cliente que habla con jigd por HTTPS.
func NewNet(cfg NetConfig) (*Client, error) {
	if cfg.Auth == nil {
		return nil, errors.New("jigd por red: falta el emisor de tokens") // idioma: no, registro del servidor
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("jigd por red: JIGHUB_JIGD_URL %q no es una dirección http(s): se espera https://host[:puerto]", config.SinClave(cfg.URL)) // idioma: no, registro del servidor
	}
	pub := cfg.PublicURL
	if pub == "" {
		pub = cfg.URL
	}
	if _, err := url.Parse(pub); err != nil {
		return nil, fmt.Errorf("jigd por red: dirección pública inválida: %w", err) // idioma: no, registro del servidor
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("jigd por red: no se pudo leer la CA; pon en JIGHUB_JIGD_CA_FILE la ruta de un PEM que jighub pueda leer: %w", err) // idioma: no, registro del servidor
		}
		pool, _ := x509.SystemCertPool()
		if pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("jigd por red: JIGHUB_JIGD_CA_FILE no trae certificados PEM: pon el certificado de jigd o el de su CA") // idioma: no, registro del servidor
		}
		tlsCfg.RootCAs = pool
	}
	// jig corta la conexión que lleva un rato parada: a los 10 s por http y a los 60 por https (HTTP/2). Aquí se suelta antes: una
	// petición que saliera por ella justo entonces se perdería, y aprobar o anotar no se puede repetir.
	idle := 50 * time.Second
	if u.Scheme == "http" {
		idle = 8 * time.Second
	}
	// Plazos para llegar a jig; el de la respuesta lo pone cada operación.
	tr := &http.Transport{TLSClientConfig: tlsCfg, ForceAttemptHTTP2: true,
		DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConnsPerHost: 8, IdleConnTimeout: idle,
		MaxResponseHeaderBytes: netguard.MaxResponseHeaderBytes}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	pubKey, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	jwk := map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64(pubKey)}
	t := &netTransport{
		base: strings.TrimRight(cfg.URL, "/"), public: strings.TrimRight(pub, "/"),
		// Sin Timeout propio: cada llamada llega con el plazo de su operación (Client.send) y uno fijo aquí lo recortaría.
		http: &http.Client{Transport: tr}, stream: &http.Client{Transport: tr},
		auth: cfg.Auth, key: priv, jwk: jwk, jkt: thumbprint(jwk), tokens: map[string]tokenEntry{}, etags: map[string]cachedRead{},
	}
	c := &Client{timeout: timeout, net: t}
	return c, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// thumbprint es la huella RFC 7638 de una clave OKP: el JSON canónico con los miembros obligatorios en orden alfabético.
func thumbprint(jwk map[string]string) string {
	canon := fmt.Sprintf(`{"crv":%q,"kty":%q,"x":%q}`, jwk["crv"], jwk["kty"], jwk["x"])
	sum := sha256.Sum256([]byte(canon))
	return b64(sum[:])
}

// proof firma la prueba DPoP de una petición: método, URL pública sin consulta y hash del token.
func (t *netTransport) proof(method, htu, token string) (string, error) {
	hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": t.jwk})
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	ath := sha256.Sum256([]byte(token))
	claims, _ := json.Marshal(map[string]any{"jti": b64(jti), "htm": method, "htu": htu, "iat": time.Now().Unix(), "ath": b64(ath[:])})
	signing := b64(hdr) + "." + b64(claims)
	return signing + "." + b64(ed25519.Sign(t.key, []byte(signing))), nil
}

func (t *netTransport) readScope() string { return scope.All(scope.Read) }

// token pide al emisor el de esta petición. Solo se guardan los del servicio que no son de administración ni cierran un tronco:
// el de una persona se emite cada vez, para que sus permisos (y los de su token de API) se comprueben en cada operación.
func (t *netTransport) token(ctx context.Context, r TokenRequest, force bool) (string, error) {
	keep := r.Handle == "" && r.Retired == "" && !strings.Contains(r.Scope, ":"+scope.Admin) && r.Scope != scope.All(scope.Tokens)
	t.mu.Lock()
	e, ok := t.tokens[r.Scope]
	t.mu.Unlock()
	if keep && ok && !force && time.Until(e.exp) > 30*time.Second {
		return e.tok, nil
	}
	r.JKT = t.jkt
	tok, exp, err := t.auth.Token(ctx, r)
	if err != nil {
		return "", fmt.Errorf("jigd por red: no se pudo emitir el token: %w", err) // idioma: no, registro del servidor
	}
	if keep {
		t.mu.Lock()
		if len(t.tokens) > 256 {
			t.tokens = map[string]tokenEntry{}
		}
		t.tokens[r.Scope] = tokenEntry{tok, exp}
		t.mu.Unlock()
	}
	return tok, nil
}

var fixedTx = regexp.MustCompile(`^(@?\d+|@\d+\.\.@\d+)$`)

// immutableRead dice si la lectura es de un @N fijo (jigd la marca con ETag e immutable). @1 no cuenta: `jig push` lo
// sustituye en un proyecto recién creado y el ETag sigue siendo el mismo.
func immutableRead(op string, args map[string]any) bool {
	switch op {
	case "cat", "diff", "tree", "blame", "show":
	default:
		return false
	}
	if _, ok := args["folder"]; ok {
		return false
	}
	switch v := args["tx"].(type) {
	case int, int64, uint64, float64:
		return fmt.Sprint(v) != "1"
	case string:
		return fixedTx.MatchString(v) && v != "1" && v != "@1"
	}
	return false
}

// signedByToken prepara por red una entrada cuyo autor es la misma persona que firma el token. jig pide `act_as` en cuanto se
// declara `author`, aunque sea uno mismo: no se declara, y el cambio queda a su nombre sin ese permiso. En `graft` jig no pone la
// persona del token en `human` (en `land` sí), así que va aquí.
func signedByToken(ctx context.Context, op string, args map[string]any) map[string]any {
	ident, ok := identityOf(ctx)
	if author, _ := args["author"].(string); !ok || author == "" || author != ident.Handle || op != "land" && op != "graft" {
		return args
	}
	args = maps.Clone(args)
	delete(args, "author")
	if op == "graft" {
		args["human"] = ident.Handle
	}
	return args
}

// tokenAsk es el token que pide una operación con la identidad que lleva ctx.
func tokenAsk(ctx context.Context, op, project string, args map[string]any) (TokenRequest, error) {
	ident, hasIdent := identityOf(ctx)
	want, person, err := scopeFor(op, project)
	if err != nil {
		return TokenRequest{}, err
	}
	ask := TokenRequest{Scope: want}
	if name := retiredOf(ctx); name != "" && op == "trunk_close" && args["name"] == name {
		ask = TokenRequest{Scope: scope.Project(project, scope.TrunkClose), Retired: name}
	} else if person && hasIdent {
		ask.Handle = ident.Handle
		// Entrar el cambio de otra persona pide declarar su autoría: el token la nombra a ella y a nadie más.
		if author, _ := args["author"].(string); op == "land" || op == "graft" {
			ask.ActAs = author
		}
		if op == "reject" && withdrawing(ctx) {
			ask.Scope, ask.Withdraw = scope.Project(project, scope.Reject), true
		}
	}
	return ask, nil
}

func (t *netTransport) call(ctx context.Context, op string, args map[string]any, id string, out any) error {
	args = signedByToken(ctx, op, args)
	body, err := json.Marshal(request{ID: id, Op: op, Args: args})
	if err != nil {
		return err
	}
	project, _ := args["project"].(string)
	ask, err := tokenAsk(ctx, op, project, args)
	if err != nil {
		return err
	}
	var cacheKey string
	var cached cachedRead
	var haveCache bool
	if immutableRead(op, args) {
		kb, _ := json.Marshal(args) // las claves de un map salen ordenadas
		cacheKey = op + "\x00" + string(kb)
		t.mu.Lock()
		cached, haveCache = t.etags[cacheKey]
		t.mu.Unlock()
	}
	endpoint := t.base + "/v1/" + op
	htu := t.public + "/v1/" + op
	for attempt := 0; ; attempt++ {
		tok, err := t.token(ctx, ask, attempt > 0)
		if err != nil {
			return err
		}
		pr, err := t.proof(http.MethodPost, htu, tok)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", jigLang)
		req.Header.Set("Authorization", "DPoP "+tok)
		req.Header.Set("DPoP", pr)
		if rid := obs.RequestID(ctx); rid != "" {
			req.Header.Set(obs.RequestIDHeader, rid)
		}
		if haveCache {
			req.Header.Set("If-None-Match", cached.etag)
		}
		resp, err := t.http.Do(req)
		if err != nil {
			return sinRespuesta(err)
		}
		limit := maxResponse(op)
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		resp.Body.Close()
		if rerr != nil {
			return sinRespuesta(rerr)
		}
		if len(raw) > limit {
			return fmt.Errorf("jigd %s: respuesta demasiado grande", op)
		}
		// Un proxy puede devolver en su página de error las cabeceras que recibió: el token no pasa a ningún error. Se quita antes de
		// que decodeResponse recorte el cuerpo, que dejaría un trozo sin reconocer.
		if resp.StatusCode != http.StatusOK && bytes.Contains(raw, []byte(tok)) {
			raw = bytes.ReplaceAll(raw, []byte(tok), []byte("[token]"))
		}
		// Lo que entra por partes no se repite solo: el token puede caducar a mitad, y con parte ya dentro el mismo `base` parece que el
		// tronco avanzó por otro lado.
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			continue // el token pudo caducar o la hora difiere un poco: se emite otro y se reintenta una vez
		}
		if resp.StatusCode == http.StatusNotModified && haveCache {
			raw = cached.body
		} else if etag := resp.Header.Get("ETag"); etag != "" && resp.StatusCode == http.StatusOK && cacheKey != "" {
			t.store(cacheKey, etag, raw)
		}
		return markLimited(decodeResponse(op, resp.StatusCode, raw, out), resp)
	}
}

// jigLang es el idioma en que jig dice lo que rechaza antes de leer la petición; sin cabecera, en inglés. El resto ya lo dice en
// español, que es como jighub guarda y traduce sus mensajes.
const jigLang = "es"

// markLimited anota en el error que jig rechazó por el tope (429) y cuánto pide esperar (cabecera o `details.retry_after_s`). Su
// `TooBusy` pasa a llamarse `Busy`, con la garantía de que no aplicó nada; un 429 de un proxy de delante no la trae.
func markLimited(err error, resp *http.Response) error {
	var e *Error
	if resp.StatusCode != http.StatusTooManyRequests || !errors.As(err, &e) {
		return err
	}
	e.Limited, e.RetryAfter = true, retryAfter(resp.Header)
	if e.RetryAfter == 0 {
		var d struct {
			S uint32 `json:"retry_after_s"`
		}
		_ = json.Unmarshal(e.Details, &d)
		e.RetryAfter = time.Duration(d.S) * time.Second
	}
	if e.Code == "TooBusy" {
		e.Code, e.NotApplied = "Busy", true
	}
	return err
}

func (t *netTransport) store(key, etag string, body []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if old, ok := t.etags[key]; ok {
		t.size -= len(key) + len(old.body)
	}
	n := len(key) + len(body)
	if n > maxETagBytes/8 {
		delete(t.etags, key)
		return
	}
	if t.size+n > maxETagBytes { // memoria llena: se vacía (lo inmutable se vuelve a pedir y a guardar)
		t.etags, t.size = map[string]cachedRead{}, 0
	}
	t.etags[key] = cachedRead{etag, body}
	t.size += n
}

// decodeResponse interpreta el cuerpo igual que el socket; si no es JSON (un proxy, un 502) lo traduce por el estado HTTP.
func decodeResponse(op string, status int, raw []byte, out any) error {
	var resp response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return &Error{Op: op, Code: codeForStatus(status), Message: fmt.Sprintf("HTTP %d: %s", status, strings.TrimSpace(string(raw[:min(len(raw), 200)]))), NotJig: true}
	}
	if !resp.OK {
		if resp.Error == nil {
			return &Error{Op: op, Code: codeForStatus(status), Message: "respuesta sin ok ni error", NotJig: true} // idioma: no, registro del servidor
		}
		return &Error{Op: op, Code: resp.Error.Code, Message: resp.Error.Message, Details: resp.Error.Details}
	}
	if out == nil {
		return nil
	}
	if err := unmarshalResult(resp.Result, out); err != nil {
		return fmt.Errorf("jigd %s: resultado inesperado: %w", op, err)
	}
	return nil
}

func codeForStatus(s int) string {
	switch s {
	case 400:
		return "InvalidArgument"
	case 401:
		return "Unauthenticated"
	case 403:
		return "Forbidden"
	case 404:
		return "NotFound"
	case 409:
		return "Conflict"
	case 410:
		return "Gone"
	case 429:
		return "Busy"
	case 502, 503, 504:
		return "Unavailable"
	}
	return "Unknown"
}

// ErrNoStream es lo que da StreamAll cuando el transporte no es de red: quien llama usa `events` con long-poll.
var ErrNoStream = errors.New("este transporte no tiene flujo SSE") // idioma: no, registro del servidor

// ErrReauth es el fin normal de un flujo: el token caducó (`event: reauth`). Se reconecta con un token nuevo y el último cursor.
var ErrReauth = errors.New("el flujo pide un token nuevo") // idioma: no, registro del servidor

// CanStream dice si el cliente habla por red y por tanto tiene flujo SSE.
func (c *Client) CanStream() bool { return c.net != nil }

// ErrNoAllStream es lo que da StreamAll cuando el jigd conectado no conoce `all=1` (anterior a jig @224): lo contesta como el
// flujo de un proyecto al que le falta el nombre. No hay otro camino: hasta que se actualice no hay avisos por el diario.
var ErrNoAllStream = errors.New("el jigd conectado no admite el flujo de eventos de todos los proyectos (all=1, jig @224 o posterior)") // idioma: no, registro del servidor

// StreamAll abre GET /v1/events?all=1, los diarios de todos los proyectos y troncos en una sola conexión, y llama a fn por cada
// evento, en orden; de un nombre en duda (en_duda.go) solo llega `reset`, sin decir qué pasó. after es el cursor (el `id` del SSE, que se reenvía tal
// cual); vacío empieza desde ahora. opened, si está, se llama una vez cuando jigd ya fijó desde dónde envía: lo anterior a ese
// momento que no esté tras el cursor no va a llegar. Devuelve el cursor al que se llegó y por qué terminó: ErrReauth si caducó el
// token, ErrNoAllStream, o el error de conexión. Un cursor vacío tras pasar uno quiere decir que jigd ya no lo admite. Lo que se
// perdiera de un proyecto llega como evento `reset` sin cortar el flujo; sin proyecto, puede ser de cualquiera (también el de un
// evento que no se entiende).
func (c *Client) StreamAll(ctx context.Context, after string, opened func(), fn func(Event) error) (string, error) {
	if c.net == nil {
		return after, ErrNoStream
	}
	return c.net.sse(ctx, after, opened, func(ev Event) error {
		if ev.Project != "" && c.holds("events", ev.Project, nil) != nil {
			if ev.Type == "access" {
				return nil
			}
			// Lo que pasó no sale, pero sí que pasó algo: el cursor sigue adelante y no se va a repetir cuando deje de estar en duda.
			ev = Event{Type: "reset", Project: ev.Project}
		}
		return fn(ev)
	})
}

func (t *netTransport) sse(ctx context.Context, after string, opened func(), fn func(Event) error) (string, error) {
	last := after
	tok, err := t.token(ctx, TokenRequest{Scope: t.readScope()}, false)
	if err != nil {
		return last, err
	}
	htu := t.public + "/v1/events"
	pr, err := t.proof(http.MethodGet, htu, tok)
	if err != nil {
		return last, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.base+"/v1/events?all=1", nil)
	if err != nil {
		return last, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Accept-Language", jigLang)
	req.Header.Set("Authorization", "DPoP "+tok)
	req.Header.Set("DPoP", pr)
	if rid := obs.RequestID(ctx); rid != "" {
		req.Header.Set(obs.RequestIDHeader, rid)
	}
	if after != "" {
		req.Header.Set("Last-Event-ID", after)
	}
	// Vigilante: jigd manda un latido cada pocos segundos; si pasa un minuto sin una sola línea (tampoco las cabeceras), la
	// conexión está muerta. Es el único plazo del flujo, que no termina solo.
	alive := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-alive:
			case <-time.After(60 * time.Second):
				cancel()
				return
			}
		}
	}()
	resp, err := t.stream.Do(req)
	if err != nil {
		return last, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if resp.StatusCode == http.StatusUnauthorized {
			t.mu.Lock()
			delete(t.tokens, t.readScope()) // el próximo intento pide otro
			t.mu.Unlock()
		}
		err := decodeResponse("events", resp.StatusCode, raw, nil)
		var e *Error
		switch {
		case resp.StatusCode == http.StatusRequestHeaderFieldsTooLarge || cursorUnusable(err):
			last = "" // jigd no admite ese cursor: se empieza desde ahora
		case resp.StatusCode == http.StatusBadRequest && errors.As(err, &e) && !e.NotJig:
			return last, fmt.Errorf("%w: %v", ErrNoAllStream, err)
		}
		return last, markLimited(err, resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var evName, data, id string
	// El cursor avanza con cada trama que lo trae, también las que solo traen `id` (la primera, al abrir, es una).
	advance := func() {
		if id != "" {
			last = id
		}
	}
	flush := func() error {
		defer func() { evName, data, id = "", "", "" }()
		switch evName {
		case "reauth": // caducado o revocado: el próximo intento pide otro token
			t.mu.Lock()
			delete(t.tokens, t.readScope())
			t.mu.Unlock()
			return ErrReauth
		case "error":
			var e struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal([]byte(data), &e)
			return &Error{Op: "events", Code: e.Code, Message: e.Message}
		case "":
			advance()
			if id != "" && opened != nil {
				opened()
				opened = nil
			}
			return nil
		}
		var ev Event
		var mismatch *json.UnmarshalTypeError
		// Con un campo de otra forma queda lo demás, que basta para despertar a su proyecto. Si no se sabe ni de qué proyecto es, no
		// corta el flujo, pero cuenta como un hueco: puede ser de cualquiera.
		if err := json.Unmarshal([]byte(data), &ev); err != nil && (!errors.As(err, &mismatch) || ev.Project == "") {
			ev = Event{Type: "reset"}
		}
		if ev.Type == "" {
			ev.Type = evName
		}
		if err := fn(ev); err != nil {
			return err
		}
		advance()
		return nil
	}
	for sc.Scan() {
		select {
		case alive <- struct{}{}:
		default:
		}
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return last, err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(line[3:])
		case strings.HasPrefix(line, "event:"):
			evName = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			if data != "" {
				data += "\n"
			}
			data += strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		if errors.Is(err, bufio.ErrTooLong) {
			last = "" // repetir desde el mismo cursor daría la misma línea y pararía el flujo de todos: se empieza desde ahora
		}
		return last, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return last, io.EOF
}

// cursorUnusable dice si jigd rechazó el cursor de `all=1` (mal escrito o de otra versión).
func cursorUnusable(err error) bool {
	var e *Error
	var d struct {
		Reason string `json:"reason"`
	}
	return errors.As(err, &e) && e.Code == "InvalidArgument" && json.Unmarshal(e.Details, &d) == nil && d.Reason == "cursor_unusable"
}
