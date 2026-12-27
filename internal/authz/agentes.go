package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Un agente nunca vale más que quien responde por él, y se comprueba en cada decisión, no solo al revocar: un token que
// alguien se guardó no sirve de nada cuando esa persona se va, se desactiva o baja de rol.
//
//   - Responsable persona: el agente no puede nada si ella está desactivada (una cuenta borrada lo está), y en cada
//     organización y proyecto su rol es el menor entre el suyo y el de ella. La política de 2FA de la organización ya
//     recae en ella (fuerte.go).
//   - Responsable organización: el token largo del agente vale mientras quien lo emitió siga pudiendo administrarlo
//     (activo, administrador de la instalación o mantenedor de esa organización, y cumpliendo su política de 2FA).

// standing es en qué queda un agente por quien responde por él.
type standing struct {
	ok      bool
	sponsor *Actor // la persona que le pone tope; nil: sin tope
}

func (a *Authorizer) standing(ctx context.Context, actor Actor) (standing, error) {
	if actor.IsAnonymous() {
		// En modo privado (internal/politica) sin cuenta no se puede nada, tampoco leer lo público.
		private, err := politica.PrivateMode(ctx, a.q)
		return standing{ok: !private && err == nil}, err
	}
	if actor.Kind != "agent" {
		return standing{ok: true}, nil
	}
	u, found, err := a.account(ctx, actor.ID)
	if err != nil || !found || u.DisabledAt.Valid || u.PausedAt.Valid { // en pausa no puede nada y conserva sus credenciales
		return standing{}, err
	}
	switch {
	case u.ResponsibleUserID != nil:
		p, found, err := a.account(ctx, *u.ResponsibleUserID)
		if err != nil || !found || p.DisabledAt.Valid || p.Kind == "agent" {
			return standing{}, err
		}
		sponsor := ActorOf(p)
		return standing{ok: true, sponsor: &sponsor}, nil
	case u.ResponsibleOrgID != nil:
		if actor.Token == nil || actor.Token.Issuer == nil {
			return standing{ok: true}, nil
		}
		ok, err := a.stillManages(ctx, *actor.Token.Issuer, *u.ResponsibleOrgID)
		return standing{ok: ok}, err
	}
	return standing{}, nil
}

// whyUnusable es el motivo que se le dice a quien actúa con una cuenta que Usable rechaza.
func (a *Authorizer) whyUnusable(ctx context.Context, actor Actor) string {
	if actor.IsAnonymous() {
		return textos.OrgAReasonPrivate.En(idioma.ES)
	}
	if u, found, err := a.account(ctx, actor.ID); err == nil && found && u.PausedAt.Valid {
		return textos.OrgAReasonPaused.En(idioma.ES)
	}
	return textos.OrgAReasonNoAccess.En(idioma.ES)
}

func (a *Authorizer) account(ctx context.Context, id uuid.UUID) (store.User, bool, error) {
	u, err := a.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	return u, err == nil, err
}

// RespondsFor dice si person responde HOY por el agente: la persona que figura como su responsable o, si el agente es de una
// organización, quien hoy puede administrar sus agentes (stillManages). Cuenta el responsable actual, no el de cuando el
// agente actuó. No dice nada de lo que esa persona puede leer: eso se pregunta aparte, por proyecto.
func (a *Authorizer) RespondsFor(ctx context.Context, person uuid.UUID, agent store.User) (bool, error) {
	switch {
	case agent.Kind != "agent" || person == uuid.Nil:
		return false, nil
	case agent.ResponsibleUserID != nil:
		return *agent.ResponsibleUserID == person, nil
	case agent.ResponsibleOrgID != nil:
		return a.stillManages(ctx, person, *agent.ResponsibleOrgID)
	}
	return false, nil
}

// stillManages dice si esa persona puede hoy administrar los agentes de la organización.
func (a *Authorizer) stillManages(ctx context.Context, person, org uuid.UUID) (bool, error) {
	p, found, err := a.account(ctx, person)
	if err != nil || !found || p.DisabledAt.Valid || p.Kind == "agent" {
		return false, err
	}
	who, manages := ActorOf(p), false
	check := func(ctx context.Context) error {
		role, err := a.ownOrgRole(ctx, who, org)
		if err != nil || !role.AtLeast(RoleMaintainer) {
			return err
		}
		blocked, err := a.StrongAuthBlocked(ctx, who, org)
		manages = !blocked
		return err
	}
	// El proyecto que se decide puede ser de otra organización que la del agente, y lo que se atiende no ver la de este.
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		err = check(ctx)
	} else {
		err = db.Seeing(ctx, org, "authz: quién emitió el token del agente sigue en su organización", check) // idioma: no
	}
	return manages && err == nil, err
}

// Usable dice si quien actúa puede usar sus credenciales: falso solo para un agente sin nadie que responda por él. La llaman
// quienes autentican, para cubrir también lo que no pasa por Can.
func (a *Authorizer) Usable(ctx context.Context, actor Actor) (bool, error) {
	s, err := a.standing(ctx, actor)
	return s.ok, err
}

func minRole(a, b Role) Role {
	if b.Rank() < a.Rank() {
		return b
	}
	return a
}
