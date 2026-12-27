package web

import "jighub/internal/authz"

func init() {
	machinePermLabel[string(authz.OrgLeave)] = "salir de organizaciones" // idioma: no, la pantalla lee textos.CuentasConectarPermisos
}
