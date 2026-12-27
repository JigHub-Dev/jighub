package obs

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// GoroutinePanics cuenta los pánicos parados en goroutines sueltas, por sitio.
var GoroutinePanics = NewCounterVec("jighub_goroutine_panics_total", "Pánicos parados en goroutines lanzadas por jighub, por sitio.", "where") // idioma: no: métricas y registro

func init() { Default.Register(GoroutinePanics) }

// Rescue se pone con defer al principio de una goroutine: el recoverer de la petición no la cubre y un pánico en ella tumbaría
// el proceso. Con failed, deja ahí el error para que quien espera el resultado no lo dé por bueno.
func Rescue(where string, failed ...*error) {
	v := recover()
	if v == nil {
		return
	}
	GoroutinePanics.Inc(where)
	slog.Error("pánico en una goroutine", "sitio", where, "error", v, "pila", string(debug.Stack()))
	for _, e := range failed {
		*e = fmt.Errorf("%s: pánico: %v", where, v) // idioma: no: métricas y registro
	}
}
