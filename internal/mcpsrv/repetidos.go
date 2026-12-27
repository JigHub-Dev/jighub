package mcpsrv

// Issues que se repiten: lo que dice la API (/api/v1/projects/{org}/{project}/recurring-issues), que es quien valida y da permiso.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerRecurringIssues(srv *mcp.Server, s *session) {
	registerRecurringLaunch(srv, s) // repetidos_lanzar.go
	add(srv, "list_recurring_issues", "Issues que se repiten", "Issues y planes que se crean solos: id, fechas y por qué esperan. Pide project.comment y ser del proyecto.", true, s.listRecurringIssues)
	addCreate(srv, "create_recurring_issue", "Crear un issue que se repite", "Issue que se crea solo cada día, semana o mes, a tu nombre. Pide project.settings y project.comment; con etiquetas o responsables, project.land. Con «queue» (cola de agentes) o «plan» (uno entero cada vez), solo el token de una persona con project.land: a un agente se le niega, y se vuelve a comprobar en cada fecha.", s.createRecurringIssue)
	add(srv, "set_recurring_issue", "Pausar o ajustar una repetición", "Pausa, enciende o edita un issue que se repite (queda a tu nombre y pide lo mismo que crearlo; lo que va a la cola o es un plan solo lo toca una persona).", false, s.setRecurringIssue)
	add(srv, "delete_recurring_issue", "Borrar una repetición", "Borra un issue que se repite. Los issues que creó se quedan.", false, s.deleteRecurringIssue)
}

type recurringItem struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Enabled        bool     `json:"enabled"`
	DisabledReason string   `json:"disabled_reason"`
	Owner          string   `json:"owner"`
	ReasonText     string   `json:"disabled_reason_text"`
	NextAt         string   `json:"next_at"`
	LastIssue      int      `json:"last_issue"`
	SkipIfOpen     bool     `json:"skip_if_open"`
	SkippedAt      string   `json:"skipped_at"`
	SkippedIssue   int      `json:"skipped_issue"`
	URL            string   `json:"url"` // solo al crearla
	LastAt         string   `json:"last_at"`
	MaxOpen        int      `json:"max_open"`
	Queue          bool     `json:"queue"`
	Priority       string   `json:"priority"`
	Needs          []string `json:"needs"`
	Folders        []string `json:"folders"`
	Size           string   `json:"size"`
	Level          string   `json:"level"`
	Plan           []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Queue bool   `json:"queue"`
	} `json:"plan"`
	WaitingReason string `json:"waiting_reason"`
}

func (t *text) recurring(x recurringItem) {
	state := "activa"
	if !x.Enabled {
		state = "pausada"
		if x.DisabledReason != "" {
			state = "apagada sola: " + x.DisabledReason
		}
	}
	opens := "abre uno en cada fecha"
	if x.SkipIfOpen {
		opens = "no abre otro mientras el anterior siga abierto"
	} else if x.MaxOpen > 1 {
		opens += ", hasta " + strconv.Itoa(x.MaxOpen) + " abiertas"
	}
	t.line("%s (%s) «%s»: %s; %s; de @%s", x.ID, state, x.Title, x.Description, opens, x.Owner)
	if !x.Enabled && x.ReasonText != "" {
		t.line("  por qué: %s", t.inline(x.ReasonText, 300))
	}
	if x.NextAt != "" {
		t.line("  próxima: %s", x.NextAt)
	}
	if x.LastIssue > 0 {
		t.line("  último: #%d %s", x.LastIssue, x.LastAt)
	}
	if x.Queue {
		t.line("  entra en la cola de agentes, prioridad %s", x.Priority)
		if len(x.Needs) > 0 {
			t.line("  pide saber: %s", t.inline(strings.Join(x.Needs, ", "), 300))
		}
		if x.Size != "" || x.Level != "" || len(x.Folders) > 0 {
			t.line("  talla «%s», nivel «%s», carpetas: %s", x.Size, x.Level, t.inline(strings.Join(x.Folders, ", "), 300))
		}
	}
	for _, task := range x.Plan {
		queued := ""
		if task.Queue {
			queued = " (a la cola)"
		}
		t.line("  tarea %s «%s»%s", task.ID, t.inline(task.Title, 200), queued)
	}
	if x.WaitingReason != "" {
		t.line("  esperando: %s", x.WaitingReason)
	}
	if x.SkippedAt != "" {
		t.line("  saltada el %s: el #%d seguía abierto", x.SkippedAt, x.SkippedIssue)
	}
}

