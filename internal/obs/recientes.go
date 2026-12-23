package obs

// Avisos y errores recientes del registro, para el informe de soporte. Se guarda solo el texto fijo del mensaje, cuántas
// veces y cuándo fue la última: nunca los atributos, que llevan nombres, rutas y errores.

import (
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Reciente es un mensaje repetido del registro.
type Reciente struct {
	Level   slog.Level
	Message string
	Count   int
	Last    time.Time
}

const (
	maxRecientes   = 100 // mensajes distintos; al pasarse sale el que lleva más sin repetirse
	maxMensajeLog  = 200
	nivelRecientes = slog.LevelWarn
)

type recientes struct {
	mu     sync.Mutex
	vistos map[[2]string]*Reciente
}

var recent = &recientes{}

func (rs *recientes) anota(level slog.Level, message string, when time.Time) {
	if level < nivelRecientes {
		return
	}
	if r := []rune(message); len(r) > maxMensajeLog {
		message = string(r[:maxMensajeLog]) + "…"
	}
	key := [2]string{level.String(), message}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if got := rs.vistos[key]; got != nil {
		got.Count++
		got.Last = when
		return
	}
	if rs.vistos == nil {
		rs.vistos = map[[2]string]*Reciente{}
	}
	if len(rs.vistos) >= maxRecientes {
		var viejo [2]string
		var cuando time.Time
		for k, v := range rs.vistos {
			if cuando.IsZero() || v.Last.Before(cuando) {
				viejo, cuando = k, v.Last
			}
		}
		delete(rs.vistos, viejo)
	}
	rs.vistos[key] = &Reciente{Level: level, Message: message, Count: 1, Last: when}
}

func (rs *recientes) lista() []Reciente {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]Reciente, 0, len(rs.vistos))
	for _, v := range rs.vistos {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b Reciente) int { return b.Last.Compare(a.Last) })
	return out
}

// Recent son los avisos y errores que ha registrado este proceso, el más reciente primero.
func Recent() []Reciente { return recent.lista() }
