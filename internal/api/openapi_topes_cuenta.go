package api

import "jighub/internal/authz"

// Documentación OpenAPI de los topes propios de una cuenta (topes_cuenta.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET "+instanceAccountLimitsPath] = opDoc{Tag: tCuenta, Summary: "Topes propios de una cuenta", Perm: authz.InstanceManage, Resp: accountLimitsJSON{},
		Desc: "El espacio y los agentes: el tope de la instalación, el propio de la cuenta si se le subió y los agentes activos." + who}
	docs["DELETE "+instanceAccountLimitsPath+"/{limit}"] = opDoc{Tag: tCuenta, Summary: "Volver al tope de la instalación", Perm: authz.InstanceManage, Resp: accountLimitsJSON{},
		Desc: "`limit` es `storage` o `agents`. Subir un tope no se hace por la API: está en `/admin/cuentas`. 409 si ya tiene el de la instalación." + who + " Queda en la auditoría."}
}
