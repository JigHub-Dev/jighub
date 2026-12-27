// Package mantenimiento pone la instalación en solo lectura mientras quien la administra trabaja en ella (respaldos,
// migraciones largas, un incidente): se sigue viendo todo y entrar funciona, pero nada de lo que escribe se atiende.
//
// El interruptor está en la base (instance_settings), así que vale para todas las instancias. No para los trabajos de fondo ni
// lo que los ejecutores hablan con jigd sin pasar por jighub: a jig lo frena el emisor de tokens, que mientras dura no da
// alcance de escritura (internal/tokens/solo_lectura.go).
package mantenimiento

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const key = "mantenimiento"

// DefaultMessage es lo que se dice si no se escribe otra cosa.
var DefaultMessage = textos.ProyectoBaseBMantenimiento.En(idioma.ES)

// visible es el aviso en el idioma de ctx: el de serie se traduce; el que escribió quien administra sale tal cual.
func visible(ctx context.Context, message string) string {
	if message == DefaultMessage {
		return textos.ProyectoBaseBMantenimiento.T(ctx)
	}
	return message
}

// maxMessage recorta el aviso: cabe en una línea de error.
const maxMessage = 300

// ttl es cuánto tarda, como mucho, en notarse un cambio en una instancia en marcha.
const ttl = 5 * time.Second

