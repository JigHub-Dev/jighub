package authz

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Tokens autorizados con SSO (docs/diseno/tokens-con-sso.md): una organización que exige SSO no acepta un token personal,
// una aplicación OAuth ni una sesión de jig o de la terminal hasta que quien responde por ella la autoriza con una sesión
// SSO de la organización. Sin autorizar, la credencial cuenta allí como nadie: le queda lo público. Aquí está la única
// regla; authz la aplica en los mismos sitios que las redes (Decide, los roles, los listados y Member).

// SSOTokenUnauthorized es la razón de un rechazo por credencial sin autorizar.
const SSOTokenUnauthorized = "la organización exige autorizar este token con su inicio de sesión único (SSO)" // idioma: no (se compara; ReasonLabelIn lo traduce)

type ssoKey struct{ org, account, credential uuid.UUID }

// readTokenShut pregunta a la base; como con las redes, lo de otra organización no se puede quedar sin ver, o se dejaría pasar.
func (a *Authorizer) readTokenShut(ctx context.Context, actor Actor, org uuid.UUID) (shut bool, err error) {
	adminOnly, _ := ctx.Value(adminEnterpriseKey{}).(bool)
	err = seeingOrg(ctx, org, "authz: token autorizado con SSO", func(ctx context.Context) error { // idioma: no (etiqueta interna de la base)
		shut, err = a.q.SSOTokenShut(ctx, store.SSOTokenShutParams{OrgID: org, UserID: actor.ID, CredentialID: actor.Token.ID, AdminOnly: adminOnly})
		return err
	})
	return shut, err
}

// SSOShutsToken dice si la organización deja fuera al token de quien actúa. Lo apunta entre los rechazos de la petición.
func (a *Authorizer) SSOShutsToken(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() || actor.Token == nil || actor.Token.Pending || org == uuid.Nil {
		return false, nil
	}
	o := originOf(ctx)
	key := ssoKey{org, actor.ID, actor.Token.ID}
	if o != nil {
		o.mu.Lock()
		got, known := o.ssoSeen[key]
		o.mu.Unlock()
		if known && time.Since(got.at) < originCacheTTL {
			return got.outside, nil
		}
	}
	shut, err := a.readTokenShut(ctx, actor, org)
	if err != nil {
		return false, err
	}
	if o != nil {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.ssoSeen == nil {
			o.ssoSeen = map[ssoKey]netAnswer{}
		}
		o.ssoSeen[key] = netAnswer{outside: shut, at: time.Now()}
		if shut && !slices.ContainsFunc(o.ssoRejected, func(r Rejection) bool { return r.Org == org && r.Account == actor.ID }) {
			id := actor.Token.ID
			o.ssoRejected = append(o.ssoRejected, Rejection{Org: org, Account: actor.ID, Kind: actor.Kind, TokenID: &id})
		}
	}
	return shut, nil
}

// Cortadas son las organizaciones cuyas cosas una lista pedida con un token dejó fuera por algo que la persona puede resolver:
// en SSO falta autorizarlo y en DosPasos la cuenta no tiene segundo factor. Sirve para decirlo: no decide nada.
type Cortadas struct{ SSO, DosPasos []uuid.UUID }

// seNombra dice si a ese token se le puede decir que de esa organización falta algo: lee la lista (need) y llegaría a ella una
// vez resuelto. A un token limitado solo las que tiene enteras: de las demás no tiene por qué saber.
func seNombra(actor Actor, need Action, org uuid.UUID) bool {
	t := actor.Token
	if actor.IsAnonymous() || t == nil || t.Pending || !t.Permissions[need] || t.PerProject != nil || t.Only != nil || t.DenyOrgs[org] {
		return false
	}
	return len(t.ProjectIDs) == 0 && len(t.OrgIDs) == 0 || t.OrgIDs[org]
}

// LeFalta dice por qué no salió en una lista una organización de la cuenta. Solo lee: se pregunta por las que no salieron.
func (a *Authorizer) LeFalta(ctx context.Context, actor Actor, org uuid.UUID, need Action) (sso, dosPasos bool, err error) {
	if !seNombra(actor, need, org) {
		return false, false, nil
	}
	if sso, err = a.readTokenShut(ctx, actor, org); err != nil {
		return false, false, err
	}
	err = seeingOrg(ctx, org, "authz: qué falta para ver una organización propia", func(ctx context.Context) error { // idioma: no
		dosPasos, err = a.StrongAuthBlocked(ctx, actor, org)
		return err
	})
	return sso, dosPasos, err
}

// SSORejections son los recortes por token sin autorizar que ha habido en la petición, uno por cuenta y organización.
func SSORejections(ctx context.Context) []Rejection {
	o := originOf(ctx)
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.ssoRejected)
}

// fromCredential es quien actúa visto desde la organización del recurso: nadie, si su token no vale en ella (recortado o sin
// autorizar con SSO). Sin poder comprobarlo, también.
func (a *Authorizer) fromCredential(ctx context.Context, actor Actor, org uuid.UUID) (Actor, bool, error) {
	seen, why, err := a.credential(ctx, actor, org)
	return seen, why != "" || err != nil, err
}

// credential es fromCredential diciendo además por qué no vale el token allí; vacío: vale.
func (a *Authorizer) credential(ctx context.Context, actor Actor, org uuid.UUID) (Actor, string, error) {
	cut, err := a.tokenCut(ctx, actor, org)
	if err != nil {
		return Anonymous(), "", err
	}
	if cut {
		return Anonymous(), TokenCutReason, nil
	}
	shut, err := a.SSOShutsToken(ctx, actor, org)
	if err != nil {
		return Anonymous(), "", err
	}
	if shut {
		return Anonymous(), SSOTokenUnauthorized, nil
	}
	return actor, "", nil
}
