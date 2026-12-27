// Rechazos agrupados. Un rechazo lo provoca quien quiera, cuantas veces quiera, y la auditoría no se borra: no puede haber una
// línea por intento. Por ventana de tiempo, y por acción, tipo de recurso, dirección, cuenta y organización, se escriben
// enseguida los primeros rechazos distintos; los demás se cuentan y al cerrar la ventana dejan una línea de resumen que dice
// cuántos, desde y hasta cuándo, y nombra los distintos que se quedaron sin línea: detrás de rechazos de relleno no se pierde
// sobre qué fue el intento.
//
// Lo que sale bien (entradas, cambios de permisos) no pasa por aquí. La cuenta va en memoria, de cada proceso: nadie espera a
// la base para sumar, y si el proceso se cae se pierde solo el resumen de la ventana en curso.

package audit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const (
	groupWindow = 10 * time.Minute
	// groupDistinct es cuántos rechazos distintos de un grupo tienen su propia línea en una ventana.
	groupDistinct = 20
	// maxGroups es cuántos grupos se llevan a la vez; pasados, las direcciones y cuentas nuevas se juntan en uno por acción.
	maxGroups = 4096
	// groupNamed es cuántos rechazos distintos sin línea propia nombra el resumen, y namedBytes lo que guarda de cada texto.
	groupNamed = 50
	namedBytes = 200
	// severalOrigins es la dirección del grupo que junta lo que ya no cabe.
	severalOrigins = "varias"
)

// cadaUno son los rechazos que siempre se anotan: cada uno es un código o una confirmación que se llegó a comparar, y la
// cuenta ya los limita.
var cadaUno = map[string]bool{TOTPFailed: true, ConfirmFailed: true}

type groupKey struct {
	q                    store.Querier
	action, kind, origin string
	actor, org, token    uuid.UUID
}

type group struct {
	ctx         context.Context // solo la organización con la que RLS deja escribir: nada más de la petición se retiene
	first       Event           // quién, desde dónde y sobre qué organización, sin detalle
	start, last time.Time
	seen        map[[sha256.Size]byte]bool // los que ya tienen línea
	named       map[[sha256.Size]byte]bool // los que el resumen nombra
	list        []any
	suppressed  int
	unnamed     int  // repeticiones de algo sin línea que ya no cupo en el resumen
	mixed       bool // los sumados no son todos sobre el recurso del primero
}

type summary struct {
	ctx context.Context
	q   store.Querier
	e   Event
}

type grouper struct {
	mu     sync.Mutex
	groups map[groupKey]*group
	ticker sync.Once
}

var rejections = &grouper{groups: map[groupKey]*group{}}

func keyOf(q store.Querier, e Event) groupKey {
	k := groupKey{q: q, action: e.Action, kind: e.ResourceKind, origin: clip(tope.OriginKey(e.IP)), actor: e.ActorID}
	if e.OrgID != nil {
		k.org = *e.OrgID
	}
	if e.TokenID != nil {
		k.token = *e.TokenID
	}
	return k
}

// overflow es el grupo que junta, por acción y organización, lo que ya no cabe.
func (k groupKey) overflow() groupKey {
	k.origin, k.actor, k.token = severalOrigins, uuid.Nil, uuid.Nil
	return k
}

// signature distingue un rechazo de otro dentro de un grupo. En el que junta varios, quién y desde dónde también cuentan.
func signature(k groupKey, e Event) [sha256.Size]byte {
	d, _ := json.Marshal(clipValue(e.Detail))
	from := ""
	if k.origin == severalOrigins {
		from = tope.OriginKey(e.IP) + "\x00" + e.ActorID.String() + "\x00"
	}
	return sha256.Sum256(append([]byte(from+clip(e.ResourceID)+"\x00"), d...))
}

// detached deja de ctx solo lo que hace falta para escribir más tarde: qué organizaciones ve.
func detached(ctx context.Context) context.Context {
	switch s := rls.From(ctx); {
	case s.Maintenance:
		return rls.Maintenance(context.Background(), s.Why)
	case s.None():
		return context.Background()
	default:
		return rls.WithOrgs(context.Background(), s.Orgs()...)
	}
}

