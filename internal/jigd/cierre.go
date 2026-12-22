package jigd

import (
	"context"

	"jighub/internal/authz"
)

// Por red, cerrar un tronco lo firma una persona con permiso (opScopes). Hay una excepción, y solo esta: el tronco de una
// propuesta que jighub ya dio por cerrado cuando nadie con permiso lo pidió (la cierra desde fuera quien la propuso, lleva tiempo
// quieta, o lo hace el vigilante). Ese lo cierra la identidad de servicio con `project:<nombre>:trunk_close`: jig no deja usar ese
// alcance para crear troncos, injertar ni tocar marcadores, y el emisor (internal/jigdauth) comprueba de qué tronco se trata.

type retiredKey struct{}

func retiredOf(ctx context.Context) string {
	name, _ := ctx.Value(retiredKey{}).(string)
	return name
}

// CloseRetiredTrunk es TrunkClose sin persona, para un tronco de propuesta que jighub ya retiró. La identidad que traiga ctx no
// cuenta. Por el socket local es un `trunk_close` corriente. Pasa la puerta de JIGHUB_PROJECT_CREATION=admin como tarea de jighub:
// solo quita (deja el tronco sin admitir cambios) lo que jighub ya decidió.
func (c *Client) CloseRetiredTrunk(ctx context.Context, project string, in TrunkCloseInput) error {
	return c.TrunkClose(context.WithValue(authz.AsSystem(ctx), retiredKey{}, in.Name), project, in)
}
