package obs

import (
	"fmt"
	"io"
	"sync/atomic"
)

// Valores de la etiqueta `limiter` de jighub_rate_limited_total. Lista cerrada: cada uno es un punto del código que responde 429.
const (
	LimiterGlobal      = "global"       // límite de uso por IP de toda la web (internal/web/seguridad.go)
	LimiterCeremonias  = "ceremonias"   // intentos por IP de las ceremonias de acceso, recuperación, SSO y ajustes
	LimiterCodigos     = "codigos"      // intentos por IP de los formularios que prueban códigos de dos pasos
	LimiterBloqueo     = "bloqueo"      // cuenta bloqueada tras fallar el segundo factor
	LimiterToken       = "token"        // intercambio de tokens (/oauth/token), por IP
	LimiterAPI         = "api"          // límite por minuto de la API, por token o por IP
	LimiterCuotaIssues = "cuota_issues" // topes de issues nuevos por cuenta (accounts.TextLimit)
	LimiterEdicion     = "edicion"      // guardados seguidos del editor web
	LimiterDescargas   = "descargas"    // descargas simultáneas por proyecto
	LimiterReportes    = "reportes"     // reportes sin cuenta por IP (/reportar)
	LimiterCSV         = "csv"          // descargas en CSV de issues, por persona
	LimiterCodigo      = "codigo"       // consultas pesadas de código a la vez, por cuenta y en total (internal/sobrecarga)
)

var limiterNames = []string{LimiterGlobal, LimiterCeremonias, LimiterCodigos, LimiterBloqueo, LimiterToken, LimiterAPI, LimiterCuotaIssues, LimiterEdicion, LimiterDescargas, LimiterReportes, LimiterCSV, LimiterCodigo}

// RateLimited cuenta las respuestas 429 por límite de uso, por limitador. Es la cifra exacta: jighub_http_requests_total{code="4xx"}
// mezcla los 429 con todos los demás 4xx.
var RateLimited = NewCounterVec("jighub_rate_limited_total", "Respuestas 429 por límite de uso, por limitador.", "limiter") // idioma: no: métricas

// BodyTooLarge cuenta las respuestas 413 por cuerpo de petición mayor que el tope.
var BodyTooLarge = &Counter{name: "jighub_body_too_large_total", help: "Respuestas 413 por cuerpo de petición mayor que el tope."} // idioma: no: métricas

func init() {
	for _, l := range limiterNames {
		RateLimited.Init(l) // las series nacen en 0: rate() e increase() ven el primer rechazo
	}
	Default.Register(RateLimited)
	Default.Register(BodyTooLarge)
	Default.Register(HeavyTimeouts)
	Default.Register(HeavyShared)
}

// HeavyTimeouts cuenta las consultas pesadas de código que pasaron su plazo, y HeavyShared las que se contestaron con la
// respuesta de otra idéntica en marcha (internal/sobrecarga).
var (
	HeavyTimeouts = &Counter{name: "jighub_code_query_timeouts_total", help: "Consultas pesadas de código cortadas por su plazo."}                       // idioma: no: métricas
	HeavyShared   = &Counter{name: "jighub_code_query_shared_total", help: "Consultas pesadas de código contestadas con la respuesta de otra idéntica."} // idioma: no: métricas
)

// CountRateLimited anota un 429 del limitador dado (una de las constantes Limiter…).
func CountRateLimited(limiter string) { RateLimited.Inc(limiter) }

// CountBodyTooLarge anota un 413 por cuerpo demasiado grande.
func CountBodyTooLarge() { BodyTooLarge.Inc() }

// Counter es un contador sin etiquetas.
type Counter struct {
	name, help string
	n          atomic.Uint64
}

// Inc suma uno.
func (c *Counter) Inc() { c.n.Add(1) }

// Value devuelve la cuenta actual.
func (c *Counter) Value() uint64 { return c.n.Load() }

// WriteMetrics implementa Collector.
func (c *Counter) WriteMetrics(w io.Writer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", c.name, c.help, c.name, c.name, c.n.Load())
}
