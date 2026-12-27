package accounts

// Altas de grupo SCIM que se quedaron a medias. Lo que falta por meter queda anotado en scim_group_rest desde la primera
// transacción; si el proceso muere, o una tanda falla y el alta no se puede deshacer, la cola lo completa. Lo que el
// proveedor quite entretanto sale de esa lista (dropPending), así que completar nunca devuelve a nadie que él sacó.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	// scimRestAfter es cuánto se deja al proveedor para repetir el alta él, con su lista, antes de completarla sola.
	scimRestAfter   = 5 * time.Minute
	scimRestPerPass = 20
)

// saveGroupRest anota las tandas que quedan fuera de la primera transacción de un alta.
func saveGroupRest(ctx context.Context, q *store.Queries, p ScimPrincipal, team uuid.UUID, rest [][]uuid.UUID) error {
	ids := slices.Concat(rest...)
	if len(ids) == 0 {
		return q.ScimDeleteGroupRest(ctx, store.ScimDeleteGroupRestParams{OrgID: p.Org.ID, TeamID: team})
	}
	return q.ScimSaveGroupRest(ctx, store.ScimSaveGroupRestParams{TeamID: team, OrgID: p.Org.ID, TokenID: p.TokenID, Pending: ids})
}

// dropRest quita ids de lo que falta por meter; si no queda nadie, borra la anotación.
func dropRest(ctx context.Context, q *store.Queries, org, team uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if err := q.ScimDropFromGroupRest(ctx, store.ScimDropFromGroupRestParams{OrgID: org, TeamID: team, Ids: ids}); err != nil {
		return err
	}
	return q.ScimDeleteEmptyGroupRest(ctx, store.ScimDeleteEmptyGroupRestParams{OrgID: org, TeamID: team})
}

// CompleteScimGroups completa las altas de grupo cortadas hace más de scimRestAfter. Devuelve cuántas cerró. La llama la
// cola, que mira todas las organizaciones; cada grupo se trabaja con la suya.
func (s *Service) CompleteScimGroups(ctx context.Context) (int, error) {
	rows, err := s.q.ScimGroupRestsBefore(ctx, store.ScimGroupRestsBeforeParams{
		Before: pgtype.Timestamptz{Time: s.now().Add(-scimRestAfter), Valid: true}, Lim: scimRestPerPass})
	if err != nil {
		return 0, err
	}
	done := 0
	var errs []error
	for _, r := range rows {
		if err := s.completeScimGroup(rls.WithOrg(ctx, r.OrgID), r.OrgID, r.TeamID); err != nil {
			errs = append(errs, err)
			continue
		}
		done++
	}
	return done, errors.Join(errs...)
}

// completeScimGroup mete lo que falta con las mismas reglas que el alta: el turno de la organización, el token vivo, los
// cerrojos de las cuentas y solo quien sigue pudiendo entrar. No da el alta por entregada: el proveedor no recibió el id, y
// repetirla todavía adopta el grupo.
func (s *Service) completeScimGroup(ctx context.Context, orgID, team uuid.UUID) error {
	org, err := s.q.GetOrg(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.inGroupTurn(ctx, orgID, func() error {
		at := store.ScimGroupRestParams{OrgID: orgID, TeamID: team}
		var rest store.ScimGroupRestRow
		err := s.txIn(ctx, &orgID, func(ctx context.Context, q *store.Queries) (err error) {
			rest, err = q.ScimGroupRest(ctx, at)
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // ya lo terminó quien lo empezó, o una repetición del alta
		}
		if err != nil {
			return err
		}
		p := ScimPrincipal{Org: org, TokenID: rest.TokenID, TokenName: rest.TokenName, CreatedBy: rest.CreatedBy}
		// Como al autenticar: con SCIM reservado a la administración, el token de otra persona ya no mete a nadie.
		if s.EnterpriseAdminOnly {
			admin := false
			if p.CreatedBy != nil {
				u, err := s.q.GetUser(ctx, *p.CreatedBy)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				admin = err == nil && u.IsInstanceAdmin && !u.DisabledAt.Valid
			}
			if !admin {
				return s.discardGroupRest(ctx, p, team, len(rest.Pending))
			}
		}
		for _, batch := range batches(rest.Pending) {
			err := s.scimLocked(ctx, p, false, batch, func(ctx context.Context, q *store.Queries) error {
				cur, err := scimLoadGroup(ctx, q, orgID, team)
				if err != nil {
					return err
				}
				// Lo que falta se vuelve a leer con el cerrojo: una baja que llegó entretanto ya lo quitó.
				still, err := q.ScimGroupRest(ctx, at)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				if err != nil {
					return err
				}
				ids := slices.DeleteFunc(slices.Clone(batch), func(id uuid.UUID) bool { return !slices.Contains(still.Pending, id) })
				added, left, err := addMembers(ctx, q, orgID, team, ids)
				if err != nil {
					return err
				}
				if err := auditRejected(ctx, q, p, cur.Slug, left); err != nil {
					return err
				}
				if added > 0 {
					if err := audit.Write(ctx, q, p.event(audit.ScimGroupUpdate, "team", cur.Slug,
						map[string]any{"miembros_añadidos": added, "motivo": "completa un alta a medias"})); err != nil { // idioma: no (auditoría)
						return err
					}
				}
				return dropRest(ctx, q, orgID, team, batch)
			})
			if errors.Is(err, ErrScimUnauthorized) {
				return s.discardGroupRest(ctx, p, team, len(rest.Pending))
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// discardGroupRest olvida lo que faltaba de un alta cuyo token ya no vale, y lo deja en la auditoría.
func (s *Service) discardGroupRest(ctx context.Context, p ScimPrincipal, team uuid.UUID, pending int) error {
	return s.txIn(ctx, &p.Org.ID, func(ctx context.Context, q *store.Queries) error {
		if err := q.ScimDeleteGroupRest(ctx, store.ScimDeleteGroupRestParams{OrgID: p.Org.ID, TeamID: team}); err != nil {
			return err
		}
		ev := p.event(audit.ScimGroupReject, "team", team.String(), map[string]any{
			"motivo": "el token que pidió el alta ya no vale", "sin_añadir": pending}) // idioma: no (auditoría)
		ev.Result = audit.Denied
		return audit.Write(ctx, q, ev)
	})
}
