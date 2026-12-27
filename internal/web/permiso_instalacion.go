package web

import (
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	machinePermLabel[string(authz.InstanceManage)] = textos.CuentasConectarPermisos[string(authz.InstanceManage)].En(idioma.ES)
}
