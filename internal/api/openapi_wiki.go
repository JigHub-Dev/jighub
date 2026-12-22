package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de la wiki (wiki.go), en su propio archivo como la de los tableros.

const tWiki = "Wiki"

func init() {
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tWiki,
		"La wiki de un proyecto: páginas en Markdown con historia. Se escribe con `project.land` y rol de contribuidor o más."}, last)
	pathParamDocs["slug"] = "Dirección de la página de la wiki."
	pathParamDocs["rev"] = "Número de versión de la página."
	w := wikiPath
	const rol = " Pide rol de contribuidor o más (o de mantenedor, si el proyecto lo ajustó así) y no estar bloqueado."
	for k, v := range map[string]opDoc{
		"GET " + w + "/pages": {Tag: tWiki, Summary: "Índice de la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiEntryJSON{}, Query: paged(),
			Desc: "Las páginas por título. Las ocultas por moderación solo le salen a quien modera."},
		"POST " + w + "/pages": {Tag: tWiki, Summary: "Crear una página", Perm: authz.ProjectLand, Body: wikiCreateIn{}, Resp: wikiDocJSON{}, Status: 201,
			Desc: "`title` de hasta 120 caracteres (de él sale la dirección), `body` en Markdown de hasta 256 KiB y `note`, el porqué (hasta 200). 409 `conflict` si ya hay una con esa dirección." + rol},
		"GET " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Leer una página", Perm: authz.ProjectRead, Public: true, Resp: wikiDocJSON{},
			Desc: "La versión vigente. Una dirección vieja da la página de ahora: su `slug` dice cuál es."},
		"PATCH " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Editar o renombrar una página", Perm: authz.ProjectLand, Body: wikiEditIn{}, Resp: wikiDocJSON{},
			Desc: "`page_id` (el `id` que leíste) y `base_rev` (su `rev`) son obligatorios. Si la versión ya es otra, 409 `version_changed` (con `details.rev`). Lo que no mandes se queda como estaba; otro `title` cambia la dirección y la vieja redirige. Si tu página está ya en otra dirección, 409 `page_moved` con `details.slug`; si en esta hay otra y la tuya no aparece, 409 `page_changed`. En los tres casos no se guarda nada." + rol},
		"DELETE " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Borrar una página", Perm: authz.ProjectLand, NoContent: true,
			Query: []Param{{Name: "base_rev", In: "query", Type: "integer", Required: true, Desc: "El `rev` que leíste."},
				{Name: "page_id", In: "query", Type: "string", Required: true, Desc: "El `id` que leíste."}},
			Desc: "Su texto queda en la papelera del proyecto hasta que se elimine." + rol},
		"GET " + w + "/pages/{slug}/history": {Tag: tWiki, Summary: "Historia de una página", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiRevisionJSON{}, Query: paged(),
			Desc: "De la más nueva a la más vieja, con quién y por qué; como mucho 30 por tanda."},
		"GET " + w + "/pages/{slug}/versions/{rev}": {Tag: tWiki, Summary: "Una versión de una página", Perm: authz.ProjectRead, Public: true, Resp: wikiVersionDocJSON{},
			Desc: "Con su texto, si se conserva (`kept`)."},
		"GET " + w + "/pages/{slug}/compare": {Tag: tWiki, Summary: "Comparar dos versiones", Perm: authz.ProjectRead, Public: true, Resp: wikiCompareJSON{},
			Query: []Param{{Name: "from", In: "query", Type: "integer", Required: true, Desc: "Versión de partida."}, {Name: "to", In: "query", Type: "integer", Required: true, Desc: "Versión de llegada."}},
			Desc:  "404 `version_gone` si alguna ya no conserva su texto."},
		"POST " + w + "/pages/{slug}/restore": {Tag: tWiki, Summary: "Volver a una versión", Perm: authz.ProjectLand, Body: wikiRestoreIn{}, Resp: wikiDocJSON{},
			Desc: "Crea una versión nueva con el texto de `rev`. `page_id` y `base_rev` como al editar." + rol},
		"GET " + w + "/search": {Tag: tWiki, Summary: "Buscar en la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiHitJSON{},
			Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "De 2 a 100 caracteres, sin distinguir mayúsculas; con menos no busca."}),
			Desc:  "En títulos y textos; como mucho 50 resultados."},
		"GET " + w + "/images": {Tag: tWiki, Summary: "Imágenes de la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiImageJSON{}, Query: paged(),
			Desc: "Las más nuevas primero. `markdown` es lo que se escribe en una página para enseñarla."},
		"POST " + w + "/images": {Tag: tWiki, Summary: "Subir una imagen", Perm: authz.ProjectLand, Body: wikiImageIn{}, Resp: wikiImageJSON{}, Status: 201,
			Desc: "JPG, PNG, WebP o GIF de hasta 4 MB en `content_base64`; se recodifica sin metadatos." + rol},
		"DELETE " + w + "/images/{id}": {Tag: tWiki, Summary: "Borrar una imagen", Perm: authz.ProjectLand, NoContent: true,
			Desc: "Se borra de verdad. La borra quien la subió, mientras pueda editar la wiki, o quien mantiene el proyecto."},
	} {
		docs[k] = v
	}
}
