package api

import "jighub/internal/authz"

// Documentación OpenAPI del comentario fijado (fijados.go).
func init() {
	names := map[string]string{"issue": "un issue", "proposal": "una propuesta", "discussion": "una discusión"}
	for kind, base := range summaryBases {
		b, of := base+"/pin", names[kind]
		docs["GET "+b] = opDoc{Tag: tCommunity, Summary: "Comentario fijado de " + of, Perm: authz.ProjectRead, Resp: pinStateJSON{}, Desc: "`pin` es null si no hay uno que enseñar."}
		docs["PUT "+b] = opDoc{Tag: tCommunity, Summary: "Fijar un comentario de " + of, Perm: authz.ProjectLand, Body: pinIn{}, Resp: pinStateJSON{},
			Desc: "Sustituye el que hubiera. No se fija uno borrado, oculto o pendiente, ni la descripción."}
		docs["DELETE "+b] = opDoc{Tag: tCommunity, Summary: "Quitar el comentario fijado de " + of, Perm: authz.ProjectLand, NoContent: true}
	}
}
