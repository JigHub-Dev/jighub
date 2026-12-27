// Package obs reúne lo mínimo de operación: registro en JSON y métricas en formato de texto de Prometheus, sin dependencias.
package obs

import (
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// NewLogger crea el registro: format "json" (una línea JSON por evento, lo que esperan Loki y los recolectores) o "text".
func NewLogger(format string, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if strings.EqualFold(format, "json") {
		return slog.New(ctxHandler{slog.NewJSONHandler(w, opts)})
	}
	return slog.New(ctxHandler{slog.NewTextHandler(w, opts)})
}

// LogFormat lee JIGHUB_LOG_FORMAT (por defecto text; la imagen de contenedor lo fija en json).
func LogFormat() string {
	if v := strings.TrimSpace(os.Getenv("JIGHUB_LOG_FORMAT")); v != "" {
		return v
	}
	return "text"
}

var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Registry cuenta peticiones HTTP. Las etiquetas son solo método y clase de código (2xx, 3xx…): sin rutas, para no explotar la cardinalidad.
type Registry struct {
	start    time.Time
	inflight atomic.Int64

	mu    sync.Mutex
	reqs  map[[2]string]uint64
	hist  []uint64 // acumulados por cubeta; el último es +Inf
	sum   float64
	count uint64

	collectors []Collector // ver Register (extra.go)
}

// NewRegistry crea un registro vacío.
func NewRegistry() *Registry {
	return &Registry{start: time.Now(), reqs: map[[2]string]uint64{}, hist: make([]uint64, len(buckets)+1)}
}

// Default es el registro del proceso.
var Default = NewRegistry()

// Method reduce el método de una petición a una constante: los conocidos, u "otro". Lo elige quien hace la petición y
// puede ser cualquier cosa de cualquier longitud; lo que se guarde o se registre sale de aquí, nunca de la petición (la
// cadena de r.Method retiene la línea de petición entera).
func Method(m string) string {
	switch m {
	case http.MethodGet:
		return http.MethodGet
	case http.MethodHead:
		return http.MethodHead
	case http.MethodPost:
		return http.MethodPost
	case http.MethodPut:
		return http.MethodPut
	case http.MethodPatch:
		return http.MethodPatch
	case http.MethodDelete:
		return http.MethodDelete
	case http.MethodOptions:
		return http.MethodOptions
	}
	return "otro"
}

// Observe anota una petición terminada.
func (r *Registry) Observe(method string, code int, d time.Duration) {
	method = Method(method)
	class := fmt.Sprintf("%dxx", code/100)
	sec := d.Seconds()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs[[2]string{method, class}]++
	r.sum += sec
	r.count++
	for i, b := range buckets {
		if sec <= b {
			r.hist[i]++
		}
	}
	r.hist[len(buckets)]++
}

// ObserveStream anota una petición de flujo largo (SSE): cuenta en jighub_http_requests_total pero no en el histograma de duración,
// porque durar minutos es su función y falsearía los percentiles.
func (r *Registry) ObserveStream(method string, code int) {
	method = Method(method)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs[[2]string{method, fmt.Sprintf("%dxx", code/100)}]++
}

// InFlight sube o baja el contador de peticiones en curso.
func (r *Registry) InFlight(delta int64) { r.inflight.Add(delta) }

// Gauge es una medida puntual que se añade a la salida.
type Gauge struct {
	Name, Help string
	Value      float64
}

// Write escribe las métricas en el formato de texto de Prometheus.
func (r *Registry) Write(w io.Writer, version string, extra []Gauge) {
	fmt.Fprintf(w, "# HELP jighub_build_info Versión del binario.\n# TYPE jighub_build_info gauge\njighub_build_info{version=%q} 1\n", version)                                 // idioma: no: métricas
	fmt.Fprintf(w, "# HELP jighub_uptime_seconds Segundos desde el arranque.\n# TYPE jighub_uptime_seconds gauge\njighub_uptime_seconds %.0f\n", time.Since(r.start).Seconds()) // idioma: no: métricas
	fmt.Fprintf(w, "# HELP jighub_http_in_flight Peticiones en curso.\n# TYPE jighub_http_in_flight gauge\njighub_http_in_flight %d\n", r.inflight.Load())                      // idioma: no: métricas

	r.mu.Lock()
	keys := make([][2]string, 0, len(r.reqs))
	for k := range r.reqs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	fmt.Fprint(w, "# HELP jighub_http_requests_total Peticiones HTTP atendidas.\n# TYPE jighub_http_requests_total counter\n")
	for _, k := range keys {
		fmt.Fprintf(w, "jighub_http_requests_total{method=%q,code=%q} %d\n", k[0], k[1], r.reqs[k])
	}
	fmt.Fprint(w, "# HELP jighub_http_request_duration_seconds Duración de las peticiones.\n# TYPE jighub_http_request_duration_seconds histogram\n") // idioma: no: métricas
	for i, b := range buckets {
		fmt.Fprintf(w, "jighub_http_request_duration_seconds_bucket{le=\"%g\"} %d\n", b, r.hist[i]) // idioma: no: métricas
	}
	fmt.Fprintf(w, "jighub_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", r.hist[len(buckets)]) // idioma: no: métricas
	fmt.Fprintf(w, "jighub_http_request_duration_seconds_sum %g\njighub_http_request_duration_seconds_count %d\n", r.sum, r.count)
	r.mu.Unlock()

	for _, g := range extra {
		v := g.Value
		if math.IsNaN(v) {
			continue
		}
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %g\n", g.Name, g.Help, g.Name, g.Name, v)
	}
	r.writeCollectors(w)
}

// MetricsAllowed decide quién puede leer /metrics. Con token configurado exige `Authorization: Bearer <token>`.
// Sin token solo responde a quien llega directo desde una red privada o de bucle, sin cabeceras de proxy
// (así un proxy público no las publica por accidente).
func MetricsAllowed(r *http.Request, token string) bool {
	if token != "" {
		return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) == token
	}
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Real-Ip") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}
