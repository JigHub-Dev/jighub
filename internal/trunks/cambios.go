package trunks

import (
	"context"

	"jighub/internal/store"
)

// Los avisos de lo que cambia en troncos y marcadores: solo lo que pasa por jighub (web, API, MCP y `jh`). Lo que se haga
// con `jig` directamente no emite nada, y los troncos cortos de las propuestas tampoco (tienen sus `proposal.*`).
const (
	TrunkCreated  = "trunk.created"
	TrunkClosed   = "trunk.closed"
	MarkerCreated = "marker.created"
	MarkerMoved   = "marker.moved"
	MarkerDeleted = "marker.deleted"
)

// Change es un tronco creado o cerrado, o un marcador creado, movido o borrado.
type Change struct {
	Type      string // TrunkCreated…
	Name      string // del tronco o del marcador
	Trunk     string // tronco del marcador ("" es `principal`)
	Kind      string // fixed o moving, al crear un marcador
	Tx        uint64 // a dónde apunta el marcador, contado en Trunk
	Origin    string // de dónde nace un tronco ("" es la punta de `principal`)
	GraftedTo string // dónde terminó el trabajo de un tronco cerrado
	Reason    string // el motivo escrito (marcador o cierre)
}

type quietKey struct{}

// Quiet es ctx para poner marcadores de algo que ya existía en otro sitio (una importación): no se anuncian a nadie.
func Quiet(ctx context.Context) context.Context { return context.WithValue(ctx, quietKey{}, true) }

func (s *Service) changed(ctx context.Context, p store.Project, who Actor, c Change) {
	if s.OnChange != nil && ctx.Value(quietKey{}) == nil {
		s.OnChange(ctx, p, who.Name, c)
	}
}