// Enable deja la instalación en solo lectura con ese aviso (vacío: DefaultMessage) y devuelve el que quedó.
func Enable(ctx context.Context, pool *pgxpool.Pool, message string) (string, error) {
	message = Clean(message)
	_, err := pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now()`, key, message)
	return message, err
}

// Disable vuelve a la normalidad. Dice si estaba puesto.
func Disable(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	tag, err := pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, key)
	return tag.RowsAffected() > 0, err
}

// Read dice si está puesto y con qué aviso.
func Read(ctx context.Context, pool *pgxpool.Pool) (message string, on bool, err error) {
	err = pool.QueryRow(ctx, `SELECT value FROM instance_settings WHERE key = $1`, key).Scan(&message)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return message, err == nil, err
}

// State es si la instalación está en solo lectura y con qué aviso.
type State struct {
	On      bool
	Message string
}

// Switch es el interruptor para quien lo maneja desde fuera de la terminal del servidor (la API).
type Switch struct{ Pool *pgxpool.Pool }

// Read es Read sobre su base.
func (s Switch) Read(ctx context.Context) (string, bool, error) { return Read(ctx, s.Pool) }

// Enable es Enable sobre su base.
func (s Switch) Enable(ctx context.Context, message string) (string, error) {
	return Enable(ctx, s.Pool, message)
}

// Disable es Disable sobre su base.
func (s Switch) Disable(ctx context.Context) (bool, error) { return Disable(ctx, s.Pool) }

// Banner es lo que el mantenimiento enseña arriba de las páginas. Vacío: nada.
func (s State) Banner() string {
	if s.On {
		return s.Message
	}
	return ""
}

// BannerIn es Banner en el idioma de ctx.
func (s State) BannerIn(ctx context.Context) string { return visible(ctx, s.Banner()) }

// ReadState lee el interruptor.
func ReadState(ctx context.Context, pool *pgxpool.Pool) (s State, err error) {
	s.Message, s.On, err = Read(ctx, pool)
	return s, err
}

// Clean deja el aviso en una línea corta.
func Clean(message string) string {
	message = strings.Join(strings.FieldsFunc(message, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(message); len(r) > maxMessage {
		message = string(r[:maxMessage])
	}
	if message == "" {
		return DefaultMessage
	}
	return message
}

// Gate corta las escrituras mientras el interruptor está puesto. Recuerda lo leído unos segundos.
type Gate struct {
	read func(context.Context) (State, error)
	now  func() time.Time

	mu      sync.Mutex
	checked time.Time
	last    State
}

// NewGate lee el interruptor de la base.
func NewGate(pool *pgxpool.Pool) *Gate {
	return &Gate{now: time.Now, read: func(ctx context.Context) (State, error) { return ReadState(ctx, pool) }}
}

// State es lo último leído, como mucho de hace unos segundos.
func (g *Gate) State(ctx context.Context) State {
	if g == nil { // sin interruptor, nunca hay mantenimiento
		return State{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.now().Sub(g.checked) >= ttl {
		g.checked = g.now()
		// Si la base no contesta se mantiene lo último que se supo: las escrituras fallarán solas.
		if s, err := g.read(ctx); err == nil {
			g.last = s
		}
	}
	return g.last
}

// SwitchPath es la ruta de la API que pone y quita el mantenimiento: se atiende durante él, o no habría cómo quitarlo.
const SwitchPath = "/api/v1/instance/maintenance"

// Exempt son las peticiones que se atienden también en mantenimiento: las que solo leen y las de entrar y salir.
func Exempt(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch first {
	case "entrar", "salir", "recuperar", "sso":
		return true
	}
	switch path {
	case "/aviso-instalacion/cerrar", "/aviso-organizacion/cerrar": // solo dejan una cookie en el navegador
		return true
	case "/mcp": // todo en MCP es POST, también leer: lo que escribe lo corta Wrap sobre la llamada de dentro a la API
		return true
	case SwitchPath: // quitar el mantenimiento
		return true
	case "/oauth/token", "/oauth/revoke", "/oauth/introspect", "/oauth/device_authorization":
		return true
	}
	return false
}

// Wrap responde 503 a lo que escribiría mientras dura el mantenimiento.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if Exempt(r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		state := g.State(r.Context())
		message := state.Message
		if !state.On {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Retry-After", strconv.Itoa(retryAfter))
		h.Set("Cache-Control", "no-store")
		kind, body := refusal(r.URL.Path, message)
		inCallerLanguage(body, r.Header.Get("Accept-Language"), message)
		if body != nil {
			h.Set("Content-Type", kind)
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		// Aquí aún no se ha fijado el idioma de la petición: se mira lo que pide el navegador.
		var cookie string
		if c, err := r.Cookie(idioma.Cookie); err == nil {
			cookie = c.Value
		}
		ctx := idioma.ConPeticion(r.Context(), idioma.DelNavegador(cookie, r.Header.Get("Accept-Language")))
		_, _ = io.WriteString(w, visible(ctx, message)+"\n")
	})
}

// ErrorCode es el `error.code` de la API mientras dura el mantenimiento.
const ErrorCode = "maintenance"

// retryAfter son los segundos tras los que tiene sentido volver a probar una escritura.
const retryAfter = 120

// apiNextStep sigue al aviso en la API (jh, SDK, MCP): qué pasó con lo pedido y quién lo quita.
const apiNextStep = "No se escribió nada y leer sigue funcionando; lo quita quien administra la instalación: vuelve a intentarlo después." // idioma: no: API

type apiRefusal struct {
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Details apiDetails `json:"details"`
}

type apiDetails struct {
	Reason        string `json:"reason"`
	WritesBlocked bool   `json:"writes_blocked"`
	RetryAfter    int    `json:"retry_after_seconds"`
	Who           string `json:"who"`
}

// sentence cierra con punto el aviso que escribió quien administra, para poder seguirlo.
func sentence(s string) string {
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// inCallerLanguage pone en inglés el mensaje de la API si se pide con Accept-Language. El aviso que escribió quien
// administra se queda como está.
func inCallerLanguage(body any, accept, message string) {
	m, ok := body.(map[string]any)
	if !ok || accept == "" {
		return
	}
	e, ok := m["error"].(apiRefusal)
	if !ok {
		return
	}
	l := idioma.DelNavegador("", accept)
	say := func(s string) string {
		out, ok := textos.MensajeAPI(l, 0, s)
		if !ok {
			return s
		}
		return out
	}
	e.Message = say(sentence(message)) + " " + say(apiNextStep)
	m["error"] = e
}

// refusal es la negativa con la forma que entiende cada cliente, para que el aviso llegue a quien escribe: la de la API (jh,
// SDK, MCP), la de SCIM y la de los registros de paquetes. nil: texto plano.
func refusal(path, message string) (contentType string, body any) {
	const plain = "application/json; charset=utf-8"
	switch {
	case strings.HasPrefix(path, "/api/"):
		return plain, map[string]any{"error": apiRefusal{Code: ErrorCode, Message: sentence(message) + " " + apiNextStep,
			Details: apiDetails{Reason: ErrorCode, WritesBlocked: true, RetryAfter: retryAfter, Who: "instance_admin"}}}
	case strings.HasPrefix(path, "/scim/"):
		return "application/scim+json; charset=utf-8", map[string]any{
			"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"}, "status": "503", "detail": message}
	case strings.HasPrefix(path, "/registry/"):
		return plain, map[string]string{"error": message}
	}
	return "", nil
}
