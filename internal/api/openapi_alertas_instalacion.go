package api

import "jighub/internal/authz"

// Documentación OpenAPI de los avisos de la instalación (alertas_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/alerts"] = opDoc{Tag: tCuenta, Summary: "Qué comprobaciones de la instalación avisan", Perm: authz.InstanceManage, Resp: instanceAlertsJSON{},
		Desc: "Cada comprobación de salud con sus canales (`email`, `webhook`), a quién va el correo (`recipients`, vacío: todos los que administran) y, si está silenciada, hasta cuándo." + who}
	docs["PUT /api/v1/instance/alerts/{key}"] = opDoc{Tag: tCuenta, Summary: "Cambiar el aviso de una comprobación", Perm: authz.InstanceManage, Body: instanceAlertIn{}, Resp: instanceAlertsJSON{},
		Desc: "Cambia solo lo que venga. `recipients` son nombres de usuario de quienes administran (como mucho 10; `[]`: todos). `mute_hours` silencia desde ahora (hasta 2160; 0 lo quita); al acabar, si sigue mal, vuelve a avisar." + who}
	docs["DELETE /api/v1/instance/alerts/{key}"] = opDoc{Tag: tCuenta, Summary: "Volver un aviso a lo de fábrica", Perm: authz.InstanceManage, Resp: instanceAlertsJSON{},
		Desc: "Correo a quien administra, webhook y sin silencio." + who}
}
