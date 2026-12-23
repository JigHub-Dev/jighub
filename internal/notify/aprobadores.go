package notify

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Approvers son las personas a quienes llega un aviso sin destinatarios que la política dirige a quienes aprueban.
func (h *Hub) Approvers(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return h.dir.Approvers(ctx, p)
}