func recurringPath(project, id string, one bool) (string, error) {
	path, err := projectPath(project)
	if err != nil {
		return "", err
	}
	path += "/recurring-issues"
	if !one {
		return path, nil
	}
	if id == "" || id == "." || id == ".." {
		return "", errors.New("falta «id»: lo dice list_recurring_issues")
	}
	return path + "/" + url.PathEscape(id), nil
}

type listRecurringIssuesIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
	restInput // corte.go
}

func (s *session) listRecurringIssues(ctx context.Context, in listRecurringIssuesIn) (string, error) {
	path, err := recurringPath(in.Project, "", false)
	if err != nil {
		return "", err
	}
	var out struct {
		Data []recurringItem `json:"data"`
	}
	// Caben todas en una página: hay como mucho 20 por proyecto.
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Data) == 0 {
		t.line("No hay issues que se repitan.")
	}
	for _, x := range out.Data {
		t.recurring(x)
	}
	return t.finish(), nil
}

type createRecurringIssueIn struct {
	Project    string   `json:"project" jsonschema:"org/proyecto"`
	Title      string   `json:"title"`
	Body       string   `json:"body,omitempty" jsonschema:"texto; vacío si das template"`
	Template   string   `json:"template,omitempty" jsonschema:"plantilla de issue del proyecto"`
	Labels     []string `json:"labels,omitempty"`
	Assignees  []string `json:"assignees,omitempty"`
	Type       string   `json:"type,omitempty"`
	Every      string   `json:"every" jsonschema:"day, week o month"`
	Weekdays   []int    `json:"weekdays,omitempty" jsonschema:"con week: uno o varios días, 0 domingo a 6 sábado"`
	EveryWeeks int      `json:"every_weeks,omitempty" jsonschema:"con week: 2 es cada dos semanas"`
	Day        int      `json:"day,omitempty" jsonschema:"con month: 1 a 31"`
	Hour       int      `json:"hour" jsonschema:"0 a 23, UTC"`
	SkipIfOpen *bool    `json:"skip_if_open,omitempty" jsonschema:"no abrir otro mientras el anterior siga abierto; por omisión true"`
	MaxOpen    int      `json:"max_open,omitempty" jsonschema:"con skip_if_open false: abiertas a la vez, de 2 a 10; por omisión 5"`
	// Los mismos campos y reglas que POST …/recurring-issues: quién puede lo decide la API.
	Queue    bool            `json:"queue,omitempty" jsonschema:"el issue entra en la cola de agentes; solo si tu token es de una persona"`
	Priority string          `json:"priority,omitempty" jsonschema:"alta, normal o baja; solo con queue"`
	Needs    []string        `json:"needs,omitempty" jsonschema:"lo que hay que saber para tomarlo (go, css); solo con queue"`
	Folders  []string        `json:"folders,omitempty" jsonschema:"carpetas que toca, hasta 10; solo con queue"`
	Size     string          `json:"size,omitempty" jsonschema:"talla: pequeña, mediana o grande; solo con queue"`
	Level    string          `json:"level,omitempty" jsonschema:"nivel mínimo: bajo, medio o alto; solo con queue"`
	Plan     []planTaskInput `json:"plan,omitempty" jsonschema:"tareas de un plan que se crea entero (title y body son los del padre); sin queue, template, assignees ni type; solo si tu token es de una persona"`
	idemInput
}

func (s *session) createRecurringIssue(ctx context.Context, in createRecurringIssueIn) (string, error) {
	path, err := recurringPath(in.Project, "", false)
	if err != nil {
		return "", err
	}
	body := map[string]any{"title": in.Title, "body": in.Body, "template": in.Template, "labels": in.Labels, "assignees": in.Assignees,
		"type": in.Type, "every": in.Every, "weekdays": in.Weekdays, "every_weeks": in.EveryWeeks, "day": in.Day, "hour": in.Hour,
		"queue": in.Queue, "priority": in.Priority, "needs": in.Needs, "folders": in.Folders, "size": in.Size, "level": in.Level,
		"plan": in.Plan, "max_open": in.MaxOpen}
	if in.SkipIfOpen != nil {
		body["skip_if_open"] = *in.SkipIfOpen
	}
	var out recurringItem
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.recurring(out)
	if out.URL != "" {
		t.line("%s", t.inline(out.URL, 300))
	}
	t.line("Para deshacerlo: delete_recurring_issue con id=%s (los issues que ya abrió se quedan).", t.inline(out.ID, 40))
	return t.finish(), nil
}

