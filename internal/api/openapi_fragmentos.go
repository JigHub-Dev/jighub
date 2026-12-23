package api

import "jighub/internal/authz"

// Documentación OpenAPI de los fragmentos sueltos (fragmentos.go).

const tFragments = "Fragmentos"

func init() {
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tFragments,
		"Archivos de texto sueltos, sin proyecto, para compartir con un enlace. Lo que escribe, y lo privado, piden `user.snippets`."}, last)
	pathParamDocs["user"] = "Nombre de usuario de una persona o un agente."
	pathParamDocs["key"] = "Dirección del fragmento: las 22 letras de su enlace."
	pathParamDocs["rev"] = "Número de versión del fragmento."
	b := "/api/v1/fragments"
	search := Param{Name: "q", In: "query", Type: "string", Desc: "Solo los que llevan ese texto en la descripción o en el nombre o el contenido de un archivo, sin distinguir mayúsculas. Hasta 200 bytes."}
	for k, v := range map[string]opDoc{
		"GET " + b: {Tag: tFragments, Summary: "Tus fragmentos", Perm: authz.UserSnippets, List: true, Resp: fragmentJSON{},
			Query: paged(Param{Name: "trashed", In: "query", Type: "boolean", Desc: "Con `true`, la papelera. Un agente solo ve en ella lo que mandó él."}, search),
			Desc:  "El cambiado más reciente primero, sin el contenido. Un agente solo ve los que él creó."},
		"POST " + b: {Tag: tFragments, Summary: "Guardar un fragmento", Perm: authz.UserSnippets, Body: fragmentIn{}, Resp: fragmentJSON{}, Status: 201,
			Desc: "Hasta 20 archivos de texto, 1 MiB cada uno y 2 MiB en total. Por defecto `secreto`; un agente no puede usar `publico`. La respuesta trae `url`, el enlace para compartir."},
		"GET " + b + "/{key}": {Tag: tFragments, Summary: "Leer un fragmento", Public: true, Resp: fragmentJSON{},
			Desc: "Con el contenido. Sin permiso se leen los públicos y los secretos cuya dirección se conoce."},
		"PATCH " + b + "/{key}": {Tag: tFragments, Summary: "Cambiar un fragmento", Perm: authz.UserSnippets, Body: fragmentIn{}, Resp: fragmentJSON{},
			Desc: "Lo que no mandas se conserva. `files` reemplaza la lista entera. 409 si `base_revision` ya no es la actual."},
		"DELETE " + b + "/{key}": {Tag: tFragments, Summary: "Borrar un fragmento", Perm: authz.UserSnippets, NoContent: true,
			Query: []Param{{Name: "trash", In: "query", Type: "boolean", Desc: "Con `true`, a la papelera: se puede recuperar."}},
			Desc:  "De una persona elimina archivos, historia y comentarios, y no se puede deshacer. De un agente, siempre a la papelera."},
		"POST " + b + "/{key}/restore": {Tag: tFragments, Summary: "Sacar de la papelera", Perm: authz.UserSnippets, Resp: fragmentJSON{},
			Desc: "La persona dueña, cualquiera de los suyos. Un agente, solo lo que mandó él y nunca uno público."},
		"POST " + b + "/{key}/copy":          {Tag: tFragments, Summary: "Copiar como propio", Perm: authz.UserSnippets, Resp: fragmentJSON{}, Status: 201, Desc: "La copia nace secreta y dice de quién era el original."},
		"GET " + b + "/{key}/versions":       {Tag: tFragments, Summary: "Historia", Public: true, List: true, Resp: fragmentVersionJSON{}, Query: paged()},
		"GET " + b + "/{key}/versions/{rev}": {Tag: tFragments, Summary: "Una versión", Public: true, Resp: fragmentVersionJSON{}},
		"GET " + b + "/{key}/comments":       {Tag: tFragments, Summary: "Comentarios", Public: true, List: true, Resp: fragmentCommentJSON{}, Query: paged()},
		"POST " + b + "/{key}/comments":      {Tag: tFragments, Summary: "Comentar", Perm: authz.UserSnippets, Body: textIn{}, Resp: fragmentCommentJSON{}, Status: 201},
		"DELETE " + b + "/{key}/comments/{id}": {Tag: tFragments, Summary: "Borrar un comentario", Perm: authz.UserSnippets, NoContent: true,
			Desc: "Quien lo escribió o la persona dueña del fragmento. Se elimina de verdad, así que un agente no puede."},
		"GET /api/v1/users/{user}/fragments": {Tag: tFragments, Summary: "Fragmentos públicos de una persona", Public: true, List: true, Resp: fragmentJSON{}, Query: paged(search)},
	} {
		docs[k] = v
	}
}
