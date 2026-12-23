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
		"GET " + w + "/pages": {Tag: tWiki, Summary: "Índice de la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiEntryJSON{},
			Query: paged(Param{Name: "folder", In: "query", Type: "string", Desc: "Solo las páginas de esa carpeta y sus subcarpetas."}),
			Desc:  "Las páginas por título. Un título `carpeta / nombre` las agrupa (`folder`). Las ocultas por moderación solo le salen a quien modera."},
		"POST " + w + "/pages": {Tag: tWiki, Summary: "Crear una página", Perm: authz.ProjectLand, Body: wikiCreateIn{}, Resp: wikiDocJSON{}, Status: 201,
			Desc: "`title` de hasta 120 caracteres (de él sale la dirección), `body` en Markdown de hasta 256 KiB y `note`, el porqué (hasta 200). 409 `conflict` si ya hay una con esa dirección." + rol},
		"GET " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Leer una página", Perm: authz.ProjectRead, Public: true, Resp: wikiDocJSON{},
			Query: []Param{{Name: "section", In: "query", Type: "string", Desc: "Solo ese apartado: el texto de un encabezado o su ancla. `body` es desde él hasta el siguiente de su nivel."}},
			Desc:  "La versión vigente. Una dirección vieja da la página de ahora: su `slug` dice cuál es. Con `section` que no está, 404 `section_not_found` con `details.sections`."},
		"PATCH " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Editar o renombrar una página", Perm: authz.ProjectLand, Body: wikiEditIn{}, Resp: wikiDocJSON{},
			Desc: "`page_id` (el `id` que leíste) y `base_rev` (su `rev`) son obligatorios. Si la versión ya es otra, 409 `version_changed` (con `details.rev`). Lo que no mandes se queda como estaba; `append` añade texto al final sin mandar el resto (no va junto a `body`); `edits` (`[{old, new, all}]`, hasta 200, en orden) cambia trozos sin mandar la página: `old` tiene que aparecer una sola vez salvo con `all`, y si alguno no encaja no se guarda nada (422 `edit_no_match` o `edit_ambiguous`); `section` con `body` cambia solo ese apartado (el encabezado se queda si `body` no trae otro de su nivel); otro `title` cambia la dirección y la vieja redirige. Si tu página está ya en otra dirección, 409 `page_moved` con `details.slug`; si en esta hay otra y la tuya no aparece, 409 `page_changed`. En los tres casos no se guarda nada." + rol},
		"PUT " + w + "/pages/{slug}/pin": {Tag: tWiki, Summary: "Fijar una página", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "La pone al principio del índice (`pinned`). Caben 10: con ellas llenas, 409. Lo decide quien mantiene el proyecto."},
		"DELETE " + w + "/pages/{slug}/pin": {Tag: tWiki, Summary: "Soltar una página fijada", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "Vuelve a su sitio en el índice. Lo decide quien mantiene el proyecto."},
		"DELETE " + w + "/pages/{slug}": {Tag: tWiki, Summary: "Borrar una página", Perm: authz.ProjectLand, NoContent: true,
			Query: []Param{{Name: "base_rev", In: "query", Type: "integer", Required: true, Desc: "El `rev` que leíste."},
				{Name: "page_id", In: "query", Type: "string", Required: true, Desc: "El `id` que leíste."}},
			Desc: "Su texto queda en la papelera del proyecto hasta que se elimine." + rol},
		"GET " + w + "/pages/{slug}/history": {Tag: tWiki, Summary: "Historia de una página", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiRevisionJSON{}, Query: paged(),
			Desc: "De la más nueva a la más vieja, con quién y por qué; como mucho 30 por tanda."},
		"GET " + w + "/pages/{slug}/versions/{rev}": {Tag: tWiki, Summary: "Una versión de una página", Perm: authz.ProjectRead, Public: true, Resp: wikiVersionDocJSON{},
			Desc: "Con su texto, si se conserva (`kept`)."},
		"GET " + w + "/pages/{slug}/compare": {Tag: tWiki, Summary: "Comparar dos versiones", Perm: authz.ProjectRead, Public: true, Resp: wikiCompareJSON{},
			Query: []Param{{Name: "from", In: "query", Type: "integer", Desc: "Versión de partida; sin esto, la anterior a `to`."}, {Name: "to", In: "query", Type: "integer", Desc: "Versión de llegada; sin esto, la vigente."}},
			Desc:  "Sin parámetros, lo que cambió la última versión. 404 `version_gone` si alguna ya no conserva su texto; 422 si se pide la anterior a la primera."},
		"POST " + w + "/pages/{slug}/restore": {Tag: tWiki, Summary: "Volver a una versión", Perm: authz.ProjectLand, Body: wikiRestoreIn{}, Resp: wikiDocJSON{},
			Desc: "Crea una versión nueva con el texto de `rev`. `page_id` y `base_rev` como al editar." + rol},
		"POST " + w + "/pages/{slug}/relink": {Tag: tWiki, Summary: "Actualizar los enlaces a una página", Perm: authz.ProjectLand, Resp: wikiRelinkJSON{},
			Desc: "Cambia, en las páginas que todavía usan una dirección anterior de esta, sus enlaces por la de ahora; cada una gana una versión. Sin cuerpo. Si un tope corta a medias, lo cambiado se queda y repetir sigue. 409 si la página está oculta por moderación." + rol},
		"POST " + w + "/import": {Tag: tWiki, Summary: "Traer páginas de un zip", Perm: authz.ProjectLand, Upload: "application/zip", Resp: wikiImportJSON{},
			Desc: "El cuerpo es un zip de hasta 16 MiB con páginas en Markdown (la carpeta de una wiki de GitHub clonada, o la que se baja de aquí) y sus imágenes (PNG, JPEG, WebP o GIF). Las subcarpetas quedan en el título (`carpeta / página`). Una página que ya existe no se toca; lo demás no entra y la respuesta lo dice. 422 si el zip no vale." + rol},
		"GET " + w + "/zip": {Tag: tWiki, Summary: "Llevarse la wiki en un zip", Perm: authz.ProjectRead, Public: true, Download: "application/zip",
			Desc: "Cada página como `<dirección>.md` y las imágenes en la ruta que usan las páginas. Sin las ocultas por moderación ni la historia."},
		"GET " + w + "/deleted": {Tag: tWiki, Summary: "Páginas borradas", Perm: authz.ProjectLand, List: true, Resp: wikiDeletedJSON{}, Query: paged(),
			Desc: "Las borradas que puedes restaurar, de la última a la primera: las que borró tu cuenta y, si mantienes el proyecto, todas." + rol},
		"POST " + w + "/deleted/{id}/restore": {Tag: tWiki, Summary: "Restaurar una página borrada", Perm: authz.ProjectLand, Resp: wikiDocJSON{},
			Desc: "Vuelve con su historia. `id` es el de `GET …/wiki/deleted` (o el `id` que tenía la página). Si otra tomó su dirección, vuelve con un final en la suya: su `slug` lo dice. Sin cuerpo." + rol},
		"GET " + w + "/search": {Tag: tWiki, Summary: "Buscar en la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiHitJSON{},
			Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "De 2 a 100 caracteres, sin distinguir mayúsculas ni tildes; con varias palabras, las páginas que las tienen todas; entre comillas, la frase. Con menos de 2 no busca."}),
			Desc:  "En títulos y textos; como mucho 50 resultados."},
		"GET " + w + "/changes": {Tag: tWiki, Summary: "Cambios recientes de la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiChangeJSON{}, Query: paged(),
			Desc: "Los últimos 200 guardados de las páginas que hay, del más nuevo al más viejo. `prev` es la versión anterior de esa página (sin ella, se creó): con `rev` sirve para `compare`."},
		"GET " + w + "/pages/{slug}/backlinks": {Tag: tWiki, Summary: "Qué enlaza a una página de la wiki", Perm: authz.ProjectRead, Public: true, Resp: wikiBacklinksJSON{},
			Desc: "Las páginas cuyo texto lleva a esta, por su dirección de ahora o por una anterior."},
		"GET " + w + "/broken-links": {Tag: tWiki, Summary: "Enlaces rotos de la wiki", Perm: authz.ProjectRead, Public: true, Resp: wikiBrokenJSON{},
			Desc: "Los enlaces de las páginas que no llevan a ninguna parte: una página que no existe, una imagen que ya no está o una ruta mal escrita. No mira los enlaces a otras webs ni la sección de un `#`. Se revisan hasta 8 MiB de texto (`checked` de `total` páginas) y van hasta 500 (`more`)."},
		"GET " + w + "/images": {Tag: tWiki, Summary: "Imágenes de la wiki", Perm: authz.ProjectRead, Public: true, List: true, Resp: wikiImageJSON{}, Query: paged(),
			Desc: "Las más nuevas primero. `markdown` es lo que se escribe en una página para enseñarla."},
		"POST " + w + "/images": {Tag: tWiki, Summary: "Subir una imagen", Perm: authz.ProjectLand, Body: wikiImageIn{}, Resp: wikiImageJSON{}, Status: 201,
			Desc: "JPG, PNG, WebP o GIF de hasta 4 MB en `content_base64`; se recodifica sin metadatos." + rol},
		"GET " + w + "/images/{id}": {Tag: tWiki, Summary: "Descargar una imagen", Perm: authz.ProjectRead, Public: true, Download: "image/*",
			Desc: "La que una página nombra como `-/imagen/{id}`. Una oculta por moderación no sale."},
		"DELETE " + w + "/images/{id}": {Tag: tWiki, Summary: "Borrar una imagen", Perm: authz.ProjectLand, NoContent: true,
			Desc: "Se borra de verdad y no se deshace: lo hace una persona. La borra quien la subió, mientras pueda editar la wiki, o quien mantiene el proyecto. A un agente, 403 `people_only`."},
	} {
		docs[k] = v
	}
}
