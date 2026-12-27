// Package oauthsrv es el servidor OAuth 2.1 de jighub para aplicaciones de terceros y clientes MCP, como las GitHub Apps y las
// OAuth Apps de GitHub o las Applications de GitLab.
//
// Qué hace: registra aplicaciones (de una persona o de una organización, o dinámicas por RFC 7591), atiende el flujo de código
// con PKCE S256 obligatorio (/oauth/authorize, /oauth/token con authorization_code y refresh_token), revoca (RFC 7009) e
// introspecciona (RFC 7662), publica los metadatos del servidor (RFC 8414) y del recurso protegido (RFC 9728) y entiende los
// indicadores de recurso (RFC 8707). No hay flujo implícito ni de contraseña.
//
// Lo que emite son tokens de jighub normales: `jh_oat_` + 40 alfanuméricos (1 hora) y `jh_ort_` + 40 (refresco de 30 días, de
// un solo uso). De todo secreto solo se guarda el SHA-256. /api/v1 acepta el token de acceso con la misma regla que un token
// personal: nunca puede más que su titular (authz.Can intersecta el alcance del token con los derechos de la persona).
//
// La autorización de una persona a una aplicación es una «familia»: refrescar emite otro par y marca el viejo como usado; si un
// refresco usado vuelve a presentarse (robo o copia), se revoca la familia entera. Con un código de autorización pasa lo mismo.
package oauthsrv

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Prefijos reconocibles por los escáneres de secretos.
const (
	PrefixAccess  = "jh_oat_" // token de acceso
	PrefixRefresh = "jh_ort_" // token de refresco
	PrefixCode    = "jh_oac_" // código de autorización
	PrefixSecret  = "jh_ocs_" // secreto de cliente
	PrefixClient  = "jhc_"    // identificador de cliente (público)

	secretLen = 40
)

// Vigencias.
const (
	AccessTTL    = time.Hour
	RefreshTTL   = 30 * 24 * time.Hour
	RefreshMax   = 365 * 24 * time.Hour // una autorización no se renueva sola para siempre: pasado este tiempo hay que consentir otra vez
	CodeTTL      = 60 * time.Second
	maxGrantsApp = 25 // autorizaciones vivas de una persona para una misma aplicación
	maxAppsOwner = 20 // aplicaciones de una persona o de una organización
)

// Límites del registro dinámico (RFC 7591) cuando se abre: ver docs/CUENTAS-Y-PERMISOS.md «OAuth 2.1 y MCP».
const (
	defaultDynamicMax     = 1000 // clientes dinámicos vivos en toda la instalación
	defaultDynamicPerHour = 10   // registros por IP y hora
)

// Service es el servidor OAuth.
type Service struct {
	// Issuer es el origen público de jighub (JIGHUB_BASE_URL) sin barra final.
	Issuer string
	// Allow limita las peticiones por IP a los endpoints /oauth/*; nil no limita. Al negar dice qué tope es (over) y cuánto falta.
	Allow func(ip string) (over string, retry time.Duration, ok bool)
	// Granted apunta una concesión buena de esa cuenta: no cuenta contra la dirección. nil: no hace nada.
	Granted func(ctx context.Context, ip, account string)
	// DynamicForced es JIGHUB_OAUTH_DYNAMIC_REGISTRATION; nil deja la decisión al interruptor de /admin (ver
	// DynamicRegistrationOpen).
	DynamicForced  *bool
	DynamicMax     int
	DynamicPerHour int
	// Devices es el emisor hacia jigd, para el flujo de dispositivo (dispositivo.go); Runners, el registro de runners.
	Devices *tokens.Exchanger
	Runners *runners.Service
	// Space, si está, es el tope de espacio: los logos cuentan en el del dueño de la aplicación.
	Space Space

	pool  *pgxpool.Pool
	q     *store.Queries
	az    *authz.Authorizer
	au    *audit.Recorder
	now   func() time.Time
	fails *failLimiter
	// idleTold son las sesiones de runner a las que ya se les dijo que no les queda ningún proyecto (dispositivo.go).
	idleTold sync.Map
}

// New crea el servicio. issuer es JIGHUB_BASE_URL.
func New(pool *pgxpool.Pool, az *authz.Authorizer, issuer string) *Service {
	q := store.New(db.Joined{Pool: pool})
	return &Service{
		Issuer: strings.TrimRight(issuer, "/"), DynamicMax: defaultDynamicMax, DynamicPerHour: defaultDynamicPerHour,
		pool: pool, q: q, az: az, au: audit.New(q), now: time.Now, fails: newFailLimiter(10, 5*time.Minute),
	}
}

