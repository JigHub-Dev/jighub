package api

import "jighub/internal/authz"

// Documentación OpenAPI de los sitios vistos por quien administra (sitios_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	const writes = who + " Queda en la auditoría."
	docs["GET "+instanceSitesPath] = opDoc{Tag: tCuenta, Summary: "Sitios web de toda la instalación", Perm: authz.InstanceManage, Resp: instanceSitesJSON{},
		Query: []Param{{Name: "page", In: "query", Type: "integer", Desc: "Página, desde 1."}},
		Desc:  "Los sitios que se han encendido alguna vez, con quién los encendió y si la administración los apagó." + who}
	docs["POST "+instanceSiteBlockPath] = opDoc{Tag: tCuenta, Summary: "Apagar el sitio de un proyecto", Perm: authz.InstanceManage, Body: instanceSiteBlockIn{},
		Desc: "Deja de publicarse y no se puede volver a encender hasta que se permita. `reason` lo lee quien mantiene el proyecto." + writes}
	docs["DELETE "+instanceSiteBlockPath] = opDoc{Tag: tCuenta, Summary: "Permitir el sitio de un proyecto", Perm: authz.InstanceManage,
		Desc: "Quita el apagado de la administración; quien mantiene el proyecto decide si lo vuelve a encender." + writes}
}
