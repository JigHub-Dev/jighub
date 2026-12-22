package api

import "jighub/internal/authz"

// Documentación OpenAPI de los votos de discusión (discusiones.go). Va en su propio archivo y se registra en la tabla `docs` y en las
// etiquetas al arrancar, como la de los tableros, para no tocar el archivo común.

const tDiscs = "Discusiones"

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tDiscs, "Votos a favor de las discusiones de un proyecto. Solo votan personas."}, last)
	for k, v := range map[string]opDoc{
		"POST " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Votar a favor de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Pone el voto a favor de quien llama en la discusión `{number}`. Es idempotente: repetirlo no suma (`changed` dice si algo cambió) y `votes` es el total. **Solo votan personas**: un agente recibe 403 `forbidden` (vota la persona que lo dirige). Pasa por la misma puerta que comentar: un bloqueo del proyecto, el interruptor general o un límite de interacción responden 403 con su código (`blocked_in_project`, `participation_closed`, `interaction_limited`); una discusión bloqueada, 403 `locked`. Sin discusiones activadas, o si la discusión está oculta y quien llama no modera, 404. Votar no avisa al autor."},
		"DELETE " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Quitar el voto de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Quita solo el voto de quien llama. Quitar uno que no estaba no falla: `changed` es `false`. Quitar el propio no pasa por los límites ni por el bloqueo de la discusión, como en la web; un agente recibe 403."},
	} {
		docs[k] = v
	}
}
