// Package live es la capa en vivo de jighub: observa jigd, convierte lo que cambia en eventos (notify) y avisa a la web.
//
// El Watcher sigue el diario de eventos de jig (P4.1: por red un solo flujo SSE de todos los proyectos, por el socket `events` con
// long-poll) y, con cada aviso, vuelve a leer solo la parte que cambió para publicarla (lecturas.go); mientras el diario no
// responde, sondea lo que alguien mira. El resto de jighub no lo sabe: consume el Bus, que entrega señales con un cursor (el `id`
// de la tabla `events` de jighub).
package live

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Signal avisa que algo cambió en un proyecto. Cursor es el id del evento durable (0 si es solo un cambio de estado, que se
// lee de nuevo con la franja y no se repite al reconectar).
type Signal struct {
	Project uuid.UUID
	Cursor  int64
	Kind    string // estado | FoldersOnly | land | incidente | reversion | aprobacion | reparo | mencion ...
	Tx      uint64
}

// FoldersOnly es la señal de estado de cuando solo cambiaron las carpetas de los agentes (una foto, quién trabaja). Con
// muchos agentes llega cada pocos segundos: solo le importa a las pantallas de un proyecto que los enseñan.
const FoldersOnly = "carpetas"

// Bus reparte señales a los suscriptores de cada proyecto. Es en memoria: un reinicio los reconecta y recuperan lo perdido
// con el cursor (la tabla `events`).
type Bus struct {
	// Before, si está, se llama con cada señal antes de entregarla: la web olvida ahí lo que tiene guardado del proyecto, para que
	// la página que pide el fragmento al recibir la señal no lea un dato de hace menos de 3 s. Se fija antes de usar el Bus.
	Before func(Signal)

	mu    sync.Mutex
	subs  map[uuid.UUID]map[chan Signal]struct{}
	watch func(project uuid.UUID) // quién se entera de que alguien empezó a mirar un proyecto
	n     atomic.Int64
}

// NewBus crea un Bus vacío.
func NewBus() *Bus { return &Bus{subs: map[uuid.UUID]map[chan Signal]struct{}{}} }

// Subscribe devuelve un canal de señales del proyecto y la función que lo cierra. El canal tiene un colchón pequeño: un
// lector lento pierde señales de estado (que se vuelven a pedir completas), no bloquea a los demás.
func (b *Bus) Subscribe(project uuid.UUID) (<-chan Signal, func()) {
	ch := make(chan Signal, 16)
	b.mu.Lock()
	first := len(b.subs[project]) == 0
	if b.subs[project] == nil {
		b.subs[project] = map[chan Signal]struct{}{}
	}
	b.subs[project][ch] = struct{}{}
	watch := b.watch
	b.mu.Unlock()
	b.n.Add(1)
	if first && watch != nil {
		watch(project)
	}
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[project][ch]; ok {
			delete(b.subs[project], ch)
			b.n.Add(-1)
		}
		b.mu.Unlock()
	}
}

// watchWith fija a quién se avisa cuando un proyecto pasa a tener quien lo mire.
func (b *Bus) watchWith(fn func(project uuid.UUID)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.watch = fn
}

// Watching dice si alguien escucha ese proyecto.
func (b *Bus) Watching(project uuid.UUID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs[project]) > 0
}

// Send entrega una señal a los suscriptores del proyecto sin bloquear.
func (b *Bus) Send(s Signal) {
	if b.Before != nil {
		b.Before(s)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[s.Project] {
		select {
		case ch <- s:
		default:
		}
	}
}

// Emit hace de notify.Sink: cada evento durable nuevo sale como señal con su cursor. Una clave filtrada no sale: la señal la
// vería cualquiera que mire el proyecto.
func (b *Bus) Emit(_ context.Context, ev store.Event) {
	if ev.ProjectID == nil || ev.Kind == string(notify.KindLeak) {
		return
	}
	var tx uint64
	if ev.Tx != nil {
		tx = uint64(*ev.Tx)
	}
	b.Send(Signal{Project: *ev.ProjectID, Cursor: ev.ID, Kind: ev.Kind, Tx: tx})
}
