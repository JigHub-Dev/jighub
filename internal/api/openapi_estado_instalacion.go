package api

import "jighub/internal/authz"

// Documentación OpenAPI de la página de estado del servicio (estado_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	const writes = who + " Queda en la auditoría."
	docs["GET "+instanceStatusPath] = opDoc{Tag: tCuenta, Summary: "Página de estado del servicio", Perm: authz.InstanceManage, Resp: instanceStatusPageJSON{},
		Desc: "Si está publicada, cuántas direcciones siguen el aviso por correo, cómo está cada parte y los incidentes abiertos y cerrados hace poco." + who}
	docs["PUT "+instanceStatusPath] = opDoc{Tag: tCuenta, Summary: "Publicar o retirar la página de estado", Perm: authz.InstanceManage, Body: instanceStatusPageIn{}, Resp: instanceStatusPageJSON{},
		Desc: "Publicada, la ve cualquiera sin entrar en `/estado-del-servicio`." + writes}
	docs["POST "+instanceIncidentsPath] = opDoc{Tag: tCuenta, Summary: "Abrir un incidente del servicio", Perm: authz.InstanceManage, Body: instanceIncidentIn{}, Resp: instanceStatusPageJSON{},
		Desc: "`title`, `body` y, si es de una parte concreta, `part`: `web`, `codigo` o `trabajos`. Con la página publicada se avisa a quien la sigue." + writes}
	docs["POST "+instanceIncidentsPath+"/{id}"] = opDoc{Tag: tCuenta, Summary: "Actualizar o cerrar un incidente", Perm: authz.InstanceManage, Body: instanceIncidentNoteIn{}, Resp: instanceStatusPageJSON{},
		Desc: "Añade `body` a un incidente abierto; con `close` lo cierra (sin texto queda «Resuelto.»)." + writes}
}
