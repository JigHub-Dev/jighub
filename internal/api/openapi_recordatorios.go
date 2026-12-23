package api

import "jighub/internal/authz"

// Documentación OpenAPI de «Recordármelo» (recordatorios.go).
func init() {
	names := map[string]string{"issue": "un issue", "proposal": "una propuesta", "discussion": "una discusión"}
	for kind, base := range summaryBases {
		b, of := base+"/reminder", names[kind]
		docs["GET "+b] = opDoc{Tag: tCommunity, Summary: "Mi recordatorio de " + of, Perm: authz.ProjectRead, Resp: reminderJSON{}, Desc: "`at` es null si no hay ninguno por venir."}
		docs["PUT "+b] = opDoc{Tag: tCommunity, Summary: "Recordarme " + of, Perm: authz.ProjectRead, Body: reminderIn{}, Resp: reminderJSON{},
			Desc: "`when` es `1h`, `manana`, `semana`, `AAAA-MM-DD` (a las 9) o RFC 3339, de aquí a un año. Sustituye el que hubiera y aparece en «Para mirar» a esa hora. Con el token de un agente es para su responsable."}
		docs["DELETE "+b] = opDoc{Tag: tCommunity, Summary: "Quitar mi recordatorio de " + of, Perm: authz.ProjectRead, NoContent: true}
	}
}
