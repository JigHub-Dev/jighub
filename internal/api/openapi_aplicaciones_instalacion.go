package api

import "jighub/internal/authz"

// Documentación OpenAPI de la revisión del directorio (aplicaciones_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	const writes = who
	docs["GET "+instanceAppsPath] = opDoc{Tag: tCuenta, Summary: "Fichas del directorio por revisar y aplicaciones retiradas", Perm: authz.InstanceManage, Resp: appReviewsJSON{},
		Desc: "Como mucho las 50 fichas que llevan más tiempo esperando, con lo que pide cada una, y las retiradas de la instalación." + who}
	docs["POST "+instanceAppsPath+"/{id}/approve"] = opDoc{Tag: tCuenta, Summary: "Publicar una ficha en el directorio", Perm: authz.InstanceManage, Body: appApproveIn{},
		Desc: "`revision` es la que se leyó: si la ficha cambió después, no se publica." + writes}
	docs["POST "+instanceAppsPath+"/{id}/reject"] = opDoc{Tag: tCuenta, Summary: "Devolver una ficha a quien la presentó", Perm: authz.InstanceManage, Body: appRejectIn{},
		Desc: "`note` dice qué tiene que cambiar." + writes}
	docs["POST "+instanceAppsPath+"/withdraw"] = opDoc{Tag: tCuenta, Summary: "Retirar una aplicación de la instalación", Perm: authz.InstanceManage, Body: appWithdrawIn{},
		Desc: "Revoca todas sus autorizaciones y tokens y no se puede autorizar mientras dure. `reason` lo ve quien la hizo." + writes}
	docs["POST "+instanceAppsPath+"/{id}/restore"] = opDoc{Tag: tCuenta, Summary: "Devolver una aplicación retirada", Perm: authz.InstanceManage,
		Desc: "Se puede volver a autorizar; lo revocado no revive." + writes}
}
