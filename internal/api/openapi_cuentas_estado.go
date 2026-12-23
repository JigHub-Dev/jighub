package api

import "jighub/internal/authz"

// Documentación OpenAPI de desactivar y reactivar cuentas (cuentas_estado.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones que lleve además `instance.manage`."
	docs["POST /api/v1/instance/accounts/{handle}/disable"] = opDoc{Tag: tCuenta, Summary: "Desactivar una cuenta", Perm: authz.InstanceManage, Resp: accountStateJSON{},
		Desc: "Cierra sus sesiones y revoca sus tokens, aplicaciones y máquinas. No borra nada. Nadie se desactiva a sí mismo y la instalación no se queda sin quien la administre." + who}
	docs["POST /api/v1/instance/accounts/{handle}/enable"] = opDoc{Tag: tCuenta, Summary: "Reactivar una cuenta", Perm: authz.InstanceManage, Resp: accountStateJSON{},
		Desc: "Lo revocado sigue revocado. Una cuenta suspendida no se reactiva aquí: se levanta la suspensión." + who}
}
