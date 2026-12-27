package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// agentMayCreate decide `project.create` para un agente. Crea donde puede quien responde por él, sin ser de la organización:
// lo que se lo concede es su token, y no le da acceso a nada más que lo que cree. Un agente de una persona, donde ella puede
// crear ahora mismo; uno de una organización, solo en la suya (que su token siga valiendo ya lo mira Usable).
func (a *Authorizer) agentMayCreate(ctx context.Context, actor Actor, res Resource) (Decision, error) {
	deny := func(why string) (Decision, error) { return Decision{Reason: why}, nil }
	if actor.Token == nil {
		return deny(textos.OrgCRazonAgenteConToken.En(idioma.ES))
	}
	u, found, err := a.account(ctx, actor.ID)
	if err != nil || !found {
		return Decision{}, err
	}
	roots := []uuid.UUID{u.ID}
	if u.ResponsibleUserID != nil {
		roots = append(roots, *u.ResponsibleUserID)
	}
	switch _, err := a.q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: res.OrgID, Roots: roots}); {
	case err == nil:
		return deny(textos.OrgCRazonOrgVeto.En(idioma.ES))
	case !errors.Is(err, pgx.ErrNoRows):
		return Decision{}, err
	}
	switch {
	case u.ResponsibleUserID != nil:
		p, found, err := a.account(ctx, *u.ResponsibleUserID)
		if err != nil || !found {
			return Decision{}, err
		}
		d, err := a.Decide(ctx, ActorOf(p), ProjectCreate, res)
		if err != nil || !d.Allowed {
			return Decision{Reason: textos.OrgCRazonResponsableNoCrea.En(idioma.ES)}, err
		}
		return Decision{Allowed: true, Reason: textos.OrgCRazonPuedeElResponsable.En(idioma.ES)}, nil
	case u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == res.OrgID:
		return Decision{Allowed: true, Reason: textos.OrgCRazonLoConcedioSuOrg.En(idioma.ES)}, nil
	}
	return deny(textos.OrgCRazonAgenteDeOrg.En(idioma.ES))
}