// DynamicRegistrationOpen dice si cualquiera puede registrar un cliente sin cuenta (RFC 7591). Cerrado salvo que la
// administración lo abra, con la variable de entorno o con el interruptor de /admin; la variable manda. Ante un fallo de la
// base, cerrado.
func (s *Service) DynamicRegistrationOpen(ctx context.Context) bool {
	if s.DynamicForced != nil {
		return *s.DynamicForced
	}
	v, err := s.q.GetInstanceSetting(ctx, accounts.SettingOAuthRegistration)
	return err == nil && v == "true"
}

// PruneUnusedClients borra los clientes registrados solos que nadie autorizó en 30 días.
func (s *Service) PruneUnusedClients(ctx context.Context) error {
	return s.q.PruneDynamicOAuthApps(ctx)
}

// APIResource es el identificador del recurso protegido (RFC 8707, RFC 9728): la API pública de jighub.
func (s *Service) APIResource() string { return s.Issuer + "/api/v1" }

// MCPResource es el identificador del servidor MCP: otro recurso, con sus propios metadatos y sus propios tokens.
func (s *Service) MCPResource() string { return s.Issuer + "/mcp" }

// audienceOf traduce el recurso guardado en una autorización; vacío es la API.
func (s *Service) audienceOf(resource string) string {
	if resource == s.MCPResource() {
		return tokens.AudienceMCP
	}
	return tokens.AudienceAPI
}

func (s *Service) ts(d time.Duration) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: s.now().Add(d), Valid: true}
}

// ---- errores de los endpoints (RFC 6749 §5.2) ----

// Error es la respuesta de error de un endpoint OAuth.
type Error struct {
	Status int
	Code   string
	Desc   string
	// Retry, en un tope por tiempo: cuánto falta para que vuelva a caber (Retry-After).
	Retry time.Duration
	// commit: el fallo deja cambios que hay que guardar (un runner que jig revocó queda revocado también aquí).
	commit bool
}

func (e *Error) Error() string { return e.Code + ": " + e.Desc }

func oerr(status int, code, desc string) *Error {
	return &Error{Status: status, Code: code, Desc: desc}
}

func serverErr() *Error {
	return oerr(http.StatusInternalServerError, "server_error", "no se pudo completar la operación") // idioma: no
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, e *Error) {
	tope.SetRetryAfter(w.Header(), e.Retry)
	if e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="jighub-oauth", charset="UTF-8"`)
	}
	writeJSON(w, e.Status, map[string]string{"error": e.Code, "error_description": e.Desc})
}

func clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}

// ---- límite de intentos fallidos por cliente ----

// failLimiter cuenta los fallos de autenticación de cada cliente en una ventana; pasado el tope, el cliente espera.
type failLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newFailLimiter(max int, window time.Duration) *failLimiter {
	return &failLimiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *failLimiter) prune(key string, now time.Time) []time.Time {
	cut := now.Add(-l.window)
	hs := l.hits[key]
	i := 0
	for i < len(hs) && hs[i].Before(cut) {
		i++
	}
	hs = hs[i:]
	if len(hs) == 0 {
		delete(l.hits, key)
		return nil
	}
	l.hits[key] = hs
	return hs
}

// blocked dice si la clave ya llegó al tope.
func (l *failLimiter) blocked(key string, now time.Time) bool { return l.wait(key, now) > 0 }

// wait es cuánto falta para que la clave deje de estar en el tope; 0 si no lo está.
func (l *failLimiter) wait(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	hs := l.prune(key, now)
	if len(hs) < l.max {
		return 0
	}
	// Cabe cuando salga de la ventana el más viejo de los que sobran.
	return max(hs[len(hs)-l.max].Add(l.window).Sub(now), time.Second)
}

func (l *failLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 10000 { // un atacante que prueba miles de identificadores no llena la memoria
		l.hits = map[string][]time.Time{}
	}
	l.hits[key] = append(l.prune(key, now), now)
}

// ---- ayudas ----

func uuidsOrNil(ids []uuid.UUID) []uuid.UUID {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

func orgSet(ids []uuid.UUID) map[uuid.UUID]bool {
	if len(ids) == 0 {
		return nil
	}
	m := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func pgTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
