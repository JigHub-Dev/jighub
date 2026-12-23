package tokens

// Comprobar un pedido de token antes de crear nada: el alta de varios agentes (internal/web/agentes_lote.go) no empieza si
// todos sus tokens van a fallar por lo mismo. Create vuelve a comprobarlo todo; esto no autoriza nada.

import (
	"strings"
	"time"
)

// CheckRequest mira lo que del pedido no depende de quién sea el titular: nombre, permisos, entornos y plazo.
func CheckRequest(in CreateInput) error {
	if name := strings.TrimSpace(in.Name); name == "" || len(name) > 80 {
		return bad("Ponle un nombre al token (hasta 80 caracteres) para reconocerlo después.")
	}
	perms, err := normalizePerms(in.Permissions)
	if err != nil {
		return err
	}
	if _, err := limitedEnvironments(in.Environments, perms); err != nil {
		return err
	}
	if in.TTL != 0 && (in.TTL < time.Hour || in.TTL > MaxTTL) {
		return bad("El vencimiento va de 1 hora a %d días.", int(MaxTTL.Hours()/24))
	}
	return nil
}
