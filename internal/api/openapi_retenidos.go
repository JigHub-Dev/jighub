package api

import "jighub/internal/authz"

// Documentación OpenAPI del diff de un cambio retenido y de retirar el propio (retenidos.go).
func init() {
	docs["POST "+projectGroup+"/approvals/{id}/withdraw"] = opDoc{Tag: tVivo, Summary: "Retirar un cambio retenido propio", Perm: authz.ProjectPropose, Resp: decisionJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."}},
		Desc:  "Para el token de un **agente**: retira el cambio que él mismo dejó retenido (su propuesta, o el que entró su carril), para que no entre. No aprueba ni es una revisión. Lo de su responsable o lo de otro agente, 403 `not_yours`; también cualquier token de una persona, que retira con su sesión en la web. Repetirlo no cambia nada (`already: true`); si ya se decidió otra cosa, 409 `already_decided`. Queda en la auditoría a nombre del agente; por red, jig anota como `decided_by` a la persona de su token."}
	docs["GET "+projectGroup+"/approvals/{id}/diff"] = opDoc{Tag: tVivo, Summary: "Lo que cambiaría un cambio retenido", Perm: authz.ProjectRead, Resp: heldDiffJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."},
			{Name: "path", In: "query", Type: "string", Desc: "Solo un archivo."}},
		Desc: "Frente a la base con la que se hizo, para leerlo antes de que se decida. Solo miembros del proyecto. Las cadenas que parecen claves salen tapadas; un archivo sin texto dice por qué en `note`. `supported` en falso: el jigd no da el contenido. Leerlo no decide nada: aprobar y rechazar siguen siendo de una persona que no sea parte del cambio."}
}
