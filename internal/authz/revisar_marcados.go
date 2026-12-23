package authz

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
)

// RecheckBacked es Recheck para un trabajo en segundo plano que pudo pedir un agente con un permiso marcado, cuando ya no hay
// token delante. La persona se revisa como siempre. El agente vale si alguno de sus tokens vigentes lleva el permiso y con él
// se decide que sí hoy (marcados.go): revocar el token o que quien responde por él deje de poder corta el trabajo.
func (a *Authorizer) RecheckBacked(ctx context.Context, userID *uuid.UUID, act Action, res Resource) error {
	if userID == nil {
		return a.Recheck(ctx, userID, act, res)
	}
	u, found, err := a.account(ctx, *userID)
	if err != nil {
		return err
	}
	if !found || u.Kind != "agent" || u.DisabledAt.Valid {
		return a.Recheck(ctx, userID, act, res)
	}
	list, err := a.q.ListTokensOfUser(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, t := range list {
		if !t.ExpiresAt.Time.After(time.Now()) || !slices.Contains(t.Permissions, string(act)) {
			continue
		}
		// Lo mismo que tokens.ScopeOf, que authz no puede importar.
		issuer := uuid.Nil
		if t.CreatedBy != nil {
			issuer = *t.CreatedBy
		}
		scope := TokenScope{ID: t.ID, Permissions: map[Action]bool{}, Issuer: &issuer, Born: t.CreatedAt.Time, Expires: t.ExpiresAt.Time}
		for _, p := range t.Permissions {
			scope.Permissions[Action(p)] = true
		}
		if len(t.ProjectIds) > 0 {
			scope.ProjectIDs = map[uuid.UUID]bool{}
			for _, id := range t.ProjectIds {
				scope.ProjectIDs[id] = true
			}
		}
		d, err := a.Decide(ctx, ActorOf(u).WithToken(scope), act, res)
		if err != nil {
			return err
		}
		if d.Allowed {
			return nil
		}
	}
	return &revoked{"El agente ya no tiene un token vigente con ese permiso, o quien responde por él ya no puede."}
}
