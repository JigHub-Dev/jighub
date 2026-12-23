package api

import "jighub/internal/authz"

// Documentación OpenAPI de duplicados.go.

func init() {
	docs["GET "+projectGroup+"/possible-duplicates"] = opDoc{Tag: tCommunity, Summary: "Posibles duplicados de un título", Public: true, Perm: authz.ProjectRead, Resp: duplicatesJSON{},
		Query: []Param{{Name: "title", In: "query", Type: "string", Desc: "El título que se va a usar (hasta 200 caracteres)."},
			{Name: "kind", In: "query", Type: "string", Desc: "`issue` (por defecto) o `discussion`.", Enum: []string{"issue", "discussion"}}},
		Desc: "Los issues o las discusiones del proyecto, abiertos o cerrados, cuyo título comparte las palabras que pesan (hasta 5, el más parecido primero). Conviene mirarlos antes de abrir otro."}
}
