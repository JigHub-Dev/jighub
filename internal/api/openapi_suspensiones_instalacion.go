package api

import "jighub/internal/authz"

// Documentación OpenAPI de las suspensiones (suspensiones_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones que lleve `instance.manage`. Queda en la auditoría."
	docs["POST "+instanceSuspendPath] = opDoc{Tag: tCuenta, Summary: "Suspender una cuenta", Perm: authz.InstanceManage, Body: instanceSuspendIn{}, Resp: instanceSuspensionJSON{},
		Desc: "Cierra sus sesiones, tokens, agentes y aplicaciones y deja en privado las organizaciones sin otra dueña activa. No se borra nada. Se puede repetir para completar lo que quedara a medias." + who}
	docs["POST "+instanceUnsuspendPath] = opDoc{Tag: tCuenta, Summary: "Levantar una suspensión", Perm: authz.InstanceManage, Resp: instanceSuspensionJSON{},
		Desc: "Devuelve lo que la suspensión cerró. 409 si no está suspendida." + who}
}
