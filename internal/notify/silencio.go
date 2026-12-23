package notify

// Silenciar (COMUNIDAD §8): un agente por su nombre, o una persona y con ella todo lo que responde por su nombre.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// muted dice si user silenció a name o a answers, quien responde por él. Ante un fallo de la base el aviso sale.
func (h *Hub) muted(ctx context.Context, user uuid.UUID, name, answers string) bool {
	for _, n := range []string{name, answers} {
		if n == "" {
			continue
		}
		if yes, _ := h.q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: user, Agent: n}); yes {
			return true
		}
	}
	return false
}

// answersFor es la cuenta de la persona que responde por el nombre de jig name, según los vínculos de la organización; vacío si no
// consta. Las cuentas de agente que actúan con su nombre de usuario las cubre la consulta IsAgentMuted.
func (h *Hub) answersFor(ctx context.Context, p store.Project, name string) string {
	if name == "" || p.OrgID == uuid.Nil {
		return ""
	}
	id, err := autoria.CuentaDeNombre(ctx, h.q, p.OrgID, name, "")
	if err != nil || id == nil {
		return ""
	}
	u, err := h.q.GetUser(ctx, *id)
	if err == nil && u.ResponsibleUserID != nil {
		u, err = h.q.GetUser(ctx, *u.ResponsibleUserID)
	}
	if err != nil {
		return ""
	}
	return u.Handle
}
