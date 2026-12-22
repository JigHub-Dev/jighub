package obs

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Collector escribe metrics propias en el formato de texto de Prometheus. Se registra con Registry.Register.
type Collector interface{ WriteMetrics(w io.Writer) }

// Register añade un colector que Write invoca después de las métricas fijas.
func (r *Registry) Register(c Collector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.collectors = append(r.collectors, c)
}

func (r *Registry) writeCollectors(w io.Writer) {
	r.mu.Lock()
	cs := append([]Collector(nil), r.collectors...)
	r.mu.Unlock()
	for _, c := range cs {
		c.WriteMetrics(w)
	}
}

// maxSeries limita las series de una métrica con etiquetas: pasado el tope, los valores nuevos se agrupan en «otro».
// Es un freno contra una etiqueta que sin querer tome valores sin límite.
const maxSeries = 200

// LatencyBuckets son las cubetas (segundos) de las llamadas hacia jigd y de las consultas SQL: de 1 ms a 10 s.
var LatencyBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Histogram es un histograma de Prometheus con una etiqueta opcional.
type Histogram struct {
	name, help, label string
	buckets           []float64

	mu     sync.Mutex
	series map[string]*histSeries
}

type histSeries struct {
	counts []uint64 // acumulado por cubeta; el último es +Inf
	sum    float64
}

// NewHistogram crea un histograma. label puede ser "" (sin etiqueta).
func NewHistogram(name, help, label string, buckets []float64) *Histogram {
	return &Histogram{name: name, help: help, label: label, buckets: buckets, series: map[string]*histSeries{}}
}

// Observe anota una duración bajo el valor de etiqueta lv (se ignora si el histograma no tiene etiqueta).
func (h *Histogram) Observe(lv string, d time.Duration) {
	if h.label == "" {
		lv = ""
	}
	sec := d.Seconds()
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.series[lv]
	if s == nil {
		if len(h.series) >= maxSeries {
			lv = "otro"
			s = h.series[lv]
		}
		if s == nil {
			s = &histSeries{counts: make([]uint64, len(h.buckets)+1)}
			h.series[lv] = s
		}
	}
	s.sum += sec
	for i, b := range h.buckets {
		if sec <= b {
			s.counts[i]++
		}
	}
	s.counts[len(h.buckets)]++
}

// WriteMetrics implementa Collector.
func (h *Histogram) WriteMetrics(w io.Writer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", h.name, h.help, h.name)
	keys := make([]string, 0, len(h.series))
	for k := range h.series {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := h.series[k]
		pre, only := "", ""
		if h.label != "" {
			pre = fmt.Sprintf("%s=%s,", h.label, quote(k))
			only = fmt.Sprintf("{%s=%s}", h.label, quote(k))
		}
		for i, b := range h.buckets {
			fmt.Fprintf(w, "%s_bucket{%sle=\"%g\"} %d\n", h.name, pre, b, s.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket{%sle=\"+Inf\"} %d\n", h.name, pre, s.counts[len(h.buckets)])
		fmt.Fprintf(w, "%s_sum%s %g\n%s_count%s %d\n", h.name, only, s.sum, h.name, only, s.counts[len(h.buckets)])
	}
}

// CounterVec es un contador con etiquetas.
type CounterVec struct {
	name, help string
	labels     []string

	mu sync.Mutex
	m  map[string]uint64 // clave: valores unidos con \x00
}

// NewCounterVec crea un contador con los nombres de etiqueta dados.
func NewCounterVec(name, help string, labels ...string) *CounterVec {
	return &CounterVec{name: name, help: help, labels: labels, m: map[string]uint64{}}
}

// Inc suma uno bajo esos valores de etiqueta (uno por nombre, en el mismo orden).
func (c *CounterVec) Inc(values ...string) {
	if len(values) != len(c.labels) {
		return
	}
	k := strings.Join(values, "\x00")
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; !ok && len(c.m) >= maxSeries {
		k = strings.Repeat("otro\x00", len(c.labels)-1) + "otro"
	}
	c.m[k]++
}

// Init crea la serie con esos valores de etiqueta en 0 si aún no existe, para que aparezca en la salida antes del primer Inc.
func (c *CounterVec) Init(values ...string) {
	if len(values) != len(c.labels) {
		return
	}
	k := strings.Join(values, "\x00")
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; !ok {
		c.m[k] = 0
	}
}

// WriteMetrics implementa Collector.
func (c *CounterVec) WriteMetrics(w io.Writer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", c.name, c.help, c.name)
	keys := make([]string, 0, len(c.m))
	for k := range c.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vals := strings.Split(k, "\x00")
		parts := make([]string, len(c.labels))
		for i, l := range c.labels {
			parts[i] = l + "=" + quote(vals[i])
		}
		fmt.Fprintf(w, "%s{%s} %d\n", c.name, strings.Join(parts, ","), c.m[k])
	}
}

// Sample es un valor con sus etiquetas.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// GaugeSet es una medida puntual con etiquetas (una serie por Sample).
type GaugeSet struct {
	Name, Help string
	Samples    []Sample
}

// WriteMetrics implementa Collector.
func (g GaugeSet) WriteMetrics(w io.Writer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", g.Name, g.Help, g.Name)
	for _, s := range g.Samples {
		if len(s.Labels) == 0 {
			fmt.Fprintf(w, "%s %g\n", g.Name, s.Value)
			continue
		}
		names := make([]string, 0, len(s.Labels))
		for k := range s.Labels {
			names = append(names, k)
		}
		sort.Strings(names)
		parts := make([]string, len(names))
		for i, k := range names {
			parts[i] = k + "=" + quote(s.Labels[k])
		}
		fmt.Fprintf(w, "%s{%s} %g\n", g.Name, strings.Join(parts, ","), s.Value)
	}
}

// quote escribe un valor de etiqueta como lo pide Prometheus: comillas, y \\, \" y \n escapados.
func quote(v string) string {
	v = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
	return `"` + v + `"`
}
