package web

import (
	"jighub/internal/authz"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	textos.CuentasConectarPermisos[string(authz.OrgWebhooks)] = textos.EntregaEPermisoWebhooks
	machinePermLabel[string(authz.OrgWebhooks)] = textos.EntregaEPermisoWebhooks.En(idioma.ES)
}
