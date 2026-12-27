package conv

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Los tipos con los que se filtra «Avisos»: web, API, `jh` y /mcp.

// NoticeTypes son los tipos, en el orden de las pestañas.
var NoticeTypes = []struct{ Key, Label string }{
	{"aprobacion", "Aprobaciones"},
	{"decision", "Decisiones"},
	{"incidente", "Incidentes"},
	{"reversion", "Reversiones"},
	{"reparo", "Reparos"},
	{"parado", "Parados"},
	{"atascado", "Atascados"},
	{"enjambre-atascado", textos.IssuesDConvAvisoEnjambre.En(idioma.ES)},
	{"dependencia", textos.IssuesDConvAvisoDependencias.En(idioma.ES)},
	{"analisis-grave", textos.IssuesDConvAvisoAnalisis.En(idioma.ES)},
	{"regla-saltada", textos.IssuesDConvAvisoReglas.En(idioma.ES)},
	{"pase", textos.IssuesDConvAvisoPases.En(idioma.ES)},
	{"pregunta", textos.IssuesDConvAvisoPreguntas.En(idioma.ES)},
	{"tope-agente", textos.IssuesDConvAvisoParadas.En(idioma.ES)}, // topes y también paradas y pausas de una persona
	{"agente-atascado", textos.IssuesDConvAvisoAtascados.En(idioma.ES)},
	{"presupuesto", textos.IssuesDConvAvisoPresupuesto.En(idioma.ES)},
	{"mencion", textos.IssuesDConvAvisoMenciones.En(idioma.ES)},
	{"revision", textos.IssuesDConvAvisoRevisiones.En(idioma.ES)},
	{"propuesta", textos.IssuesDConvAvisoPropuestas.En(idioma.ES)},
	{"discusion", textos.IssuesDConvAvisoDiscusiones.En(idioma.ES)},
	{"despliegue", textos.IssuesDConvAvisoDespliegues.En(idioma.ES)},
	{"tarea", textos.IssuesDConvAvisoTareas.En(idioma.ES)},
	{"solicitud-app", textos.IssuesDConvAvisoSolicitudes.En(idioma.ES)},
	{"issue", textos.IssuesDConvAvisoIssues.En(idioma.ES)},
	{"filtro", textos.IssuesDConvAvisoFiltros.En(idioma.ES)},
	{"espacio", textos.IssuesDConvAvisoEspacio.En(idioma.ES)},
	{"clave", textos.IssuesDConvAvisoClaves.En(idioma.ES)},
	{"caducidad", textos.IssuesDConvAvisoCaducidades.En(idioma.ES)},
	{"visibilidad", textos.IssuesDConvAvisoVisibilidad.En(idioma.ES)},
	{"primera-contribucion", textos.IssuesDConvAvisoEspera.En(idioma.ES)},
}

var noticeTypeNames = map[string]idioma.Texto{
	"aprobacion":           textos.AvisosTipoAprobaciones,
	"decision":             textos.AvisosTipoDecisiones,
	"incidente":            textos.AvisosTipoIncidentes,
	"reversion":            textos.AvisosTipoReversiones,
	"reparo":               textos.AvisosTipoReparos,
	"parado":               textos.AvisosTipoParados,
	"atascado":             textos.AvisosTipoAtascados,
	"enjambre-atascado":    textos.IssuesDConvAvisoEnjambre,
	"dependencia":          textos.IssuesDConvAvisoDependencias,
	"analisis-grave":       textos.IssuesDConvAvisoAnalisis,
	"regla-saltada":        textos.IssuesDConvAvisoReglas,
	"pase":                 textos.IssuesDConvAvisoPases,
	"pregunta":             textos.IssuesDConvAvisoPreguntas,
	"tope-agente":          textos.IssuesDConvAvisoParadas,
	"agente-atascado":      textos.IssuesDConvAvisoAtascados,
	"presupuesto":          textos.IssuesDConvAvisoPresupuesto,
	"mencion":              textos.IssuesDConvAvisoMenciones,
	"revision":             textos.IssuesDConvAvisoRevisiones,
	"propuesta":            textos.IssuesDConvAvisoPropuestas,
	"discusion":            textos.IssuesDConvAvisoDiscusiones,
	"despliegue":           textos.IssuesDConvAvisoDespliegues,
	"tarea":                textos.IssuesDConvAvisoTareas,
	"solicitud-app":        textos.IssuesDConvAvisoSolicitudes,
	"issue":                textos.IssuesDConvAvisoIssues,
	"filtro":               textos.IssuesDConvAvisoFiltros,
	"espacio":              textos.IssuesDConvAvisoEspacio,
	"clave":                textos.IssuesDConvAvisoClaves,
	"caducidad":            textos.IssuesDConvAvisoCaducidades,
	"visibilidad":          textos.IssuesDConvAvisoVisibilidad,
	"primera-contribucion": textos.IssuesDConvAvisoEspera,
}

// NoticeTypeName es el nombre de un tipo del filtro en el idioma de ctx; vacío si no es de la lista.
func NoticeTypeName(ctx context.Context, key string) string {
	if t, ok := noticeTypeNames[key]; ok {
		return t.T(ctx)
	}
	return ""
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
