package api

import "jighub/internal/authz"

// Documentación OpenAPI de un archivo como queda con la propuesta (propuestas_archivo.go).

func init() {
	docs["GET "+projectGroup+"/proposals/{number}/file"] = opDoc{Tag: tProps, Summary: "Un archivo como queda con la propuesta", Perm: authz.ProjectRead, Resp: propFileJSON{},
		Query: []Param{pPath, {Name: "format", In: "query", Type: "string", Enum: []string{"json", "raw"}, Desc: "`raw` devuelve los bytes tal cual."},
			{Name: "on_tip", In: "query", Type: "boolean", Desc: "El archivo ya mezclado con la punta de ahora (`base_tx` es esa punta), para resolver un choque y subirlo."}},
		Desc: "El archivo `path` entero como lo deja la versión actual (`version`), hecha sobre `base_tx`. Pide token. En JSON hasta 2 MiB (422 `too_large`: pídelo con `format=raw`); lo que no es texto va en base64. Un archivo que la versión no toca, borra o lleva a otra ruta: 404 `not_found` diciendo cuál de las tres. Si se borró la copia guardada, 410 `gone`. Con `on_tip=true`, lo que cambiaron los dos en las mismas líneas va entre marcas (`marked`), lo renombrado en el tronco sale con su nombre nuevo (`moved_from` el de antes), y lo que no se puede juntar (binarios, borrados en el tronco) es 422 `invalid`."}
}
