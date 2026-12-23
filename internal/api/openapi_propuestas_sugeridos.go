package api

import "jighub/internal/authz"

// Documentación OpenAPI de los revisores sugeridos (propuestas_sugeridos.go).

func init() {
	docs["GET "+projectGroup+"/proposals/{number}/suggested-reviewers"] = opDoc{Tag: tProps, Summary: "A quién pedirle la revisión (CODEOWNERS y autoría)", Perm: authz.ProjectLand, Resp: suggestedReviewersJSON{},
		Desc: "Los responsables que CODEOWNERS (leído de la base de la versión, no de lo propuesto) da a las rutas que toca la propuesta, quien más rutas tiene primero. `status` dice por qué no hace falta o no se puede pedírsela. `by_authorship` son además hasta 3 cuentas que escribieron (o responden por el agente que escribió) las líneas que la propuesta cambia, con el porqué en `reason`; solo salen las que tienen acceso para unir y a las que aún se les puede pedir: nunca quien la propuso ni quien responde por él, quien puso algo en ella o quien ya sale en `suggested`. Se miran como mucho 10 archivos (`authorship_partial` avisa). Solo sugiere: pedirla es `POST …/reviewers`. Lo ve quien puede pedir revisión (quien puede unir, o quien la propuso si es miembro)."}
}
