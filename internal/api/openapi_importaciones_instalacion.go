package api

import "jighub/internal/authz"

// Documentación OpenAPI de las importaciones sin terminar (importaciones_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET "+instanceLeftoversPath] = opDoc{Tag: tCuenta, Summary: "Importaciones sin terminar", Perm: authz.InstanceManage, Resp: importLeftoversJSON{},
		Desc: "Lo que dejaron en jig las importaciones que no terminaron y que sigue contando en la cuota de quien las pidió." + who}
	docs["DELETE "+instanceLeftoversPath+"/{id}"] = opDoc{Tag: tCuenta, Summary: "Quitar un apunte de importación", Perm: authz.InstanceManage, Resp: forgottenLeftoverJSON{},
		Desc: "Deja de contar en la cuota. En jig no se borra nada: `jig_project` es lo que queda allí. 409 si el alta sigue en marcha." + who + " Queda en la auditoría."}
}
