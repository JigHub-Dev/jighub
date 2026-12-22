// Package almacen guarda en memoria el historial de operaciones de la calculadora.
package almacen

import (
	"sort"
	"sync"
	"time"
)

// Operacion es una expresión evaluada y su resultado.
type Operacion struct {
	Expresion string
	Resultado float64
	Hora      time.Time
}

// Historial guarda las últimas operaciones, la más reciente primero.
type Historial struct {
	mu     sync.Mutex
	limite int
	items  []Operacion
}

// Nuevo crea un historial que conserva como mucho limite operaciones.
func Nuevo(limite int) *Historial {
	return &Historial{limite: limite}
}

// Agregar anota una operación y descarta las más antiguas si se pasa del límite.
func (h *Historial) Agregar(expr string, resultado float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = append([]Operacion{{expr, resultado, time.Now()}}, h.items...)
	if len(h.items) > h.limite {
		h.items = h.items[:h.limite]
	}
}

// Ultimas devuelve una copia de las operaciones guardadas.
func (h *Historial) Ultimas() []Operacion {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Operacion, len(h.items))
	copy(out, h.items)
	return out
}

// PorResultado devuelve las operaciones ordenadas de menor a mayor resultado.
func (h *Historial) PorResultado() []Operacion {
	out := h.Ultimas()
	sort.Slice(out, func(i, j int) bool { return out[i].Resultado < out[j].Resultado })
	return out
}
