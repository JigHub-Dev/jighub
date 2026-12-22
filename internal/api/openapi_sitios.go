package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas del sitio web de un proyecto (docs/diseno/SITIOS.md). Solo existen con
// JIGHUB_SITES_DOMAIN: sin él no salen en la especificación que sirve la instalación.

func init() {
	s := "/api/v1/projects/{org}/{project}/site"
	for k, v := range map[string]opDoc{
		"GET " + s: {Tag: tProys, Summary: "Sitio web de un proyecto", Perm: authz.ProjectSettings, Resp: siteJSON{},
			Desc: "Si está encendido, su dirección, la carpeta y cuándo se publica. Solo en instalaciones que sirven sitios."},
		"PUT " + s: {Tag: tProys, Summary: "Cambiar el sitio web", Perm: authz.ProjectSettings, Body: siteIn{}, Resp: siteJSON{},
			Desc: "Cambia `folder` o `publish` de un sitio ya encendido; lo que no mandes se queda como está. Solo personas. Encenderlo es de la web (403 `web_only`); si la administración lo apagó, 403 `site_blocked`."},
		"DELETE " + s: {Tag: tProys, Summary: "Apagar el sitio web", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "La dirección deja de responder; el código no se toca. Vale también en un proyecto archivado."},
	} {
		docs[k] = v
	}
}
