package api

import "jighub/internal/authz"

// Documentación OpenAPI de las cuentas inactivas (cuentas_inactivas.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/inactive-accounts"] = opDoc{Tag: tCuenta, Summary: "Cuentas inactivas de la instalación", Perm: authz.InstanceManage, Resp: inactiveAccountsJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Días sin actividad (30 o más). Sin él, los de la política o 90."}},
		Desc:  "Personas activas que llevan esos días sin actividad, contando la de sus agentes. `kept` dice cuáles no se desactivan en bloque: `admin` o `sole_owner`." + who}
	docs["POST /api/v1/instance/inactive-accounts/disable"] = opDoc{Tag: tCuenta, Summary: "Desactivar cuentas inactivas", Perm: authz.InstanceManage, Body: disableInactiveIn{}, Resp: disableInactiveJSON{},
		Desc: "Desactiva las que llevan `days` o más sin actividad (con `handles`, solo esas). No borra nada: se corta lo que tenían para actuar y se pueden reactivar." + who}
	docs["PUT /api/v1/instance/inactive-accounts/policy"] = opDoc{Tag: tCuenta, Summary: "Desactivar solas las cuentas inactivas", Perm: authz.InstanceManage, Body: inactivePolicyIn{}, Resp: inactivePolicyJSON{},
		Desc: "`days` 30 o más lo enciende (se aplica una vez por hora); 0 lo apaga." + who}
}
