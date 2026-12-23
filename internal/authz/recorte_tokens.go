package authz

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Tokens a los que quien es dueño quitó el acceso a la organización (docs/diseno/tokens-con-sso.md, «Los agentes»). Allí el
// token cuenta como nadie, igual que uno sin autorizar con SSO, y en los mismos sitios (fromCredential y Shuts). No se
// deshace: hace falta emitir otro, que pasa por lo que exige la organización.

// TokenCutReason es la razón de un rechazo por token recortado.
const TokenCutReason = "este acceso ya no entra en la organización (quien es dueño lo quitó o aún no lo aprobó, o es anterior a que exigiera SSO o dos pasos): pide la aprobación, emite un token nuevo o vuelve a aprobar la sesión; un agente, pídeselo a quien responde por él"

// TokenCut es tokenCut para quien tiene que decir el motivo (la API).
func (a *Authorizer) TokenCut(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	return a.tokenCut(ctx, actor, org)
}

// tokenCut dice si al token de quien actúa se le quitó el acceso a la organización.
func (a *Authorizer) tokenCut(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() || actor.Token == nil || actor.Token.Pending || org == uuid.Nil {
		return false, nil
	}
	o := originOf(ctx)
	key := ssoKey{org, actor.ID, actor.Token.ID}
	if o != nil {
		o.mu.Lock()
		got, known := o.cutSeen[key]
		o.mu.Unlock()
		if known && time.Since(got.at) < originCacheTTL {
			return got.outside, nil
		}
	}
	cut := false
	read := func(ctx context.Context) (err error) {
		cut, err = a.q.TokenOrgCut(ctx, store.TokenOrgCutParams{TokenID: actor.Token.ID, OrgID: org})
		return err
	}
	// Como con SSO: lo de otra organización no se puede quedar sin ver, o se dejaría pasar.
	var err error
	if rls.From(ctx).Covers(rls.Scope{Org: org}) {
		err = read(ctx)
	} else {
		err = db.Seeing(ctx, org, "authz: token recortado de la organización", read)
	}
	if err != nil {
		return false, err
	}
	if o != nil {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.cutSeen == nil {
			o.cutSeen = map[ssoKey]netAnswer{}
		}
		o.cutSeen[key] = netAnswer{outside: cut, at: time.Now()}
	}
	return cut, nil
}
