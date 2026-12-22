package authz

import (
	"context"

	"github.com/google/uuid"
)

// Una sesión que nace del SSO de una organización vale solo para ella: quien manda en su proveedor puede entrar como la
// persona, y no por eso toca lo suyo ni lo de otras organizaciones. La pone el servidor web por petición (web/sso_alcance.go)
// y aquí recorta las decisiones: fuera de esa organización quien actúa es nadie (queda lo que ve cualquiera), y dentro no
// ejerce de administrador de la instalación.

type ssoSessionKey struct{}

// SSOSession describe la sesión de la petición cuando nació del SSO de una organización.
type SSOSession struct {
	UserID uuid.UUID
	OrgID  uuid.UUID
	// Open: esta petición puede usar la sesión (es de su organización). Si no, para ella no hay sesión.
	Open bool
	// Narrow: recorta a la organización. Falso solo en la instalación de una sola empresa.
	Narrow bool
}

// WithSSOSession deja en el contexto la sesión SSO de la petición.
func WithSSOSession(ctx context.Context, s SSOSession) context.Context {
	return context.WithValue(ctx, ssoSessionKey{}, s)
}

// SSOSessionFrom la devuelve.
func SSOSessionFrom(ctx context.Context) (SSOSession, bool) {
	s, ok := ctx.Value(ssoSessionKey{}).(SSOSession)
	return s, ok
}

// Narrowed dice si la petición actúa por esa cuenta con una sesión recortada a una organización.
func Narrowed(ctx context.Context, user uuid.UUID) bool {
	s, ok := SSOSessionFrom(ctx)
	return ok && s.Narrow && s.UserID == user
}

// seenFrom es quien actúa visto desde la organización del recurso (uuid.Nil: un recurso de la cuenta o de la instalación).
// Los tokens llevan su propio alcance y preguntar por otra persona no mira la sesión de quien pregunta.
func seenFrom(ctx context.Context, actor Actor, org uuid.UUID) Actor {
	if actor.Token != nil || !Narrowed(ctx, actor.ID) {
		return actor
	}
	if s, _ := SSOSessionFrom(ctx); org != s.OrgID {
		return Anonymous()
	}
	actor.Admin = false
	return actor
}
