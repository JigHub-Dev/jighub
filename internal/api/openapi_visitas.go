package api

import "jighub/internal/authz"

// Documentación OpenAPI de lo nuevo desde la última visita (visitas.go).
func init() {
	names := map[string]string{"issue": "un issue", "proposal": "una propuesta", "discussion": "una discusión"}
	for kind, base := range summaryBases {
		b, of := base+"/visit", names[kind]
		docs["GET "+b] = opDoc{Tag: tCommunity, Summary: "Lo nuevo de " + of + " desde tu última visita", Perm: authz.ProjectRead, Resp: visitJSON{},
			Desc: "No mueve la marca. Sin visita previa no señala nada. No cuenta lo tuyo ni lo oculto."}
		docs["POST "+b] = opDoc{Tag: tCommunity, Summary: "Dar por visto " + of, Perm: authz.ProjectRead, NoContent: true}
	}
	docs["POST "+discussionsBase+"/visit-all"] = opDoc{Tag: tCommunity, Summary: "Dar por vistas todas las discusiones del proyecto", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Las que ya visitaste dejan de contar comentarios nuevos. Las que nunca abriste no señalan nada."}
}
