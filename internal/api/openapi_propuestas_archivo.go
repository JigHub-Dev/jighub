package api

import "jighub/internal/authz"

// Documentación OpenAPI de un archivo como queda con la propuesta (propuestas_archivo.go).

func init() {
	docs["GET "+projectGroup+"/proposals/{number}/file"] = opDoc{Tag: tProps, Summary: "Un archivo como queda con la propuesta", Perm: authz.ProjectRead, Resp: propFileJSON{},
		Query: []Param{pPath, {Name: "format", In: "query", Type: "string", Enum: []string{"json", "raw"}, Desc: "`raw` devuelve los bytes tal cual."}},
		Desc:  "El archivo `path` entero como lo deja la versión actual (`version`), hecha sobre `base_tx`. Pide token. En JSON hasta 2 MiB (422 `too_large`: pídelo con `format=raw`); lo que no es texto va en base64. Un archivo que la versión no toca, borra o lleva a otra ruta: 404 `not_found` diciendo cuál de las tres. Si se borró la copia guardada, 410 `gone`."}
}
