package vrevision

import (
	"jighub/internal/porrevisar"
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// PorRevisarRow es una fila lista para pintar.
type PorRevisarRow struct {
	Kind, Why, Title, Href, Project, ProjectHref, Meta string
	// Decline es a dónde se manda «No me toca» (vacío si no te lo pidieron); DeclineField y DeclineValue, qué.
	Decline, DeclineField, DeclineValue string
	// Prop es la propuesta de la fila (0: no es una o ya van bastantes), para la señal de cambios debajo; Base, su proyecto.
	Prop int
	Base string
	// ErrandTo y Agent son el formulario de recado de un agente que dice estar atascado (vacíos si quien mira no puede mandarlo).
	ErrandTo, Agent string
}

// PorRevisarVM es el dato de `/por-revisar`.
type PorRevisarVM struct {
	Page       vbase.Page
	All        bool   // «todo lo que espera de mí», no solo revisar
	Only       string // el tipo filtrado; vacío, todos
	Counts     map[string]int
	Total      int
	Rows       []PorRevisarRow
	Truncated  bool
	Incomplete bool
}

// porRevisarLabels es cómo se llama cada tipo en el filtro.
var PorRevisarLabels = map[string]string{
	porrevisar.KindApproval:   "Aprobaciones",
	porrevisar.KindDeploy:     "Despliegues",
	porrevisar.KindVeto:       "Pediste cambios",
	porrevisar.KindAsked:      "Te lo pidieron",
	porrevisar.KindChange:     "Cambios @N",
	porrevisar.KindSince:      "Cambió desde tu revisión",
	porrevisar.KindFree:       "Puedes unir",
	porrevisar.KindQuestion:   "Preguntas",
	porrevisar.KindProceeded:  "Siguieron sin respuesta",
	porrevisar.KindHeld:       "Retenidos",
	porrevisar.KindScript:     "Guiones",
	porrevisar.KindBrake:      "Frenos",
	porrevisar.KindTries:      "Intentos agotados",
	porrevisar.KindNoAgent:    "Sin agente",
	porrevisar.KindCapped:     "Pasadas de tope",
	porrevisar.KindSaysStuck:  "Agentes atascados",
	porrevisar.KindHelpOffer:  "Ofrecimientos de ayuda",
	porrevisar.KindSuggestion: "Sugerencias a la wiki",
	porrevisar.KindReport:     "Reportes",
	porrevisar.KindAppeal:     "Apelaciones",
}

// porRevisarWhy dice en cada fila por qué está en la cola.
var PorRevisarWhy = map[string]string{
	porrevisar.KindApproval:   "Espera tu aprobación",
	porrevisar.KindDeploy:     "Despliegue que espera tu visto bueno",
	porrevisar.KindVeto:       "Pediste cambios y hay versión nueva",
	porrevisar.KindAsked:      "Te pidieron revisarla",
	porrevisar.KindChange:     "Te pidieron revisar el cambio",
	porrevisar.KindSince:      "Cambió desde tu revisión",
	porrevisar.KindFree:       "Puedes revisarla y unirla",
	porrevisar.KindQuestion:   "Un agente espera tu respuesta",
	porrevisar.KindProceeded:  "Nadie contestó a tiempo y siguió con lo anunciado: míralo o corrígelo",
	porrevisar.KindHeld:       "Retenido: hay que decidirlo",
	porrevisar.KindScript:     "Guion que espera tu aprobación",
	porrevisar.KindBrake:      "Freno puesto",
	porrevisar.KindTries:      "Agotó sus intentos",
	porrevisar.KindNoAgent:    "Ningún agente de los que piden puede tomarlo",
	porrevisar.KindCapped:     "Pasó su tope de tokens o de tiempo",
	porrevisar.KindSaysStuck:  "Tu agente dice que está atascado",
	porrevisar.KindHelpOffer:  "Se ofrece a ayudar: hay que decidirlo",
	porrevisar.KindSuggestion: "Sugerencia a la wiki sin decidir",
	porrevisar.KindReport:     "Reporte sin resolver",
	porrevisar.KindAppeal:     "Apelación sin resolver",
}

// porRevisarURL es la dirección de una vista de la página.
func porRevisarURL(all bool, kind string) string {
	q := url.Values{}
	if all {
		q.Set("de", "todo")
	}
	if kind != "" {
		q.Set("ver", kind)
	}
	if len(q) == 0 {
		return "/por-revisar"
	}
	return "/por-revisar?" + q.Encode()
}

// porRevisarKinds son los tipos con alguna fila, en orden de urgencia: los botones del filtro.
func porRevisarKinds(counts map[string]int, all bool) []string {
	kinds := porrevisar.Kinds
	if all {
		kinds = porrevisar.WaitingKinds
	}
	var out []string
	for _, k := range kinds {
		if counts[k] > 0 {
			out = append(out, k)
		}
	}
	return out
}
