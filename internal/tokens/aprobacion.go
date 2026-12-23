package tokens

// Aprobación de tokens antes de que entren en una organización (docs/diseno/tokens-con-sso.md, «Aprobación de tokens»).
// Mientras espera, el token cuenta allí como nadie: lo decide TokenOrgCut, en los mismos sitios que un corte. Encender la
// exigencia es de dueños y solo en la web, como las demás reglas; aprobar, de una persona; rechazar es quitar el acceso
// (CutOrgAccess).

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// ApprovalSince es desde cuándo exige la organización aprobar los tokens; cero: no lo exige.
func (s *Service) ApprovalSince(ctx context.Context, c accounts.Caller, org store.Organization) (time.Time, error) {
	if err := mayReviewAccess(ctx, s.az, c.Actor, org.ID); err != nil {
		return time.Time{}, err
	}
	since, err := s.q.GetTokenApprovalSince(seeing(ctx, []uuid.UUID{org.ID}), org.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return since.Time, err
}

// SetApprovalRequired enciende o apaga la exigencia. Apagarla deja entrar lo que esperaba.
func (s *Service) SetApprovalRequired(ctx context.Context, c accounts.Caller, org store.Organization, on bool) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Las reglas de la organización se cambian en la web."}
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
	if on {
		n, err = q.RequireTokenApproval(ctx, store.RequireTokenApprovalParams{OrgID: org.ID, SetBy: c.Actor.ID})
	} else {
		n, err = q.DropTokenApproval(ctx, org.ID)
	}
	if err != nil || n == 0 {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TokenApprovalChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
		Detail: map[string]any{"exigida": on}}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ApproveOrgAccess deja entrar en la organización a un acceso que esperaba: un token, una autorización o sesión o una
// política de CI.
func (s *Service) ApproveOrgAccess(ctx context.Context, c accounts.Caller, org store.Organization, id uuid.UUID) error {
	if !c.Actor.IsHuman() {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Aprobar un acceso lo hace una persona."}
	}
	gone := &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese acceso no está esperando aprobación en esta organización."}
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
	if err := mayReviewAccess(ctx, authz.New(q), c.Actor, org.ID); err != nil {
		return err
	}
	rows, err := q.ListOrgReachingAccess(ctx, store.ListOrgReachingAccessParams{OrgID: org.ID, Only: &id, OnlyPending: true, Tope: 1})
	if err != nil {
		return err
	}
	if id == uuid.Nil || len(rows) == 0 {
		return gone
	}
	switch rows[0].Kind {
	case "sesion":
		err = q.ApproveOrgGrant(ctx, store.ApproveOrgGrantParams{GrantID: id, OrgID: org.ID, ApprovedBy: c.Actor.ID})
	case "ci":
		err = q.ApproveOrgPolicy(ctx, store.ApproveOrgPolicyParams{PolicyID: id, OrgID: org.ID, ApprovedBy: c.Actor.ID})
	default:
		err = q.ApproveOrgToken(ctx, store.ApproveOrgTokenParams{TokenID: id, OrgID: org.ID, ApprovedBy: c.Actor.ID})
	}
	if err != nil {
		return err
	}
	if err := q.MailTokenApproved(ctx, store.MailTokenApprovedParams{OrgID: org.ID, TokenID: id, ApprovedBy: c.Actor.ID}); err != nil {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TokenOrgApproved, ResourceKind: "token", ResourceID: id.String(), IP: c.IP,
		Detail: map[string]any{"titular": rows[0].Handle, "tipo": rows[0].Kind}}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
