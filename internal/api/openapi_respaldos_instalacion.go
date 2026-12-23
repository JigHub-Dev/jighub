package api

import "jighub/internal/authz"

// Documentación OpenAPI de los respaldos (respaldos_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET "+instanceBackupsPath] = opDoc{Tag: tCuenta, Summary: "Estado de los respaldos", Perm: authz.InstanceManage, Resp: BackupState{},
		Desc: "Cuándo fue el último respaldo completo, cuánto pesa, si se comprobó y lo que va mal. `last_verification_at`, `last_verification_ok` y `last_verification_error` dicen cuándo se verificó por última vez que se restaura y por qué no salió bien; faltan si no consta ninguna. `known` false: este despliegue no dice nada de sus respaldos." + who}
	docs["POST "+instanceBackupsPath] = opDoc{Tag: tCuenta, Summary: "Pedir un respaldo", Perm: authz.InstanceManage, Resp: BackupState{},
		Desc: "Deja el pedido para el proceso de respaldo, que empieza en un minuto como mucho. 409 si ya hay uno en marcha y 503 si el despliegue no recoge pedidos." + who}
}
