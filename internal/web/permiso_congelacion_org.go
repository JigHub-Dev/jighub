package web

import (
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	machinePermLabel[string(authz.OrgFreeze)] = textos.CuentasConectarPermisos[string(authz.OrgFreeze)].En(idioma.ES)
}
