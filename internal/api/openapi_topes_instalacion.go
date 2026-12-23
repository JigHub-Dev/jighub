package api

import "jighub/internal/authz"

// Documentación OpenAPI de los topes de la instalación (topes_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/caps"] = opDoc{Tag: tCuenta, Summary: "Topes de toda la instalación", Perm: authz.InstanceManage, Resp: instanceCapsJSON{},
		Desc: "`max_visibility` (`public` sin tope, `internal` o `private`), `private_mode` y `max_token_days` (0 sin tope)." + who}
	docs["PUT /api/v1/instance/caps"] = opDoc{Tag: tCuenta, Summary: "Endurecer los topes de la instalación", Perm: authz.InstanceManage, Body: instanceCapsIn{}, Resp: instanceCapsJSON{},
		Desc: "Lo que no venga se queda como está. Solo endurece: aflojar contesta 403 `server_only` (se hace con `jighub admin topes`). Si la visibilidad máxima cierra algo que hoy se ve más, contesta 409 `confirmation_required` con cuánto en `details` hasta mandar `confirm`." + who}
}
