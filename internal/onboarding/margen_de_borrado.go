package onboarding

// Margen obligatorio (docs/diseno/borrado-programado.md): una organización puede pedir que sus proyectos no se borren en el
// momento, solo programados. Lo cambia un dueño con su sesión.

import (
	"context"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// ActDeletionGrace es el cambio del margen obligatorio.
const ActDeletionGrace = "org.deletion_grace.changed"

// RequiresGrace dice si los proyectos de org solo se borran programados. No mira permisos.
func (s *Service) RequiresGrace(ctx context.Context, org store.Organization) (bool, error) {
	var on bool
	err := s.Pool.QueryRow(rls.WithOrg(ctx, org.ID), "SELECT EXISTS (SELECT 1 FROM org_deletion_grace WHERE org_id = $1)", org.ID).Scan(&on)
	return on, err
}

// MaySetGrace dice si quien pide puede cambiar el margen obligatorio de org: una persona dueña, con su sesión.
func (s *Service) MaySetGrace(ctx context.Context, c accounts.Caller, org store.Organization) bool {
	return c.Actor.Token == nil && c.Actor.IsHuman() && s.Authz.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID))
}

// SetRequiresGrace enciende o apaga el margen obligatorio.
func (s *Service) SetRequiresGrace(ctx context.Context, c accounts.Caller, org store.Organization, on bool) error {
	if !s.MaySetGrace(ctx, c, org) {
		return forbidden("Esto lo cambia un dueño de la organización, con su sesión en la web.")
	}
	q := "DELETE FROM org_deletion_grace WHERE org_id = $1"
	if on {
		q = "INSERT INTO org_deletion_grace (org_id) VALUES ($1) ON CONFLICT (org_id) DO NOTHING"
	}
	return s.inOrg(ctx, org.ID, func(in context.Context, tx pgx.Tx, sq *store.Queries) error {
		res, err := tx.Exec(in, q, org.ID)
		if err != nil || res.RowsAffected() == 0 { // ya estaba así
			return err
		}
		return audit.Write(in, sq, audit.Event{OrgID: &org.ID, Action: ActDeletionGrace, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"obligatorio": on}}.By(c.Actor))
	})
}
