package api

// La salud de cada webhook en la lista: cómo fue su última entrega (la prueba cuenta). Va solo en la lista, no en el GET
// de uno: ese da el ETag con el que se escribe con If-Match, y cambiaría con cada entrega.

import (
	"context"
	"slices"
	"time"

	"jighub/internal/authz"
	"jighub/internal/webhooks"
)

type lastDeliveryJSON struct {
	ID         string    `json:"id"`
	Event      string    `json:"event"`
	State      string    `json:"state"` // pending | delivered | failed
	StatusCode int       `json:"status_code,omitempty"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// lastDelivery es nil si no hay ninguna que quien pregunta pueda leer. Las de un webhook con eventos de seguridad del código
// piden project.land, como en su historial (hookEvents).
func (a *API) lastDelivery(ctx context.Context, c caller, at hookAt, h webhooks.Hook) (*lastDeliveryJSON, error) {
	if slices.ContainsFunc(h.Events, webhooks.NeedsLand) {
		if at.proj != nil && !a.can(ctx, c, authz.ProjectLand, *at.proj) || at.proj == nil && !c.actor.Token.AllowsOrg(authz.ProjectLand, at.org.ID) {
			return nil, nil
		}
	}
	list, _, err := a.t.Webhooks.Deliveries(ctx, h.ID, webhooks.Cursor{}, 1)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	d := list[0]
	return &lastDeliveryJSON{ID: d.ID.String(), Event: d.EventType, State: d.State, StatusCode: d.StatusCode, Error: d.Error, CreatedAt: d.CreatedAt}, nil
}
