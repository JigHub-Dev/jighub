package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Política «duración máxima de la sesión» (organizations.session_max_hours).
//
// Con un límite puesto, una persona miembro de la organización, o colaboradora externa, solo abre lo suyo con una sesión web
// en la que demostró quién es hace menos de esas horas: al entrar, al confirmar que es ella («Confirma que eres tú») o al
// entrar por el SSO de la organización. Pasado el plazo no pierde la sesión ni la cuenta, ni nada que no sea de la
// organización: confirma que es ella y sigue.
//
// Qué NO frena, a propósito:
//   - Los tokens personales, las aplicaciones OAuth y las sesiones de jig y de la terminal: no son una sesión web y ya
//     tienen su propio tope de vida (la regla de días de token de la organización).
//   - Los agentes, que actúan siempre con un token.
//   - Quien actúa sin sesión web ni token (tareas internas, a quién se avisa).
//
// Misma única excepción que las otras políticas: OrgSecurity (ver fuerte.go).

// SessionTooOldReason es la razón de un rechazo por sesión pasada.
const SessionTooOldReason = "la organización pide confirmar quién eres: tu sesión supera la duración que admite" // idioma: no, se compara; en la web, textos.OrgCRazonSesionVieja

// SessionTooOld dice si el límite de la organización deja fuera a quien actúa con la sesión de la petición.
func (a *Authorizer) SessionTooOld(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() || org == uuid.Nil || actor.Token != nil || !actor.IsHuman() {
		return false, nil
	}
	h, ok := sessionHash(ctx)
	if !ok {
		return false, nil
	}
	return a.q.SessionTooOld(ctx, store.SessionTooOldParams{UserID: actor.ID, OrgID: org, TokenHash: h})
}

// SessionProvedWithin dice si en la sesión de la petición su dueña demostró quién es hace menos de hours horas. Para poner
// un límite hace falta cumplirlo (si no, quien lo pone se queda fuera).
func (a *Authorizer) SessionProvedWithin(ctx context.Context, actor Actor, org uuid.UUID, hours int) (bool, error) {
	h, ok := sessionHash(ctx)
	if actor.IsAnonymous() || org == uuid.Nil || !ok {
		return false, nil
	}
	return a.q.SessionProvedWithin(ctx, store.SessionProvedWithinParams{UserID: actor.ID, OrgID: org, TokenHash: h, Hours: int32(hours)})
}
