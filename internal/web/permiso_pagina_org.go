package web

import (
	"jighub/internal/authz"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func init() {
	textos.CuentasConectarPermisos[string(authz.OrgProfile)] = textos.OrgGPermisoPaginaOrg
	machinePermLabel[string(authz.OrgProfile)] = textos.OrgGPermisoPaginaOrg.En(idioma.ES)
}
