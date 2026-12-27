package tokens

// Comprobar un pedido de token antes de crear nada: el alta de varios agentes (internal/web/agentes_lote.go) no empieza si
// todos sus tokens van a fallar por lo mismo. Create vuelve a comprobarlo todo; esto no autoriza nada.

import (
	"context"
	"strings"
	"time"

	"jighub/internal/textos"
)

// CheckRequest mira lo que del pedido no depende de quién sea el titular: nombre, permisos, entornos y plazo.
func CheckRequest(in CreateInput) error {
	if name := strings.TrimSpace(in.Name); name == "" || len(name) > 80 {
		return bad(textos.CuentasTokensPonNombre)
	}
	perms, err := normalizePerms(in.Permissions)
	if err != nil {
		return err
	}
	if _, err := limitedEnvironments(in.Environments, perms); err != nil {
		return err
	}
	if in.TTL != 0 && (in.TTL < time.Hour || in.TTL > MaxTTL) {
		return badWith(func(ctx context.Context) string {
			return textos.CuentasTokensVencimiento.T(ctx, int(MaxTTL.Hours()/24))
		})
	}
	return nil
}
