package deployments

// Nadie da el visto bueno a lo suyo, tampoco en lo que jighub pide solo: como no hay quien lo pidiera, no pueden aprobarlo
// quienes escribieron los cambios que entran ni quien responde del agente que los escribió (o lo lanzó). Es la norma de la
// revisión de un @N (approvals.OwnLanded). «Lo que entra» va de lo puesto hoy en ese entorno (sin incluirlo) al @N pedido.
// En lo pedido por una persona la misma norma se aplica solo si el entorno la pone (Environment.AuthorsExcluded).

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// maxOwnDetailed: cuántos de los cambios que entran (los más nuevos) se miran con la norma entera. En los anteriores, que solo
// los hay en una subida muy grande, se miran las cuentas que constan como autoras.
const maxOwnDetailed = 200

// Automatic dice si el pedido lo apuntó jighub solo: no lo firma ninguna cuenta ni nadie responde de él.
func (d Deployment) Automatic() bool {
	return d.RequestedByID == nil && len(d.responsible) == 0 && d.RequestedBy == system.Actor.Handle
}

// WroteIncoming dice si actor puso algo en lo que entraría en el entorno env al subir hasta tx. Ante un error, quien llama no
// deja aprobar.
func WroteIncoming(ctx context.Context, q store.Querier, p store.Project, env uuid.UUID, tx uint64, actor authz.Actor) (bool, error) {
	current, err := q.CurrentDeployments(ctx, p.ID)
	if err != nil {
		return false, err
	}
	var base uint64
	for _, c := range current {
		if c.EnvironmentID == env {
			base = uint64(c.Tx)
		}
	}
	if tx <= base {
		return false, nil
	}
	rows, err := q.ListTrunkBetween(ctx, store.ListTrunkBetweenParams{ProjectID: p.ID, Tx: int64(base), Tx_2: int64(tx), Limit: maxOwnDetailed})
	if err != nil {
		return false, err
	}
	rule := &approvals.Service{Q: q}
	for _, r := range rows {
		human := ""
		if r.Human != nil {
			human = *r.Human
		}
		own, err := rule.OwnLanded(ctx, p, actor, approvals.Landed{Tx: uint64(r.Tx), Agent: r.Agent, Human: human, Motive: r.Motive, LandedMs: r.LandedAt.Time.UnixMilli()})
		if err != nil || own {
			return own, err
		}
	}
	if len(rows) < maxOwnDetailed {
		return false, nil
	}
	var older []int64
	for n := int64(base) + 1; n < rows[len(rows)-1].Tx; n++ {
		older = append(older, n)
	}
	if len(older) == 0 {
		return false, nil
	}
	authors, err := q.ListChangeAuthorIDs(ctx, store.ListChangeAuthorIDsParams{ProjectID: p.ID, Column2: older})
	if err != nil {
		return false, err
	}
	seen := map[uuid.UUID]bool{}
	for _, a := range authors {
		if a.AuthorID == nil || seen[*a.AuthorID] {
			continue
		}
		seen[*a.AuthorID] = true
		own, err := approvals.ActsForAuthor(ctx, q, actor.ID, *a.AuthorID)
		if err != nil || own {
			return own, err
		}
	}
	return false, nil
}

// ExcludesAuthors dice si en ese pedido quien escribió lo que entra no puede dar el visto bueno: en lo que jighub pide solo,
// siempre; en lo pedido por una persona, si el entorno lo pone.
func (s *Service) ExcludesAuthors(ctx context.Context, p store.Project, d Deployment) (bool, error) {
	if d.Automatic() {
		return true, nil
	}
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return false, err
	}
	return envs[d.envID].AuthorsExcluded, nil
}

// Authors dice quiénes de people escribieron algo de lo que entra, cuando eso les quita el visto bueno (ExcludesAuthors): no
// se les pide.
func (s *Service) Authors(ctx context.Context, p store.Project, d Deployment, people []uuid.UUID) ([]uuid.UUID, error) {
	if excluded, err := s.ExcludesAuthors(ctx, p, d); err != nil || !excluded {
		return nil, err
	}
	var out []uuid.UUID
	for _, id := range people {
		u, err := s.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		own, err := WroteIncoming(ctx, s.q, p, d.envID, d.Tx, authz.ActorOf(u))
		if err != nil {
			return nil, err
		}
		if own {
			out = append(out, id)
		}
	}
	return out, nil
}

// NoApprover dice, para pintarlo, que un pedido no tiene quien lo pueda aprobar: no quedan bastantes personas con permiso,
// entre las elegidas si las hay, que no tengan parte en él. Vacío si quedan o si no espera visto bueno.
func (s *Service) NoApprover(ctx context.Context, p store.Project, d Deployment) (string, error) {
	return s.noApprover(ctx, textos.EntregaAES(), p, d)
}

// NoApproverIn es NoApprover en el idioma de ctx, para la web. La API y jh reciben el de NoApprover.
func (s *Service) NoApproverIn(ctx context.Context, p store.Project, d Deployment) (string, error) {
	return s.noApprover(ctx, ctx, p, d)
}

// noApprover pregunta con ctx y escribe la frase en el idioma de said.
func (s *Service) noApprover(ctx, said context.Context, p store.Project, d Deployment) (string, error) {
	if d.State != StateRequested || p.ArchivedAt.Valid {
		return "", nil
	}
	env, err := s.Environment(ctx, p, d.Environment)
	var missing *Error
	if errors.As(err, &missing) && missing.Kind == KindNotFound {
		return "", nil
	} else if err != nil {
		return "", err
	}
	var candidates []uuid.UUID
	add := func(id uuid.UUID) {
		if !slices.Contains(candidates, id) {
			candidates = append(candidates, id)
		}
	}
	if env.ChosenApprovers() {
		chosen, err := s.Approvers(ctx, p, env.Name)
		if err != nil {
			return "", err
		}
		for _, id := range chosen {
			add(id)
		}
	} else {
		members, err := s.q.ListOrgMemberIDs(ctx, p.OrgID)
		if err != nil {
			return "", err
		}
		for _, m := range members {
			add(m.UserID)
		}
		roles, err := s.q.ListProjectRoles(ctx, p.ID)
		if err != nil {
			return "", err
		}
		for _, r := range roles {
			if r.UserID != nil {
				add(*r.UserID)
			}
			if r.TeamID != nil {
				team, err := s.q.ListTeamMembers(ctx, *r.TeamID)
				if err != nil {
					return "", err
				}
				for _, m := range team {
					add(m.ID)
				}
			}
		}
	}
	need := max(d.Required-d.Approvals, 1)
	for _, id := range candidates {
		u, err := s.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return "", err
		}
		if u.DisabledAt.Valid {
			continue
		}
		err = s.MayApprove(ctx, p, Who{Actor: authz.ActorOf(u)}, d)
		var refused *Error
		if err != nil && !errors.As(err, &refused) {
			return "", err
		}
		if err == nil {
			if need--; need == 0 {
				return "", nil
			}
		}
	}
	why := textos.EntregaCSinQuienYaDieron.T(said)
	if d.Automatic() {
		why = textos.EntregaCSinQuienAutomatico.T(said)
	} else if env.AuthorsExcluded {
		why = textos.EntregaCSinQuienAutores.T(said)
	}
	if env.ChosenApprovers() {
		why += textos.EntregaCSinQuienLimita.T(said)
	}
	return textos.EntregaCSinQuienApruebe.T(said, why), nil
}