// admit dice si e lleva su propia línea. Si no, queda contado. Devuelve además el resumen de la ventana que este rechazo cerró.
func (g *grouper) admit(ctx context.Context, q store.Querier, e Event, now time.Time) (write bool, closed *summary) {
	k := keyOf(q, e)
	g.mu.Lock()
	defer g.mu.Unlock()
	gr := g.groups[k]
	if gr == nil && len(g.groups) >= maxGroups {
		k = k.overflow()
		gr = g.groups[k]
	}
	sig := signature(k, e)
	if gr != nil && now.Sub(gr.start) >= groupWindow {
		closed, gr = gr.summary(k.q), nil
	}
	if gr == nil {
		first := e
		first.Detail, first.ResourceID, first.IP = nil, clip(e.ResourceID), clip(e.IP)
		if k.origin == severalOrigins {
			first.IP, first.ActorID, first.OnBehalfOf, first.TokenID = severalOrigins, uuid.Nil, nil, nil
		}
		gr = &group{ctx: detached(ctx), first: first, start: now, seen: map[[sha256.Size]byte]bool{}, named: map[[sha256.Size]byte]bool{}}
		g.groups[k] = gr
	}
	if !gr.seen[sig] && len(gr.seen) < groupDistinct {
		gr.seen[sig] = true
		return true, closed
	}
	gr.suppressed++
	gr.last = now
	gr.mixed = gr.mixed || clip(e.ResourceID) != gr.first.ResourceID
	switch {
	case gr.seen[sig] || gr.named[sig]:
	case len(gr.named) < groupNamed:
		gr.named[sig] = true
		gr.list = append(gr.list, name(k, e))
	default:
		gr.unnamed++
	}
	return false, closed
}

// name es lo que el resumen guarda de un rechazo sin línea propia.
func name(k groupKey, e Event) map[string]any {
	short := func(s string) string {
		if len(s) <= namedBytes {
			return s
		}
		return strings.ToValidUTF8(s[:namedBytes], "") + "…"
	}
	d, _ := json.Marshal(e.Detail)
	out := map[string]any{"recurso": short(e.ResourceID), "detalle": short(string(d))}
	if k.origin == severalOrigins {
		out["dirección"] = short(e.IP) // idioma: no
		if e.ActorID != uuid.Nil {
			out["cuenta"] = e.ActorID.String()
		}
	}
	return out
}

// forget deshace admit de una línea que no se pudo escribir: el siguiente rechazo igual lo vuelve a intentar.
func (g *grouper) forget(q store.Querier, e Event) {
	k := keyOf(q, e)
	g.mu.Lock()
	defer g.mu.Unlock()
	gr := g.groups[k]
	if gr == nil {
		k = k.overflow()
		gr = g.groups[k]
	}
	if gr != nil {
		delete(gr.seen, signature(k, e))
	}
}

// summary es la línea que cierra la ventana; nil si no hubo repeticiones.
func (gr *group) summary(q store.Querier) *summary {
	if gr.suppressed == 0 {
		return nil
	}
	e := gr.first
	if gr.mixed {
		e.ResourceID = ""
	}
	e.Detail = map[string]any{"repetidos": gr.suppressed, "desde": gr.start.UTC().Format(time.RFC3339),
		"hasta": gr.last.UTC().Format(time.RFC3339), "ventana_minutos": int(groupWindow / time.Minute)}
	if len(gr.list) > 0 {
		e.Detail["sin_linea"] = gr.list
	}
	if gr.unnamed > 0 {
		e.Detail["sin_nombrar"] = gr.unnamed
	}
	return &summary{ctx: gr.ctx, q: q, e: e}
}

// drain saca las ventanas vencidas; con all, todas.
func (g *grouper) drain(now time.Time, all bool) []*summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []*summary
	for k, gr := range g.groups {
		if !all && now.Sub(gr.start) < groupWindow {
			continue
		}
		if s := gr.summary(k.q); s != nil {
			out = append(out, s)
		}
		delete(g.groups, k)
	}
	return out
}

func (s *summary) write() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, writeWait)
	defer cancel()
	if err := Write(ctx, s.q, s.e); err != nil {
		slog.Error("auditoría: no se pudo registrar el resumen de rechazos", "acción", s.e.Action, "repetidos", s.e.Detail["repetidos"],
			"dirección", s.e.IP, "error", err) // idioma: no
	}
}

// start arranca, con el primer rechazo, el barrido que escribe los resúmenes de las ventanas vencidas.
func (g *grouper) start() {
	g.ticker.Do(func() {
		go func() {
			for now := range time.Tick(time.Minute) {
				for _, s := range g.drain(now, false) {
					s.write()
				}
			}
		}()
	})
}

// Flush escribe lo que quede contado sin anotar. Se llama al apagar, ya sin peticiones.
func Flush(ctx context.Context) {
	for _, s := range rejections.drain(time.Now(), true) {
		if ctx.Err() != nil {
			return
		}
		s.write()
	}
}
