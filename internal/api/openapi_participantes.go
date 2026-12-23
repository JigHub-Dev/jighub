package api

import "jighub/internal/authz"

// Documentación OpenAPI de los participantes de una conversación (participantes.go).
func init() {
	names := map[string]string{"issue": "un issue", "proposal": "una propuesta", "discussion": "una discusión"}
	for kind, base := range summaryBases {
		docs["GET "+base+"/participants"] = opDoc{Tag: tCommunity, Summary: "Quién participa en " + names[kind], Perm: authz.ProjectRead, Resp: participantsJSON{},
			Desc: "Quien la abrió, quien comentó (sin contar lo borrado ni lo oculto) y, en una propuesta, quien dio un veredicto."}
	}
}
