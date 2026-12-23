package api

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/auditstream"
	"jighub/internal/codesearch"
	"jighub/internal/conv"
	"jighub/internal/deps"
	"jighub/internal/escritura"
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
	Deps     *deps.Service // dependencias.go
	// SearchDB es la base del índice de texto (busqueda_codigo.go). nil: esa ruta contesta 503.
	SearchDB codesearch.DB
	// Analysis guarda los informes SARIF y de cobertura (analisis.go); AnalysisPerHour, cuántos envíos admite cada proyecto
	// por hora (0: sin tope).
	Analysis        *analysis.Service
	AnalysisPerHour int
	// AuditStreams es el envío continuo de la auditoría.
	AuditStreams *auditstream.Service
	// MentionText da el título y la ruta de una mención de la conversación, con las palabras de «Para mirar»; nil: la lista
	// de avisos no lleva menciones (avisos_menciones.go).
	MentionText func(n store.ListNoticesForUserRow) (title, path string)
	// OnApproval, si no es nil, se llama al decidir una aprobación por la API (la web cierra los avisos).
	OnApproval func(ctx context.Context, p store.Project, id string)
	// OnRevert, si no es nil, se llama al revertir @tx por la API (la web olvida lo que tenía guardado del proyecto).
	OnRevert func(p store.Project, tx uint64)
	// OnGraft, si no es nil, se llama al llevar @tx a otro tronco por la API.
	OnGraft func(p store.Project, tx uint64)
	// Space aparta el espacio de lo que entra con `POST …/commits`; nil: sin cuota.
	Space escritura.Space
	// OnCommit, si no es nil, se llama cuando `POST …/commits` entra como @tx.
	OnCommit func(p store.Project, tx uint64)
	// IndexSymbols, si no es nil, encola lo que falte del índice de símbolos de un @N.
	IndexSymbols func(ctx context.Context, projectID uuid.UUID, tx uint64)
	// IndexText, si no es nil, pide el índice de texto de un proyecto que no lo tiene.
	IndexText func(ctx context.Context, p store.Project)
}
