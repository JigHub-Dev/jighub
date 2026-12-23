package api

import "jighub/internal/authz"

// Documentación OpenAPI del mantenimiento (mantenimiento.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/maintenance"] = opDoc{Tag: tCuenta, Summary: "Si la instalación está en mantenimiento", Perm: authz.InstanceManage, Resp: maintenanceJSON{},
		Desc: "`on` es true mientras está en solo lectura; `message`, el aviso que se enseña." + who}
	docs["PUT /api/v1/instance/maintenance"] = opDoc{Tag: tCuenta, Summary: "Poner la instalación en solo lectura", Perm: authz.InstanceManage, Body: maintenanceIn{}, Resp: maintenanceJSON{},
		Desc: "Mientras dura, lo que escribe contesta 503 `maintenance` con `message` (web, API, MCP, SCIM, paquetes) y el token hacia jigd no lleva `land`. Leer y entrar sigue." + who}
	docs["DELETE /api/v1/instance/maintenance"] = opDoc{Tag: tCuenta, Summary: "Quitar el mantenimiento", Perm: authz.InstanceManage, Resp: maintenanceJSON{},
		Desc: "Vuelve a admitir escrituras en unos segundos." + who}
}