type setRecurringIssueIn struct {
	Project    string   `json:"project" jsonschema:"org/proyecto"`
	ID         string   `json:"id"`
	Enabled    *bool    `json:"enabled,omitempty" jsonschema:"false pausa, true enciende"`
	SkipIfOpen *bool    `json:"skip_if_open,omitempty"`
	MaxOpen    *int     `json:"max_open,omitempty" jsonschema:"con skip_if_open false: abiertas a la vez, de 2 a 10"`
	Title      *string  `json:"title,omitempty" jsonschema:"desde aquí, cambia la repetición: solo lo que digas"`
	Body       *string  `json:"body,omitempty"`
	Template   *string  `json:"template,omitempty" jsonschema:"plantilla de issue; con ella, body vacío"`
	Labels     []string `json:"labels,omitempty" jsonschema:"sustituye las etiquetas; [] las quita"`
	Assignees  []string `json:"assignees,omitempty" jsonschema:"sustituye los responsables; [] los quita"`
	Type       *string  `json:"type,omitempty"`
	Every      *string  `json:"every,omitempty" jsonschema:"day, week o month"`
	Weekdays   []int    `json:"weekdays,omitempty" jsonschema:"con week: uno o varios días, 0 domingo a 6 sábado"`
	EveryWeeks *int     `json:"every_weeks,omitempty" jsonschema:"con week: 1 cada semana, 2 cada dos"`
	Day        *int     `json:"day,omitempty" jsonschema:"con month: 1 a 31"`
	Hour       *int     `json:"hour,omitempty" jsonschema:"0 a 23, UTC"`
	// La cola y el plan, como en PATCH …/recurring-issues/{id}.
	Queue    *bool           `json:"queue,omitempty" jsonschema:"true lo mete en la cola de agentes (solo una persona), false lo saca"`
	Priority *string         `json:"priority,omitempty" jsonschema:"alta, normal o baja; solo con queue"`
	Needs    []string        `json:"needs,omitempty" jsonschema:"sustituye lo que pide saber; [] lo quita"`
	Folders  []string        `json:"folders,omitempty" jsonschema:"sustituye las carpetas; [] las quita"`
	Size     *string         `json:"size,omitempty" jsonschema:"talla: pequeña, mediana o grande; vacía la quita"`
	Level    *string         `json:"level,omitempty" jsonschema:"nivel mínimo: bajo, medio o alto; vacío lo quita"`
	Plan     []planTaskInput `json:"plan,omitempty" jsonschema:"sustituye las tareas del plan; [] lo quita; solo una persona"`
}

// changes son los campos dichos, con el nombre que tienen en la API.
func (in setRecurringIssueIn) changes() map[string]any {
	out := map[string]any{}
	said := func(name string, is bool, v any) {
		if is {
			out[name] = v
		}
	}
	said("enabled", in.Enabled != nil, in.Enabled)
	said("skip_if_open", in.SkipIfOpen != nil, in.SkipIfOpen)
	said("max_open", in.MaxOpen != nil, in.MaxOpen)
	said("title", in.Title != nil, in.Title)
	said("body", in.Body != nil, in.Body)
	said("template", in.Template != nil, in.Template)
	said("labels", in.Labels != nil, in.Labels)
	said("assignees", in.Assignees != nil, in.Assignees)
	said("type", in.Type != nil, in.Type)
	said("every", in.Every != nil, in.Every)
	said("weekdays", in.Weekdays != nil, in.Weekdays)
	said("every_weeks", in.EveryWeeks != nil, in.EveryWeeks)
	said("day", in.Day != nil, in.Day)
	said("hour", in.Hour != nil, in.Hour)
	said("queue", in.Queue != nil, in.Queue)
	said("priority", in.Priority != nil, in.Priority)
	said("needs", in.Needs != nil, in.Needs)
	said("folders", in.Folders != nil, in.Folders)
	said("size", in.Size != nil, in.Size)
	said("level", in.Level != nil, in.Level)
	said("plan", in.Plan != nil, in.Plan)
	return out
}

func (s *session) setRecurringIssue(ctx context.Context, in setRecurringIssueIn) (string, error) {
	path, err := recurringPath(in.Project, in.ID, true)
	if err != nil {
		return "", err
	}
	body := in.changes()
	if len(body) == 0 {
		return "", errors.New("di «enabled», «skip_if_open», «max_open» o qué cambiar (title, every, weekdays, hour, queue, plan…)")
	}
	var out recurringItem
	if err := s.call(ctx, http.MethodPatch, path, body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.recurring(out)
	return t.finish(), nil
}

type deleteRecurringIssueIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id"`
}

func (s *session) deleteRecurringIssue(ctx context.Context, in deleteRecurringIssueIn) (string, error) {
	path, err := recurringPath(in.Project, in.ID, true)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Borrada. Los issues que creó se quedan.") + s.dice(trashedByAgent), nil
}
