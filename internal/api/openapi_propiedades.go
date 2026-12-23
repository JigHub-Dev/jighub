package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de propiedades (propiedades.go).
func init() {
	const g = "/api/v1/projects/{org}/{project}/properties"
	docs["GET /api/v1/orgs/{org}/properties"] = opDoc{Tag: tOrgs, Summary: "Propiedades de los proyectos de la organización", Perm: authz.OrgRead, List: true, Resp: propertyJSON{}, Query: paged(),
		Desc: "Solo para quien es de la organización. Las definen sus dueños, en la web o por la API, también cuáles son obligatorias y su valor por omisión."}
	docs["GET "+g] = opDoc{Tag: tProys, Summary: "Propiedades de un proyecto", Perm: authz.ProjectRead, Resp: projectPropertiesJSON{},
		Desc: "Solo para quien es de la organización, también en un proyecto público."}
	docs["PATCH "+g] = opDoc{Tag: tProys, Summary: "Poner o quitar propiedades de un proyecto", Perm: authz.ProjectSettings, Body: projectPropertiesIn{}, Resp: projectPropertiesJSON{},
		Desc: "Solo cambian las que se nombran; `\"\"` o `null` quitan el valor, salvo en una obligatoria (400). Entran todas o ninguna."}
	const list = "GET /api/v1/orgs/{org}/projects"
	d := docs[list]
	d.Query = append(d.Query, Param{Name: "property", In: "query", Type: "string",
		Desc: "`nombre:valor`, o `nombre:` para los que no tienen valor. Se puede repetir: deben cumplirse todas. Solo para quien es de la organización."})
	docs[list] = d
}
