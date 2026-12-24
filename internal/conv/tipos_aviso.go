package conv

// Los tipos con los que se filtra «Para mirar»: web, API, `jh` y /mcp.

// NoticeTypes son los tipos, en el orden de las pestañas.
var NoticeTypes = []struct{ Key, Label string }{
	{"aprobacion", "Aprobaciones"},
	{"decision", "Decisiones"},
	{"incidente", "Incidentes"},
	{"reversion", "Reversiones"},
	{"reparo", "Reparos"},
	{"parado", "Parados"},
	{"atascado", "Atascados"},
	{"enjambre-atascado", "Alertas del enjambre"},
	{"dependencia", "Dependencias"},
	{"analisis-grave", "Análisis"},
	{"regla-saltada", "Reglas saltadas"},
	{"pase", "Pases"},
	{"pregunta", "Preguntas"},
	{"tope-agente", "Paradas de agentes"}, // topes y también paradas y pausas de una persona
	{"agente-atascado", "Agentes atascados"},
	{"presupuesto", "Presupuesto"},
	{"mencion", "Menciones"},
	{"revision", "Revisiones"},
	{"propuesta", "Propuestas"},
	{"discusion", "Discusiones"},
	{"despliegue", "Despliegues"},
	{"tarea", "Tareas"},
	{"solicitud-app", "Solicitudes"},
	{"issue", "Issues"},
	{"filtro", "Filtros"},
	{"espacio", "Espacio"},
	{"clave", "Claves"},
	{"caducidad", "Caducidades"},
	{"visibilidad", "Visibilidad"},
	{"primera-contribucion", "En espera"},
}

// NoticeType lleva el tipo de un aviso (de jighub o de la conversación) al tipo del filtro.
func NoticeType(kind string) string {
	switch kind {
	case "mencion", "mention", "reply", "ref", NoticePurgeRequest, NoticePurgeConfirm:
		return "mencion"
	case "review", "review_ok", "review_request":
		return "revision"
	case "assigned", "closed", "reopened", "unblocked", "subs_done", "sub_replaced", "dep_removed", "stale", "repeticion", "regla", "cola-agentes", "apartada", NoticeWelcome:
		return "issue"
	case NoticeFollowComment, NoticeFollowVersion, NoticeFollowMerged, NoticeFollowClosed,
		NoticeFollowApproved, NoticeFollowChanges, "afecta-fuera", "wiki-sugerencia":
		return "propuesta"
	case NoticeDiscussionFollow, NoticeAnswerAccepted, NoticeAnnouncement:
		return "discusion"
	case "tarea-espera", "tarea-fallo":
		return "tarea"
	case "reparacion":
		return "reversion" // mismo filtro: son roturas del tronco
	}
	return kind
}
