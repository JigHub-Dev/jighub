package accounts

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// Las líneas de quien pierde una pertenencia porque se la quitó otra persona: van en su registro de seguridad y de ellas sale
// su aviso (internal/notify/pertenencia.go). Sin organización, para no repetir en su auditoría la línea que ya tiene.

func tellTeamLeft(ctx context.Context, q *store.Queries, c Caller, org store.Organization, t store.Team, userID uuid.UUID) error {
	u, err := q.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	return audit.Write(ctx, q, audit.Event{Action: audit.TeamLeft, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
		Detail: map[string]any{"organización": org.Slug, "equipo": t.Slug, "por": c.Actor.Handle}}.By(c.Actor)) // idioma: no, auditoría
}

// outside: sigue en sus proyectos como colaboradora externa.
func tellOrgRemoved(ctx context.Context, q *store.Queries, c Caller, org store.Organization, u store.User, outside bool) error {
	detail := map[string]any{"organización": org.Slug} // idioma: no, auditoría
	if outside {
		detail["externo"] = true
	}
	return audit.Write(ctx, q, audit.Event{Action: audit.OrgRemoved, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP, Detail: detail}.By(c.Actor))
}
