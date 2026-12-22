package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Nadie queda como dueña de una organización por decisión de otro. Al sumar o cambiar de rol se propone (la persona entra o
// sigue con un rol menor) y es ella quien acepta o rechaza. La propuesta se retira poniéndole cualquier otro rol.

// offerOwner dice si dar el rol role a user es algo que tiene que aceptar él: nombrar dueña a otra persona.
func offerOwner(c Caller, user uuid.UUID, role authz.Role) bool {
	return role == authz.RoleOwner && c.Actor.ID != user
}

// canStillName dice si quien propuso puede nombrar dueños todavía: si le quitaron el cargo, su propuesta no vale.
func canStillName(ctx context.Context, q *store.Queries, org uuid.UUID, by *uuid.UUID) (bool, error) {
	if by == nil {
		return false, nil
	}
	u, err := q.GetUser(ctx, *by)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DisabledAt.Valid {
		return false, nil
	}
	if err != nil || u.IsInstanceAdmin {
		return err == nil, err
	}
	role, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: *by})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return role == string(authz.RoleOwner), err
}

// AnswerOwnership acepta o rechaza la propuesta de ser dueña de una organización. Solo la propia persona, con su sesión.
func (s *Service) AnswerOwnership(ctx context.Context, c Caller, org store.Organization, accept bool) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return s.denied(ctx, c, &org.ID, authz.OrgMembersManage, "org", org.Slug)
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		// El mismo cerrojo que al quitar una dueña: a quien propuso no le quitan el cargo mientras se acepta.
		if err := q.LockOrgOwners(ctx, org.ID); err != nil {
			return err
		}
		offer, err := q.GetOwnerOffer(ctx, store.GetOwnerOfferParams{OrgID: org.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("No tienes ninguna propuesta pendiente en esta organización.")
		}
		if err != nil {
			return err
		}
		detail := map[string]any{"antes": offer.Role, "propuesta_rechazada": true}
		if accept {
			if ok, err := canStillName(ctx, q, org.ID, offer.OwnerOfferedBy); err != nil {
				return err
			} else if !ok {
				return conflict("Quien te lo propuso ya no puede nombrar dueños: pide que te lo propongan de nuevo.")
			}
			if _, err := q.AcceptOwnerOffer(ctx, store.AcceptOwnerOfferParams{OrgID: org.ID, UserID: c.Actor.ID}); err != nil {
				return err
			}
			detail = map[string]any{"antes": offer.Role, "después": authz.RoleOwner, "aceptado": true}
		} else if err := q.ClearOwnerOffer(ctx, store.ClearOwnerOfferParams{OrgID: org.ID, UserID: c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: c.Actor.Handle, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
}
