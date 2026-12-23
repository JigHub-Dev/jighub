package mcpsrv

// La cola de «qué me toca revisar, por orden»: GET /api/v1/user/review-queue, con sus permisos. Títulos, notas y nombres son texto
// ajeno.

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reviewQueueInput struct {
	Only string `json:"only,omitempty" jsonschema:"un motivo: aprobacion, despliegue, cambios_tras_veto, pedida, cambio, desde_mi_revision, puedes_unir; con all, también pregunta, siguio_sin_respuesta, retenido, guion, freno, intentos, sin_agente, pasado, atascado, ofrecimiento, sugerencia, reporte, apelacion"`
	All  bool   `json:"all,omitempty" jsonschema:"todo lo que espera por la persona y puede resolver, no solo revisar; lo más parado primero"`
	textInput
	restInput // corte.go
}

func registerReviewQueue(srv *mcp.Server, s *session) {
	add(srv, "review_queue", "Qué me toca revisar", "Lo que espera tu revisión, lo más urgente primero: aprobaciones (solo personas), versiones nuevas donde pediste cambios, revisiones pedidas y lo que puedes unir. Con all, todo lo que espera por la persona (un agente no lo ve).", true, s.reviewQueue)
}

// reviewQueueWhy dice en palabras el motivo de cada fila.
var reviewQueueWhy = map[string]string{
	"aprobacion":           "espera tu aprobación",
	"despliegue":           "espera el visto bueno, que se da en la web",
	"cambios_tras_veto":    "pediste cambios y hay versión nueva",
	"pedida":               "te pidieron revisarla",
	"cambio":               "te pidieron revisar el cambio",
	"desde_mi_revision":    "cambió desde tu revisión",
	"puedes_unir":          "puedes revisarla y unirla",
	"pregunta":             "un agente espera tu respuesta",
	"retenido":             "retenido, hay que decidirlo",
	"guion":                "un guion espera tu aprobación",
	"freno":                "hay un freno puesto",
	"intentos":             "agotó sus intentos",
	"sin_agente":           "ningún agente de los que piden puede tomarlo",
	"pasado":               "pasó su tope de tokens declarados o de tiempo",
	"atascado":             "tu agente dice que está atascado",
	"ofrecimiento":         "se ofrece a ayudar y no está decidido",
	"sugerencia":           "sugerencia a la wiki sin decidir",
	"reporte":              "reporte sin resolver",
	"apelacion":            "apelación sin resolver",
	"siguio_sin_respuesta": "preguntó, nadie contestó a tiempo y siguió con lo anunciado",
}

// soloEnTodo son los motivos que solo salen con all: se dicen con su dirección.
var soloEnTodo = map[string]bool{"pregunta": true, "retenido": true, "guion": true, "freno": true, "intentos": true, "sin_agente": true, "pasado": true, "siguio_sin_respuesta": true, "atascado": true,
	"ofrecimiento": true, "sugerencia": true, "reporte": true, "apelacion": true}

func (s *session) reviewQueue(ctx context.Context, in reviewQueueInput) (string, error) {
	path, q := "/api/v1/user/review-queue", url.Values{}
	if in.Only != "" {
		q.Set("only", in.Only)
	}
	if in.All {
		q.Set("scope", "all")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var d struct {
		Items []struct {
			Kind        string `json:"kind"`
			Org         string `json:"org"`
			Project     string `json:"project"`
			Number      int    `json:"number"`
			Change      uint64 `json:"change"`
			Approval    string `json:"approval"`
			Deployment  string `json:"deployment"`
			Environment string `json:"environment"`
			Trunk       string `json:"trunk"`
			Title       string `json:"title"`
			Author      string `json:"author"`
			RequestedBy string `json:"requested_by"`
			Note        string `json:"note"`
			Version     int    `json:"version"`
			SeenVersion int    `json:"seen_version"`
			URL         string `json:"url"`
			Findings    int    `json:"findings"`
			Severe      int    `json:"severe_findings"`
			Unmet       int    `json:"unmet_thresholds"`
			Failed      int    `json:"failed_tests"`
		} `json:"items"`
		Truncated  bool `json:"truncated"`
		Incomplete bool `json:"incomplete"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Items) == 0 {
		if in.All {
			t.line("No hay nada esperando por ti.")
		} else {
			t.line("No te toca revisar nada.")
		}
	}
	for i, it := range d.Items {
		where := it.Org + "/" + it.Project
		if it.Project == "" {
			where = "tu cuenta"
		}
		switch {
		case soloEnTodo[it.Kind]:
			t.line("%d. %s: %s. %s", i+1, where, reviewQueueWhy[it.Kind], t.inline(it.URL, 300))
		case it.Deployment != "":
			t.line("%d. %s: despliegue de @%d en %s (%s), %s.", i+1, where, it.Change, t.inline(it.Environment, 60), it.Deployment, reviewQueueWhy[it.Kind])
		case it.Approval != "":
			t.line("%d. %s: aprobación %s, %s.", i+1, where, it.Approval, reviewQueueWhy[it.Kind])
		case it.Change != 0:
			t.line("%d. %s: cambio @%d, %s.", i+1, where, it.Change, reviewQueueWhy[it.Kind])
		default:
			t.line("%d. %s: propuesta #%d, %s.", i+1, where, it.Number, reviewQueueWhy[it.Kind])
		}
		if it.Failed > 0 {
			t.line("Pruebas que fallan: %d (test_results las enseña).", it.Failed)
		}
		if it.Findings > 0 {
			t.line("Análisis: %d resultados, %d graves (analysis_results los enseña).", it.Findings, it.Severe)
		}
		if it.Unmet > 0 {
			t.line("Análisis: umbrales sin cumplir: %d (get_review con missing dice cuáles).", it.Unmet)
		}
		if it.SeenVersion > 0 && it.SeenVersion < it.Version {
			t.line("Miraste la versión %d y va por la %d.", it.SeenVersion, it.Version)
		}
		t.open()
		if it.Title != "" {
			t.line("%s", t.inline(it.Title, 200))
		}
		if it.Trunk != "" {
			t.line("tronco %s", t.inline(it.Trunk, 80))
		}
		if it.Author != "" {
			t.line("de @%s", t.inline(it.Author, 80))
		}
		if it.RequestedBy != "" {
			t.line("pedida por @%s", t.inline(it.RequestedBy, 80))
		}
		t.markdown(it.Note, 500)
		t.close()
	}
	if d.Truncated {
		t.line("Hay más de lo que cabe: al resolver lo de arriba aparece el resto.")
	}
	if d.Incomplete {
		t.line("jig no contestó por algún proyecto: puede faltar alguna aprobación.")
	}
	return t.finish(), nil
}
