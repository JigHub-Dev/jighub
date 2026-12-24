package api

import "jighub/internal/authz"

// Documentación OpenAPI de los límites de la instalación (limite_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/limits"] = opDoc{Tag: tCuenta, Summary: "Límites de peticiones de la instalación", Perm: authz.InstanceManage, Resp: instanceLimitsJSON{},
		Desc: "Cada límite con lo que rige (`per_minute`, 0: sin tope), lo configurado en el servidor y lo puesto por la administración (`override`)." + who}
	docs["PUT /api/v1/instance/limits/{key}"] = opDoc{Tag: tCuenta, Summary: "Cambiar un límite de peticiones", Perm: authz.InstanceManage, Body: instanceLimitIn{}, Resp: instanceLimitsJSON{},
		Desc: "`key` es `web`, `token`, `anonymous`, `org_agents`, `org`, `mcp` o `account`. Rige sin reiniciar (en los demás procesos, en unos 10 segundos). Pasado el límite se contesta 429 con `Retry-After`." + who}
	docs["DELETE /api/v1/instance/limits/{key}"] = opDoc{Tag: tCuenta, Summary: "Volver un límite a la configuración", Perm: authz.InstanceManage, Resp: instanceLimitsJSON{},
		Desc: "Quita lo puesto por la administración." + who}
}
