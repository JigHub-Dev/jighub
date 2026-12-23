package tokens

// Poner y quitar los permisos máximos de los agentes en una organización (lo aplica internal/authz/tope_agentes.go). Como las
// demás reglas: un dueño, en la web.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// AgentCeiling es el rol máximo de los agentes en la organización; vacío: sin tope. Lo ven quienes revisan sus accesos.
func (s *Service) AgentCeiling(ctx context.Context, c accounts.Caller, org store.Organization) (authz.Role, error) {
	if err := mayReviewAccess(ctx, s.az, c.Actor, org.ID); err != nil {
		return authz.RoleNone, err
	}
	return s.az.AgentCeiling(seeing(ctx, []uuid.UUID{org.ID}), org.ID)
}

// SetAgentCeiling pone el tope; con authz.RoleNone lo quita.
func (s *Service) SetAgentCeiling(ctx context.Context, c accounts.Caller, org store.Organization, top authz.Role) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Las reglas de la organización se cambian en la web."}
	}
	switch top {
	case authz.RoleNone, authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer:
	default:
		return bad("El tope de los agentes es lector, contribuidor o mantenedor, o ninguno.")
	}
	ctx = seeing(ctx, []uuid.UUID{org.ID})
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	if err := accounts.LockAccess(ctx, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
		return err
	}
	if err := mayCut(ctx, authz.New(q), c.Actor, org.ID); err != nil {
		return err
	}
	var n int64
	if top == authz.RoleNone {
		n, err = q.DropOrgAgentCeiling(ctx, org.ID)
	} else {
		n, err = q.SetOrgAgentCeiling(ctx, store.SetOrgAgentCeilingParams{OrgID: org.ID, MaxRole: string(top), UpdatedBy: c.Actor.ID})
	}
	if err != nil || n == 0 {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.AgentCeilingChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
		Detail: map[string]any{"tope": string(top)}}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
