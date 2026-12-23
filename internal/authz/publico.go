package authz

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/politica"
)

// Lo público de una organización (hoy, sus tableros públicos) se sirve sin pedir un rol, pero no sin sus políticas: a quien
// la organización deja fuera no se lo enseña con su cuenta. Es la misma puerta de Decide sin la parte de los roles.

// SeesPublic dice si la organización deja a quien actúa ver lo público suyo. Fuera de sus redes, o con un token que no
// autorizó, cuenta como nadie, y lo público lo ve cualquiera.
func (a *Authorizer) SeesPublic(ctx context.Context, actor Actor, org uuid.UUID) bool {
	if actor.Disabled {
		return false
	}
	actor, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil && actor.Token != nil && !actor.IsAnonymous() {
		actor, _, err = a.fromCredential(ctx, actor, org)
	}
	if err != nil {
		return false
	}
	if actor.IsAnonymous() {
		private, err := politica.PrivateMode(ctx, a.q) // en modo privado nada es público
		return err == nil && !private
	}
	if ok, err := a.Usable(ctx, actor); err != nil || !ok {
		return false
	}
	why, err := a.shut(ctx, actor, org, uuid.Nil)
	return err == nil && why == ""
}

// Shuts es lo que la organización impone hoy a quien actúa y lo deja fuera de ella: su token recortado, autorizarlo con SSO
// y lo de shut.
// Vacío: la deja pasar. Es para quien reparte algo de una organización que no es la del recurso que decide.
func (a *Authorizer) Shuts(ctx context.Context, actor Actor, org uuid.UUID) (string, error) {
	if cut, err := a.tokenCut(ctx, actor, org); err != nil {
		return "", err
	} else if cut {
		return TokenCutReason, nil
	}
	out, err := a.SSOShutsToken(ctx, actor, org)
	if err != nil {
		return "", err
	}
	if out {
		return SSOTokenUnauthorized, nil
	}
	return a.shut(ctx, actor, org, uuid.Nil)
}

// shut es lo que la organización impone a una cuenta y la deja fuera de todo lo suyo, también de lo público: 2FA o passkey,
// SSO con la sesión, la duración máxima de la sesión y el tope de días de las credenciales. Vacío: la deja pasar. project es uuid.Nil si no se pregunta por
// ninguno.
func (a *Authorizer) shut(ctx context.Context, actor Actor, org, project uuid.UUID) (string, error) {
	blocked, err := a.StrongAuthBlocked(ctx, actor, org)
	if err != nil {
		return "", err
	}
	if blocked {
		return "la organización exige verificación en dos pasos o una passkey", nil
	}
	if blocked, err = a.SSOBlocked(ctx, actor, org); err != nil { // política «exigir SSO» (ver sso.go)
		return "", err
	} else if blocked {
		return "la organización exige iniciar sesión con su inicio de sesión único (SSO)", nil
	}
	if blocked, err = a.SessionTooOld(ctx, actor, org); err != nil { // duración máxima de la sesión (duracion_sesion.go)
		return "", err
	} else if blocked {
		return SessionTooOldReason, nil
	}
	if actor.Token.dated() { // tope de días de las credenciales (reglas.go)
		whole, out, err := a.outOfDays(ctx, actor.Token, org, []uuid.UUID{project})
		if err != nil {
			return "", err
		}
		if whole || out[project] {
			return TokenTooLongReason, nil
		}
	}
	return "", nil
}

// KeepsViews dice si quien actúa, persona o agente, puede guardar sus vistas de un tablero de la organización: la cuenta
// sigue activa (la de un agente, también la de quien responde por él), la organización no la deja fuera y no cuenta como
// nadie. Los permisos de lectura se miran aparte.
func (a *Authorizer) KeepsViews(ctx context.Context, actor Actor, org uuid.UUID) bool {
	if actor.IsAnonymous() || actor.Disabled {
		return false
	}
	got, _, err := a.fromNetwork(ctx, seenFrom(ctx, actor, org), org)
	if err == nil && got.Token != nil && !got.IsAnonymous() {
		got, _, err = a.fromCredential(ctx, got, org)
	}
	return err == nil && !got.IsAnonymous() && a.SeesPublic(ctx, actor, org)
}
