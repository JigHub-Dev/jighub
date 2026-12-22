// Package mantenimiento pone la instalación en solo lectura mientras quien la administra trabaja en ella (respaldos,
// migraciones largas, un incidente): se sigue viendo todo y entrar funciona, pero nada de lo que escribe se atiende.
//
// El interruptor está en la base (instance_settings), así que vale para todas las instancias. No para los trabajos de fondo ni
// lo que los ejecutores hablan con jigd sin pasar por jighub.
package mantenimiento

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const key = "mantenimiento"

// DefaultMessage es lo que se dice si no se escribe otra cosa.
const DefaultMessage = "La instalación está en mantenimiento: por ahora solo se puede leer."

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

// Banner es lo que el mantenimiento enseña arriba de las páginas. Vacío: nada.
func (s State) Banner() string {
	if s.On {
		return s.Message
	}
	return ""
}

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
	case "/aviso-instalacion/cerrar": // solo deja una cookie en el navegador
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
		h.Set("Retry-After", "120")
		h.Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/scim/") {
			h.Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "mantenimiento", "message": message})
			return
		}
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, message+"\n")
	})
}
