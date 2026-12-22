package tokens

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/scope"
)

// Con JIGHUB_PROJECT_CREATION=admin ningún token hacia jigd sale con más que lectura para quien no es de la administración de la
// instalación: con él se habla con jigd sin pasar por jighub. Se hace al firmar, que es por donde salen todos.

// readOnly deja en c solo los alcances de lectura si detrás de su titular no está quien puede escribir (authz.MayReachJigd).
// La identidad de servicio de jighub no es de ninguna cuenta: lo que escribe con ella lo frena el cliente de jigd.
func readOnly(ctx context.Context, c *Claims) error {
	if !authz.CodeRestricted() || authz.IsSystem(ctx) {
		return nil
	}
	var keep []string
	for _, s := range strings.Fields(c.Scope) {
		if strings.HasSuffix(s, ":"+scope.Read) {
			keep = append(keep, s)
		}
	}
	if len(keep) == len(strings.Fields(c.Scope)) && c.ActAs == "" {
		return nil
	}
	if c.UID == "" && c.Sub == "jighub" && c.ClientID == "jighub-server" && c.Human == "" {
		return nil
	}
	var unknown error // no pude comprobarlo: se recorta igual, y sin nada que leer se dice el fallo y no «cerrado»
	if who, ok := holder(ctx, *c); ok {
		var reach bool
		if reach, unknown = authz.CheckReachJigd(ctx, who); reach {
			return nil
		}
	}
	c.Scope, c.ActAs = strings.Join(keep, " "), ""
	if c.Scope == "" { // no se firma un token sin alcance
		if unknown != nil {
			return unknown
		}
		return errors.New(authz.CodeClosed)
	}
	return nil
}

// holder es la cuenta por la que responde el token: la suya; la de la dueña, si es un runner; o la de la petición que lo pide.
func holder(ctx context.Context, c Claims) (authz.Actor, bool) {
	raw := c.UID
	if raw == "" && c.Kind == "runner" {
		raw = c.HumanID
	}
	if id, err := uuid.Parse(raw); err == nil {
		return authz.Actor{ID: id}, true
	}
	who, ok := authz.ActorFrom(ctx)
	return who, ok && who.Handle != "" && who.Handle == c.Handle
}
