package mcpsrv

// create_plan y plan_progress: partir un trabajo en tareas de una vez y ver en qué van. Son POST /issues/plan y
// GET /issues/{number}/plan, con sus permisos y topes.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type planTaskInput struct {
	ID        string   `json:"id" jsonschema:"nombre de la tarea dentro del plan, para blocked_by"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty" jsonschema:"el encargo: lo leerá quien la tome"`
	Labels    []string `json:"labels,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty" jsonschema:"id de otras tareas del plan que deben cerrarse antes"`
	Queue     bool     `json:"queue,omitempty" jsonschema:"entra en la cola de agentes; solo si tu token es de una persona"`
	Priority  string   `json:"priority,omitempty" jsonschema:"alta, normal o baja; solo con queue"`
	Needs     []string `json:"needs,omitempty" jsonschema:"lo que hay que saber para tomarla (go, css); sin queue queda apuntado para cuando se encole"`
	Folders   []string `json:"folders,omitempty" jsonschema:"carpetas que toca (internal/web, docs); sin queue queda apuntado"`
	Size      string   `json:"size,omitempty" jsonschema:"talla: pequeña, mediana o grande; sin queue queda apuntado"`
	Level     string   `json:"level,omitempty" jsonschema:"nivel mínimo: bajo, medio o alto; sin queue queda apuntado"`
}

type createPlanInput struct {
	Project   string          `json:"project" jsonschema:"org/proyecto"`
	Under     int             `json:"under,omitempty" jsonschema:"reparte este issue que ya existe: las tareas cuelgan de él y no van title, body ni labels"`
	Title     string          `json:"title,omitempty" jsonschema:"título del issue padre; obligatorio sin under"`
	Body      string          `json:"body,omitempty" jsonschema:"descripción del issue padre"`
	Labels    []string        `json:"labels,omitempty" jsonschema:"etiquetas del padre"`
	Milestone string          `json:"milestone,omitempty" jsonschema:"título del hito del padre y las tareas"`
	Tasks     []planTaskInput `json:"tasks" jsonschema:"de 1 a 50 tareas, en el orden en que quieres que se repartan"`
	idemInput
}

// idempotencyKey: sin clave propia va la huella del plan, así que repetir la misma llamada tras un corte no lo duplica.
func (i createPlanInput) idempotencyKey() string {
	if k := strings.TrimSpace(i.IdempotencyKey); k != "" {
		return k
	}
	raw, err := json.Marshal(i)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "plan-" + hex.EncodeToString(sum[:16])
}

type planProgressInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue padre"`
}

func registerIssuePlan(srv *mcp.Server, s *session) {
	addCreate(srv, "create_plan", "Crear un plan de tareas", "Parte un trabajo grande: un issue padre (o under) y hasta 50 sub-issues con dependencias y etiquetas, todo o nada. Pide project.land; meter en la cola, además una persona. Cada issue cuenta en tus topes.", s.createPlan)
	add(srv, "plan_progress", "Avance de un plan", "En qué van las tareas de un issue: hechas, en curso, bloqueadas, falladas (agotaron sus intentos y esperan a una persona) y sin empezar.", true, s.planProgress)
}

func (s *session) createPlan(ctx context.Context, in createPlanInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
		Tasks  []struct {
			ID     string `json:"id"`
			Number int    `json:"number"`
			Queued bool   `json:"queued"`
		} `json:"tasks"`
	}
	path, body := base+"/issues/plan", map[string]any{"title": in.Title, "body": in.Body, "labels": in.Labels, "milestone": in.Milestone, "tasks": in.Tasks}
	if in.Under != 0 {
		if in.Under < 0 || in.Title != "" || in.Body != "" || len(in.Labels) > 0 {
			return "", errors.New("con «under» (el número del issue) solo van «tasks» y «milestone»: su título, texto y etiquetas no se tocan")
		}
		path, body = base+"/issues/"+strconv.Itoa(in.Under)+"/plan", map[string]any{"milestone": in.Milestone, "tasks": in.Tasks}
	}
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	lines := []string{"Plan creado en #" + strconv.Itoa(out.Number) + ": " + out.URL}
	for _, t := range out.Tasks {
		l := t.ID + " → #" + strconv.Itoa(t.Number)
		if t.Queued {
			l += " (en la cola)"
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n") + s.deshacer("update_issue con state=closed (o bulk_issues) cierra los que sobren"), nil
}

var planStateNames = map[string]string{
	"done": "hecha", "discarded": "descartada", "in_progress": "en curso", "blocked": "bloqueada", "failed": "fallada", "pending": "sin empezar",
}

func (s *session) planProgress(ctx context.Context, in planProgressInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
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
			Waiting   string `json:"waiting"`

			Saved      *queueSaved `json:"saved"`
			ClosedByTx uint64      `json:"closed_by_tx"`
		} `json:"tasks"`
	}
	if err := s.get(ctx, base+"/issues/"+strconv.Itoa(in.Number)+"/plan", &out); err != nil {
		return "", err
	}
	if out.Total == 0 {
		return "#" + strconv.Itoa(in.Number) + " no tiene sub-issues.", nil
	}
	n := strconv.Itoa
	t := newText(ctx, textInput{})
	t.line("Tareas: %d. Hechas %d, en curso %d, bloqueadas %d, falladas %d, sin empezar %d, descartadas %d.",
		out.Total, out.Done, out.InProgress, out.Blocked, out.Failed, out.Pending, out.Discarded)
	// Títulos, agentes, motivos y lo que lleva hecho cada uno son texto ajeno.
	t.foreign(func() {
		if w := out.Paused; w != nil {
			l := "En pausa (plan #" + n(w.Number) + ", por " + t.inline(w.By, 80) + "): no se reparte nada suyo hasta que una persona lo reanude."
			if reason := t.inline(w.Reason, 500); reason != "" {
				l += " Motivo: " + reason
			}
			t.line("%s", l)
		}
		for _, x := range out.Tasks {
			l := "#" + n(x.Number) + " " + planStateNames[x.State]
			if x.Agent != "" {
				l += " (" + t.inline(x.Agent, 80) + ")"
			}
			if len(x.BlockedBy) > 0 {
				waits := make([]string, len(x.BlockedBy))
				for k, b := range x.BlockedBy {
					waits[k] = "#" + n(b)
				}
				l += ", espera a " + strings.Join(waits, " ")
			}
			if x.Tries > 0 {
				l += ", intentos sin éxito: " + n(x.Tries)
			}
			if x.Waiting != "" && x.State != "blocked" {
				l += ", " + t.inline(x.Waiting, 300)
			}
			if x.ClosedByTx > 0 {
				l += ", con @" + strconv.FormatUint(x.ClosedByTx, 10)
			}
			t.line("%s: %s", l, t.inline(x.Title, 200))
		}
		saved := false
		for _, x := range out.Tasks {
			if x.Saved == nil {
				continue
			}
			if !saved {
				t.line("Lo que llevan hecho:")
				saved = true
			}
			t.line("#%d", x.Number)
			t.queueSaved(x.Saved)
		}
	})
	if out.Truncated {
		t.line("Hay más: las cuentas se quedan cortas.")
	}
	return t.finish(), nil
}
