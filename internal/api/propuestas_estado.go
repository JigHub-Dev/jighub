package api

// Cómo va cada propuesta, sin abrirlas una a una: en las listas, la revisión y la última comprobación (las marcas de la web);
// en el detalle, las versiones que se han subido con su nota.

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// propReviewWords son las marcas de revisión de la web (proposals.ReviewMarks) como las dice la API.
var propReviewWords = map[string]string{
	proposals.VerdictChanges:  "request_changes",
	proposals.VerdictApprove:  "approve",
	proposals.MarkApprovedOld: "approve_outdated",
	proposals.MarkAgentOnly:   "agent_only",
}

var propCheckWords = map[proposals.ListMark]string{
	proposals.MarkClash:   "conflict",
	proposals.MarkRed:     "failed",
	proposals.MarkPending: "pending",
	proposals.MarkGreen:   "passed",
}

// propMarks pone en las vistas de una lista, todas de p, cómo va cada propuesta abierta. Lo que quien llama no ve no entra en
// views. Si las marcas no se pueden leer, la lista sale sin ellas.
func (a *API) propMarks(ctx context.Context, p store.Project, items []proposals.Proposal, views map[uuid.UUID]*propJSON) {
	if len(items) == 0 {
		return
	}
	review, err := a.prop.Props.ReviewMarks(ctx, p, items)
	if err != nil {
		slog.Warn("API: marcas de revisión de una lista", "proyecto", p.Slug, "error", err)
	}
	checks, err := a.prop.Props.ListMarks(ctx, p, items)
	if err != nil {
		slog.Warn("API: comprobaciones de una lista", "proyecto", p.Slug, "error", err)
	}
	for _, it := range items {
		if v := views[it.ID]; v != nil {
			v.Review, v.Check = propReviewWords[review[it.ID]], propCheckWords[checks[it.ID]]
		}
	}
}

// maxPropVersions son las versiones que trae el detalle, las últimas.
const maxPropVersions = 30

type propVersionJSON struct {
	Version   int       `json:"version"`
	BaseTx    uint64    `json:"base_tx"`
	By        string    `json:"by"`
	Note      string    `json:"note,omitempty"`
	Files     int       `json:"files"`
	Added     int       `json:"added"`
	Removed   int       `json:"removed"`
	CreatedAt time.Time `json:"created_at"`
}

// propVersions son las versiones subidas, de la más vieja a la actual; nil si no se pueden leer (el campo no va).
func (a *API) propVersions(ctx context.Context, pr proposals.Proposal) []propVersionJSON {
	list, err := a.prop.Props.Revisions(ctx, pr)
	if err != nil {
		slog.Warn("API: versiones de una propuesta", "propuesta", pr.Number, "error", err)
		return nil
	}
	list = list[max(len(list)-maxPropVersions, 0):]
	out := make([]propVersionJSON, 0, len(list))
	for _, v := range list {
		out = append(out, propVersionJSON{Version: v.Rev, BaseTx: v.BaseTx, By: v.By, Note: v.Note, Files: v.Files, Added: v.Added, Removed: v.Removed, CreatedAt: v.At})
	}
	return out
}
