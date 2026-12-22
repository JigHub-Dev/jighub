package api

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Tools son los servicios que necesitan las rutas de código, tronco, lands, enjambre y webhooks. Se conectan con SetTools porque
// nacen después que la API.
type Tools struct {
	JD       *jigd.Client
	Conv     *conv.Service
	Labels   *labels.Service
	Reviews  *review.Service
	Webhooks *webhooks.Service
	// OnApproval, si no es nil, se llama al decidir una aprobación por la API (la web cierra los avisos).
	OnApproval func(ctx context.Context, p store.Project, id string)
	// OnRevert, si no es nil, se llama al revertir @tx por la API (la web olvida lo que tenía guardado del proyecto).
	OnRevert func(p store.Project, tx uint64)
}
