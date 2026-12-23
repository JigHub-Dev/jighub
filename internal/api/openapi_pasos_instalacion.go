package api

import "jighub/internal/authz"

// Documentación OpenAPI de los primeros pasos (pasos_instalacion.go).
func init() {
	docs["GET "+instanceSetupPath] = opDoc{Tag: tCuenta, Summary: "Qué falta por configurar en la instalación", Perm: authz.InstanceManage, Resp: instanceSetupJSON{},
		Desc: "La lista de primeros pasos: qué está hecho, qué pasa si falta lo demás y en qué variable de entorno (solo el nombre) o página se arregla. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."}
}
