package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas del sitio web de un proyecto (docs/diseno/SITIOS.md). Solo existen con
// JIGHUB_SITES_DOMAIN: sin él no salen en la especificación que sirve la instalación.

func init() {
	s := "/api/v1/projects/{org}/{project}/site"
	for k, v := range map[string]opDoc{
		"GET " + s: {Tag: tProys, Summary: "Sitio web de un proyecto", Perm: authz.ProjectSettings, Resp: siteJSON{},
			Query: []Param{{Name: "at", In: "query", Type: "integer", Desc: "Un @N: la respuesta trae `preview_url`, la carpeta tal como estaba en él (solo cambios ya en el tronco). Con el sitio encendido."}},
			Desc:  "Si está encendido, su dirección, la carpeta y cuándo se publica; con el sitio encendido, además, el @N que sirve (`published`), si solo se abre con sesión de navegador (`login_required`) y, si algo impide verlo o lo deja atrás del tronco, `problem` y `detail` con cómo arreglarlo. No hay que volver a publicar: se sirve solo lo que entra. Solo en instalaciones que sirven sitios."},
		"PUT " + s: {Tag: tProys, Summary: "Encender o cambiar el sitio web", Perm: authz.ProjectVisibility, Body: siteIn{}, Resp: siteJSON{},
			Desc: "Enciende el sitio, o cambia `folder` o `publish` del que ya lo está; lo que no mandes se queda como está (un sitio nuevo: la raíz y `verde`). Personas y agentes; un agente, nunca más que quien responde por él. El sitio lo ve quien ve el proyecto. Si la administración lo apagó, 403 `site_blocked`."},
		"DELETE " + s: {Tag: tProys, Summary: "Apagar el sitio web", Perm: authz.ProjectVisibility, NoContent: true,
			Desc: "La dirección deja de responder; el código no se toca. Vale también en un proyecto archivado."},
	} {
		docs[k] = v
	}
}
