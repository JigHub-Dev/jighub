package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Política «exigir 2FA o passkey» (organizations.require_strong_auth).
//
// Con la política encendida, una persona miembro de la organización, o colaboradora externa (un rol vigente a su nombre en
// un proyecto de ella), que no tiene ninguna passkey ni un TOTP confirmado no puede hacer nada con los proyectos ni con la organización: ni leer lo público, ni con la sesión web ni con un token
// (un token no es un segundo factor: sale de la sesión de una persona y no prueba nada sobre ella). Un agente no tiene
// segundo factor propio: la política recae en su responsable persona, y si este no cumple, el agente queda fuera con él.
// Un agente que responde ante una organización (sin persona) no se bloquea. Todo esto es una sola consulta SQL
// (StrongAuthBlocked) y una sola puerta: Decide.
//
// Única excepción: OrgSecurity (la pestaña Seguridad de la organización, solo dueños). Nadie queda atrapado: un dueño
// sin factor puede entrar ahí y apagar la política. Encenderla, en cambio, lo impide quien no cumple.

// StrongAuthBlocked dice si la política de esa organización deja fuera a quien actúa.
func (a *Authorizer) StrongAuthBlocked(ctx context.Context, actor Actor, org uuid.UUID) (bool, error) {
	if actor.IsAnonymous() || org == uuid.Nil {
		return false, nil
	}
	return a.q.StrongAuthBlocked(ctx, store.StrongAuthBlockedParams{UserID: actor.ID, OrgID: org})
}

// resourceOrg devuelve la organización de un recurso de proyecto u organización (uuid.Nil si no aplica).
func (a *Authorizer) resourceOrg(ctx context.Context, res Resource) (uuid.UUID, error) {
	switch res.Kind {
	case KindOrg:
		return res.OrgID, nil
	case KindProject:
		if res.OrgID != uuid.Nil {
			return res.OrgID, nil
		}
		p, err := a.q.GetProjectByID(ctx, res.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, nil // el proyecto no existe: lo resolverá decide (sin acceso)
		}
		if err != nil {
			return uuid.Nil, err
		}
		return p.OrgID, nil
	}
	return uuid.Nil, nil
}
