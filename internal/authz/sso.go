package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Política «exigir SSO» (organizations.require_sso).
//
// Con la política encendida, una persona miembro de la organización solo abre sus recursos con una sesión web que entró por
// la conexión SSO de esa organización hace menos de `session_hours` (la conexión lo fija; por defecto una semana). Entrar con
// passkey, GitHub, Google o el enlace de recuperación no basta para esa organización, aunque sí para el resto de jighub.
//
// Los tokens, las aplicaciones OAuth y las sesiones de jig y de la terminal que actúan por una persona no miran la sesión:
// se autorizan una vez con una sesión SSO vigente (sso_tokens.go). No pasan por ahí los agentes de la organización ni CI.
//
// Qué NO frena, a propósito:
//   - Quien actúa sin sesión web ni token (tareas internas): la decisión no sabe de sesiones, solo la puerta web las tiene.
//
// La sesión no viaja en el actor sino en el contexto (WithSession): la pone un middleware con el hash de la cookie, así
// los cientos de sitios que ya arman un actor con ActorOf no cambian. Decide solo aplica la política si la sesión es de
// quien actúa (decidir sobre otra persona, por ejemplo «¿puede ver esto la persona mencionada?», no la mira).
//
// Única excepción: OrgSecurity, igual que la política de segundo factor (ver fuerte.go): un dueño que se quedó sin SSO
// puede entrar a la pestaña Seguridad y apagar la política.

type sessionKey struct{}

type adminEnterpriseKey struct{}

// OnlyAdminEnterprise marca el contexto de la nube, donde «exigir SSO» solo vale si la conexión la puso la administración.
func OnlyAdminEnterprise(ctx context.Context) context.Context {
	return context.WithValue(ctx, adminEnterpriseKey{}, true)
}

// WithSession deja en el contexto el hash (SHA-256) del token de la sesión web de la petición.
func WithSession(ctx context.Context, tokenHash []byte) context.Context {
	if len(tokenHash) == 0 {
		return ctx
	}
	return context.WithValue(ctx, sessionKey{}, tokenHash)
}

// SessionHashFrom es el hash de la sesión web de la petición; nil si no la hay. Sirve para anotar con qué sesión se pidió algo que
// se cumplirá después.
func SessionHashFrom(ctx context.Context) []byte {
	h, _ := sessionHash(ctx)
	return h
}

// WithoutSession quita la sesión del contexto: para preguntar por otra persona sin que se mire con la sesión de quien pregunta.
func WithoutSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionKey{}, []byte(nil))
}

// sessionHash devuelve el hash de la sesión de la petición, si la hay.
func sessionHash(ctx context.Context) ([]byte, bool) {
	h, ok := ctx.Value(sessionKey{}).([]byte)
	return h, ok && len(h) > 0
}

// SSOBlocked dice si la política «exigir SSO» de esa organización deja fuera a quien actúa con la sesión de la petición.
func (a *Authorizer) SSOBlocked(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() || org == uuid.Nil || actor.Token != nil || !actor.IsHuman() {
		return false, nil
	}
	h, ok := sessionHash(ctx)
	if !ok {
		return false, nil
	}
	adminOnly, _ := ctx.Value(adminEnterpriseKey{}).(bool)
	return a.q.SSOBlocked(ctx, store.SSOBlockedParams{UserID: actor.ID, OrgID: org, TokenHash: h, AdminOnly: adminOnly})
}

// HasSSOSession dice si la sesión de la petición es una sesión SSO reciente de esa organización, sin mirar si la política
// está encendida. Para encenderla hace falta tenerla (si no, quien la enciende se queda fuera).
func (a *Authorizer) HasSSOSession(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	h, ok := sessionHash(ctx)
	if actor.IsAnonymous() || org == uuid.Nil || !ok {
		return false, nil
	}
	return a.q.HasSSOSession(ctx, store.HasSSOSessionParams{UserID: actor.ID, OrgID: org, TokenHash: h})
}
