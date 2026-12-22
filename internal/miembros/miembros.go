// Package miembros es el único camino para cambiar el papel de alguien en una organización o sacarlo. Los webhooks de
// organización que creó siguen entregando (son de la organización), así que cuando deja de ser dueña o sale, las demás
// dueñas reciben la lista para revisarlos. miembros_test.go impide llamar a las consultas por fuera.
package miembros

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Poner da el papel a la cuenta en la organización (la suma si no estaba).
func Poner(ctx context.Context, q store.Querier, p store.UpsertOrgMemberParams) error {
	was := false
	if p.Role != string(authz.RoleOwner) {
		role, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.OrgID, UserID: p.UserID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		was = role == string(authz.RoleOwner)
	}
	if err := q.UpsertOrgMember(ctx, p); err != nil {
		return err
	}
	if was {
		return revisar(ctx, q, p.OrgID, p.UserID)
	}
	return nil
}

// Quitar saca la cuenta de la organización.
func Quitar(ctx context.Context, q store.Querier, p store.RemoveOrgMemberParams) (int64, error) {
	n, err := q.RemoveOrgMember(ctx, p)
	if err != nil || n == 0 {
		return n, err
	}
	return n, revisar(ctx, q, p.OrgID, p.UserID)
}

// Baja se llama antes de quitar las pertenencias de una cuenta que se borra. gone son las organizaciones que se van con ella.
func Baja(ctx context.Context, q store.Querier, user uuid.UUID, gone []uuid.UUID) error {
	orgs, err := q.ListOrgsForUser(ctx, user)
	if err != nil {
		return err
	}
	for _, o := range orgs {
		if slices.Contains(gone, o.ID) {
			continue
		}
		if err := revisar(ctx, q, o.ID, user); err != nil {
			return err
		}
	}
	return nil
}

// revisar avisa a las demás dueñas de los webhooks de la organización que creó user: de cada uno, solo la máquina de destino
// y el formato (el nombre es texto libre y puede llevar cualquier cosa).
func revisar(ctx context.Context, q store.Querier, org, user uuid.UUID) error {
	hooks, err := q.ListOrgWebhooks(ctx, org)
	if err != nil {
		return err
	}
	var list []string
	for _, h := range hooks {
		if h.CreatedBy == nil || *h.CreatedBy != user {
			continue
		}
		item := audit.Destination(h.Url) + " (" + h.Format
		if !h.Active || h.PausedAt.Valid {
			item += ", parado"
		}
		list = append(list, item+")")
	}
	if len(list) == 0 {
		return nil
	}
	u, err := q.GetUser(ctx, user)
	if err != nil {
		return err
	}
	return audit.TellOrgOwners(ctx, q, org, user, audit.OrgWebhookReview, map[string]any{"de": u.Handle, "webhooks": list})
}
