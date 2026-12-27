package terminal

// Partir un trabajo en tareas de una vez (POST /issues/plan) y ver en qué van (GET /issues/{number}/plan).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/plantexto"
)

// maxPlan es lo que la API admite en un plan.
const maxPlan = 1 << 20

type planCreado struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Tasks  []struct {
		ID     string `json:"id"`
		Number int    `json:"number"`
		Queued bool   `json:"queued"`
	} `json:"tasks"`
}

type avancePlan struct {
	Total      int  `json:"total"`
	Done       int  `json:"done"`
	InProgress int  `json:"in_progress"`
	Blocked    int  `json:"blocked"`
	Failed     int  `json:"failed"`
	Pending    int  `json:"pending"`
	Discarded  int  `json:"discarded"`
	Truncated  bool `json:"truncated"`
	Paused     *struct {
		Number int    `json:"number"`
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"paused"`
	Tasks []struct {
		Number    int    `json:"number"`
		Title     string `json:"title"`
		State     string `json:"state"`
		BlockedBy []int  `json:"blocked_by"`
		Agent     string `json:"agent"`
		Tries     int    `json:"tries"`
		Saved     *struct {
			Done      string `json:"done"`
			Remaining string `json:"remaining"`
		} `json:"saved"`
		ClosedByTx uint64 `json:"closed_by_tx"`
	} `json:"tasks"`
}

var estadosDeTarea = map[string]string{
	"done": "hecha", "discarded": "descartada", "in_progress": "en curso", "blocked": "bloqueada", "failed": "fallada", "pending": "sin empezar",
}

func (p *peticion) issuePlan() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto, err := p.leerArchivo(p.args[1], maxPlan)
	if err != nil {
		return err
	}
	cuerpo, err := cuerpoDelPlan(texto, p.marcas["cola"])
	if err != nil {
		return err
	}
	// La clave sale de lo que se manda: repetir la orden tras un corte no crea el plan dos veces.
	suma := sha256.Sum256(cuerpo)
	cab := map[string]string{"Content-Type": "application/json", "Idempotency-Key": "plan-" + hex.EncodeToString(suma[:16])}
	datos, err := p.enviar(http.MethodPost, base+"/issues/plan", nil, cuerpo, cab)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(r planCreado) {
		p.di("Plan creado en #%d. %s", r.Number, linea(r.URL))
		for _, t := range r.Tasks {
			cola := ""
			if t.Queued {
				cola = p.tr(" (en la cola)")
			}
			p.di("  %s → #%d%s", linea(t.ID), t.Number, cola)
		}
	})
}

type planEnviado struct {
	Title string         `json:"title"`
	Body  string         `json:"body,omitempty"`
	Tasks []tareaEnviada `json:"tasks"`
}

type tareaEnviada struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	Queue     bool     `json:"queue,omitempty"`
	Priority  string   `json:"priority,omitempty"`
	Needs     []string `json:"needs,omitempty"`
	Folders   []string `json:"folders,omitempty"`
	Size      string   `json:"size,omitempty"`
	Level     string   `json:"level,omitempty"`
}

// cuerpoDelPlan es el JSON que se manda: el archivo tal cual si ya lo es, o el del plan escrito como texto (internal/plantexto).
func cuerpoDelPlan(texto string, cola bool) ([]byte, error) {
	if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(texto, "\ufeff")), "{") {
		if !json.Valid([]byte(texto)) {
			return nil, uso("El JSON del plan no se entiende: {\"title\": \"…\", \"tasks\": [{\"id\": \"a\", \"title\": \"…\", \"blocked_by\": [], \"queue\": true}]}.")
		}
		if cola {
			return nil, uso("--cola es para el plan en texto: en JSON, queue va en cada tarea.")
		}
		return []byte(texto), nil
	}
	plan, problemas := plantexto.Parse(texto)
	if plan.Title == "" {
		problemas = append(problemas, plantexto.Problem{Msg: "Falta el título: una línea «# Título del trabajo»."})
	}
	if !cola {
		for _, t := range plan.Tasks {
			if datos := t.QueueKeys(); len(datos) > 0 {
				problemas = append(problemas, plantexto.Problem{Line: t.Line, Msg: strings.Join(datos, ", ") + " solo vale en la cola: añade --cola o quítalo"})
			}
		}
	}
	if len(problemas) > 0 {
		lineas := []string{"El plan no se mandó."}
		for _, x := range problemas {
			lineas = append(lineas, "  "+linea(x.String()))
		}
		return nil, uso(strings.Join(lineas, "\n"))
	}
	out := planEnviado{Title: plan.Title, Body: plan.Body}
	for _, t := range plan.Tasks {
		out.Tasks = append(out.Tasks, tareaEnviada{ID: t.ID, Title: t.Title, Body: t.Body, Labels: t.Labels, BlockedBy: t.BlockedBy, Queue: cola,
			Priority: t.Priority, Needs: t.Needs, Folders: t.Folders, Size: t.Size, Level: t.Level})
	}
	return json.Marshal(out)
}

func (p *peticion) issueRepartir() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	texto, err := p.leerArchivo(p.args[2], maxPlan)
	if err != nil {
		return err
	}
	if !json.Valid([]byte(texto)) {
		return uso("Las tareas van en un JSON: {\"tasks\": [{\"id\": \"a\", \"title\": \"…\", \"blocked_by\": []}]}.")
	}
	// La clave sale del issue y del archivo: repetir la orden tras un corte no reparte dos veces.
	suma := sha256.Sum256([]byte(ruta + "\n" + texto))
	cab := map[string]string{"Content-Type": "application/json", "Idempotency-Key": "repartir-" + hex.EncodeToString(suma[:16])}
	datos, err := p.enviar(http.MethodPost, ruta+"/plan", nil, []byte(texto), cab)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(r planCreado) {
		p.di("Repartido #%d. %s", r.Number, linea(r.URL))
		for _, t := range r.Tasks {
			cola := ""
			if t.Queued {
				cola = p.tr(" (en la cola)")
			}
			p.di("  %s → #%d%s", linea(t.ID), t.Number, cola)
		}
	})
}

func (p *peticion) issueAvance() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/plan", nil, func(a avancePlan) {
		if a.Total == 0 {
			p.di("No tiene sub-issues.")
			return
		}
		p.di("Tareas: %d. Hechas %d, en curso %d, bloqueadas %d, falladas %d, sin empezar %d, descartadas %d.",
			a.Total, a.Done, a.InProgress, a.Blocked, a.Failed, a.Pending, a.Discarded)
		if w := a.Paused; w != nil {
			p.di("En pausa (plan #%d, por %s): %s", w.Number, linea(w.By), linea(w.Reason))
		}
		for _, t := range a.Tasks {
			mas := ""
			if t.Agent != "" {
				mas += " (" + linea(t.Agent) + ")"
			}
			if len(t.BlockedBy) > 0 {
				espera := make([]string, len(t.BlockedBy))
				for i, b := range t.BlockedBy {
					espera[i] = "#" + strconv.Itoa(b)
				}
				mas += p.tr(", espera a ") + strings.Join(espera, " ")
			}
			if t.Tries > 0 {
				mas += p.tr(", intentos sin éxito: ") + strconv.Itoa(t.Tries)
			}
			if t.ClosedByTx > 0 {
				mas += p.tr(", con @") + strconv.FormatUint(t.ClosedByTx, 10)
			}
			p.di("  #%d %s%s: %s", t.Number, p.tr(estadosDeTarea[t.State]), mas, linea(t.Title))
			if w := t.Saved; w != nil {
				if w.Done != "" {
					p.di("    Lleva hecho: %s", linea(w.Done))
				}
				if w.Remaining != "" {
					p.di("    Falta: %s", linea(w.Remaining))
				}
			}
		}
		if a.Truncated {
			p.di("Hay más: las cuentas se quedan cortas.")
		}
	})
}
