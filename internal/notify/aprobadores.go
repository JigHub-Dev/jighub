package notify

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Members son las personas del proyecto, para quien arma sus destinatarios con una regla propia.
func (h *Hub) Members(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return h.dir.Members(ctx, p)
}

// Approvers son las personas a quienes llega un aviso sin destinatarios que la política dirige a quienes aprueban.
func (h *Hub) Approvers(ctx context.Context, p store.Project) ([]uuid.UUID, error) {
	return h.dir.Approvers(ctx, p)
}
