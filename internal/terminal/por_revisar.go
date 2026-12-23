package terminal

// `jh por-revisar`: la cola de «qué me toca revisar, por orden» (GET /api/v1/user/review-queue).

import (
	"net/url"
	"strconv"
	"time"
)

func ordenesPorRevisar() []orden {
	return []orden{
		// antes que «por-revisar»: la primera que casa gana
		{ruta: "por-revisar quitarme", args: "<org/proyecto> <N|@N>", n: 2, hacer: (*peticion).porRevisarQuitarme,
			ayuda: "Quítate de una revisión que te pidieron y no te toca: el número de la propuesta o el cambio @N."},
		{ruta: "por-revisar", opts: "[--solo MOTIVO] [--todo]", valores: []string{"solo"}, marcas: []string{"todo"}, hacer: (*peticion).porRevisar,
			ayuda: "Qué te toca revisar, lo que más urge primero. MOTIVO: aprobacion, despliegue, cambios_tras_veto, pedida, cambio, desde_mi_revision o puedes_unir.\nCon --todo, todo lo que espera por ti y puedes resolver, lo que lleva más tiempo parado primero; añade los motivos pregunta, siguio_sin_respuesta, retenido, guion, freno, intentos, sin_agente, pasado, atascado, ofrecimiento, sugerencia, reporte y apelacion."},
	}
}

type porRevisarAPI struct {
	Items []struct {
		Kind        string    `json:"kind"`
		Org         string    `json:"org"`
		Project     string    `json:"project"`
		Number      int       `json:"number"`
		Change      uint64    `json:"change"`
		Approval    string    `json:"approval"`
		Deployment  string    `json:"deployment"`
		Environment string    `json:"environment"`
		Trunk       string    `json:"trunk"`
		Title       string    `json:"title"`
		Author      string    `json:"author"`
		RequestedBy string    `json:"requested_by"`
		Note        string    `json:"note"`
		Since       time.Time `json:"since"`
		Version     int       `json:"version"`
		SeenVersion int       `json:"seen_version"`
		URL         string    `json:"url"`
		Findings    int       `json:"findings"`
		Severe      int       `json:"severe_findings"`
		Unmet       int       `json:"unmet_thresholds"`
		Failed      int       `json:"failed_tests"`
	} `json:"items"`
	Truncated  bool `json:"truncated"`
	Incomplete bool `json:"incomplete"`
}

var motivoPorRevisar = map[string]string{
	"aprobacion":           "espera tu aprobación",
	"despliegue":           "espera tu visto bueno (en la web)",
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

// motivoSoloEnTodo son los motivos que solo salen con --todo: se pintan con su dirección.
var motivoSoloEnTodo = map[string]bool{"pregunta": true, "retenido": true, "guion": true, "freno": true, "intentos": true, "sin_agente": true, "pasado": true, "siguio_sin_respuesta": true, "atascado": true,
	"ofrecimiento": true, "sugerencia": true, "reporte": true, "apelacion": true}

func (p *peticion) porRevisar() error {
	q := url.Values{}
	if solo := p.valores["solo"]; solo != "" {
		q.Set("only", solo)
	}
	if p.marcas["todo"] {
		q.Set("scope", "all")
	}
	return leer(p, "/api/v1/user/review-queue", q, p.pintarPorRevisar)
}

func (p *peticion) pintarPorRevisar(d porRevisarAPI) {
	if len(d.Items) == 0 {
		if p.marcas["todo"] {
			p.di("No hay nada esperando por ti.")
		} else {
			p.di("No te toca revisar nada.")
		}
	}
	for _, it := range d.Items {
		donde := linea(it.Org + "/" + it.Project)
		if it.Project == "" {
			donde = "tu cuenta"
		}
		if motivoSoloEnTodo[it.Kind] {
			p.di("%s", partes(donde, motivoPorRevisar[it.Kind], linea(it.Title), desde(it.Since)))
			p.di("  %s", linea(it.URL))
			continue
		}
		var que, extra string
		switch {
		case it.Deployment != "":
			que, extra = "@"+strconv.FormatUint(it.Change, 10)+" en "+linea(it.Environment), linea(it.Deployment)
		case it.Approval != "":
			que = linea(it.Approval)
			if it.Trunk != "" {
				extra = "tronco " + linea(it.Trunk)
			}
		case it.Change != 0:
			que = "@" + strconv.FormatUint(it.Change, 10)
		default:
			que = "#" + strconv.Itoa(it.Number)
			if it.SeenVersion > 0 && it.SeenVersion < it.Version {
				extra = "miraste la versión " + strconv.Itoa(it.SeenVersion) + " y va por la " + strconv.Itoa(it.Version)
			}
		}
		autor, pidio := "", ""
		if it.Author != "" {
			autor = "de " + arroba(it.Author)
		}
		if it.RequestedBy != "" {
			pidio = "pedida por " + arroba(it.RequestedBy)
		}
		p.di("%s", partes(donde, que, motivoPorRevisar[it.Kind], linea(it.Title), autor, pidio, extra, fecha(it.Since)))
		if it.Failed > 0 {
			p.di("  Pruebas que fallan: %d (jh analisis pruebas las enseña).", it.Failed)
		}
		if it.Findings > 0 {
			p.di("  Análisis: %d resultados, %d graves.", it.Findings, it.Severe)
		}
		if it.Unmet > 0 {
			p.di("  Análisis: umbrales sin cumplir: %d (jh propuesta falta dice cuáles).", it.Unmet)
		}
		p.cuerpo(it.Note)
	}
	if d.Truncated {
		p.di("Hay más de lo que cabe: al resolver lo de arriba aparece el resto.")
	}
	if d.Incomplete {
		p.di("jig no contestó por algún proyecto: puede faltar alguna aprobación.")
	}
}
