package api

import "jighub/internal/authz"

// Documentación OpenAPI de la actividad de un agente (agente_actividad.go).
func init() {
	const who = " La leen el propio agente; la persona que responde por él, con `account.sessions`; quien mantiene la organización " +
		"responsable, solo lo de ella; y quien es dueña de una organización (`org` y `org.audit.read`), solo lo de la suya. Solo sale " +
		"lo que quien pregunta puede leer hoy. A cualquier otra cuenta se le contesta 404, como si el agente no existiera."
	query := []Param{
		{Name: "from", In: "query", Type: "string", Desc: "Desde: una fecha (AAAA-MM-DD) o un instante RFC 3339. Por omisión, 7 días antes de `until`."},
		{Name: "until", In: "query", Type: "string", Desc: "Hasta; una fecha se incluye entera. Por omisión, ahora."},
		{Name: "days", In: "query", Type: "integer", Desc: "Sin `from`: cuántos días hacia atrás, contando hoy (1 a 366)."},
		{Name: "org", In: "query", Type: "string", Desc: "Solo lo de esa organización."},
		{Name: "project", In: "query", Type: "string", Desc: "Solo lo de ese proyecto (`org/proyecto`)."},
		{Name: "kind", In: "query", Type: "string", Desc: "Solo un tipo: cambio, propuesta, issue, discusion, comentario, ejecucion o auditoria."},
	}
	docs["GET /api/v1/agents/{handle}/activity"] = opDoc{Tag: tCuenta, Summary: "Qué ha hecho un agente", Perm: authz.AccountSessions,
		List: true, Resp: agentActionJSON{}, Query: paged(query...),
		Desc: "Sus acciones en el periodo, la más nueva primero: cambios, propuestas, issues, discusiones, comentarios, ejecuciones y " +
			"lo que dejó en la auditoría. Como mucho las 500 más nuevas; el resumen cuenta todas." + who}
	docs["GET /api/v1/agents/{handle}/activity/summary"] = opDoc{Tag: tCuenta, Summary: "Resumen de lo que hizo un agente",
		Perm: authz.AccountSessions, Resp: agentActivitySummaryJSON{}, Query: query,
		Desc: "Cuántas acciones de cada tipo y en cada proyecto, y los tokens que envió esos días." + who}
}
