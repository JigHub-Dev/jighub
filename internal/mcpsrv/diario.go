package mcpsrv

// Lo del trabajo diario que la API ya daba y no tenía herramienta: mirar la cola, describir y etiquetar un cambio @N,
// los topes del agente y lo que se sigue. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

func registerDaily(srv *mcp.Server, s *session) {
	add(srv, "list_queue", "Ver la cola de trabajo", "La cola de agentes de un proyecto o de los tuyos, sin tomar nada (para tomar, take_issue).", true, s.listQueue)
	add(srv, "describe_change", "Describir un cambio", "Escribe la descripción de un @N ya entrado y sustituye la que hubiera: léela antes con get_review. No cambia el motivo de la historia de jig. Pide project.land.", false, s.describeChange)
	add(srv, "set_change_labels", "Etiquetas de un cambio", "Pone (add) y quita (remove) etiquetas del proyecto en un @N; las demás se quedan. Pide project.land.", false, s.setChangeLabels)
	add(srv, "my_limits", "Tus topes de agente", "Topes por hora y por cambio de tu agente, cuánto llevas y si estás parado. Míralos si no te dejan entrar. Con `jig land` directo, un agente puede pasarse durante los 5 minutos que dura su permiso; después ya no entra.", true, s.myLimits)
	add(srv, "list_subscriptions", "Lo que sigues", "Los issues, propuestas y discusiones que sigues o silencias, con el motivo; con projects=true, los proyectos que observas; con topics_of, las categorías de discusiones que sigues. Se cambia con set_subscription y watch_project.", true, s.listSubscriptions)
}

type listQueueInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; sin él, la cola de todos tus proyectos"`
	Agent   string `json:"agent,omitempty" jsonschema:"sin project: de lo tomado, solo lo de este agente tuyo"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func (s *session) listQueue(ctx context.Context, in listQueueInput) (string, error) {
	q := url.Values{"limit": {"50"}}
	path := "/api/v1/user/queue"
	if in.Project != "" {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		path = base + "/queue"
	} else if in.Agent != "" {
		q.Set("agent", in.Agent)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Org       string      `json:"org"`
		Project   string      `json:"project"`
		Number    int         `json:"number"`
		Title     string      `json:"title"`
		Priority  string      `json:"priority"`
		Needs     []string    `json:"needs"`
		Folders   []string    `json:"folders"`
		Size      string      `json:"size"`
		Level     string      `json:"level"`
		Agent     string      `json:"agent"`
		ExpiresAt *time.Time  `json:"expires_at"`
		Waiting   string      `json:"waiting"`
		Tries     int         `json:"tries"`
		Saved     *queueSaved `json:"saved"`
	}]
	if err := s.get(ctx, path+"?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("La cola está vacía. Un issue entra solo cuando una persona lo pone desde su ficha o la lista.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		where := ""
		if x.Project != "" {
			where = t.inline(x.Org+"/"+x.Project, 160)
		}
		t.line("- %s#%d [%s] %s", where, x.Number, x.Priority, t.inline(x.Title, 200))
		if len(x.Needs) > 0 {
			t.line("  pide: %s", t.inline(strings.Join(x.Needs, ", "), 200))
		}
		if x.Size != "" {
			t.line("  talla: %s", t.inline(x.Size, 40))
		}
		if x.Level != "" {
			t.line("  nivel mínimo: %s", t.inline(x.Level, 40))
		}
		if len(x.Folders) > 0 {
			t.line("  carpetas: %s", t.inline(strings.Join(x.Folders, ", "), 300))
		}
		switch {
		case x.Agent != "" && x.ExpiresAt != nil:
			t.line("  lo tiene %s hasta %s", t.inline(x.Agent, 80), x.ExpiresAt.Format(time.RFC3339))
		case x.Waiting != "":
			t.line("  libre, pero no se reparte: %s", t.inline(x.Waiting, 300))
		default:
			t.line("  libre")
		}
		t.queueSaved(x.Saved)
		if x.Tries > 0 {
			t.line("  intentos sin éxito: %d (queue_history dice qué se probó)", x.Tries)
		}
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

type describeChangeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	Body    string `json:"body" jsonschema:"descripción entera en Markdown"`
}

func (s *session) describeChange(ctx context.Context, in describeChangeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("falta «change», el N del cambio @N")
	}
	if strings.TrimSpace(in.Body) == "" {
		return "", errors.New("falta «body», la descripción")
	}
	at := base + "/changes/" + strconv.FormatUint(in.Change, 10) + "/description"
	if err := s.call(ctx, http.MethodPut, at, map[string]any{"body": in.Body}, nil); err != nil {
		return "", err
	}
	return fmt.Sprintf("Guardada la descripción de @%d.", in.Change), nil
}

type changeLabelsInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Change  uint64   `json:"change" jsonschema:"N del cambio @N"`
	Add     []string `json:"add,omitempty" jsonschema:"etiquetas que se ponen"`
	Remove  []string `json:"remove,omitempty" jsonschema:"etiquetas que se quitan"`
}

func (s *session) setChangeLabels(ctx context.Context, in changeLabelsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("falta «change», el N del cambio @N")
	}
	if len(in.Add)+len(in.Remove) == 0 {
		return "", errors.New("di qué etiquetas van en «add» o en «remove»")
	}
	at := base + "/changes/" + strconv.FormatUint(in.Change, 10) + "/labels/"
	if err := listEntries("", in.Remove, in.Add); err != nil {
		return "", err
	}
	// La API las pone de una en una: si una falla, se dice cuál y qué quedó hecho.
	var done []string
	for _, step := range []struct {
		method string
		names  []string
	}{{http.MethodDelete, in.Remove}, {http.MethodPut, in.Add}} {
		for _, label := range step.names {
			label, err := listEntry(label)
			if err != nil {
				return "", err
			}
			if err := s.call(ctx, step.method, at+url.PathEscape(label), nil, nil); err != nil {
				return "", aMedias(fmt.Errorf("con la etiqueta «%s»: %w", oneLine(label, 80), err), done)
			}
			verb := "puesta"
			if step.method == http.MethodDelete {
				verb = "quitada"
			}
			done = append(done, verb+" «"+oneLine(label, 80)+"»")
		}
	}
	return fmt.Sprintf("Etiquetas de @%d cambiadas: %d puestas, %d quitadas.", in.Change, len(in.Add), len(in.Remove)), nil
}

type myLimitsInput struct{}

func (s *session) myLimits(ctx context.Context, _ myLimitsInput) (string, error) {
	var d struct {
		PerHour  int        `json:"per_hour"`
		MaxFiles int        `json:"max_files"`
		LastHour int        `json:"last_hour"`
		Stopped  bool       `json:"stopped"`
		Reason   string     `json:"reason"`
		Until    *time.Time `json:"until"`
	}
	if err := s.get(ctx, "/api/v1/user/limits", &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	limit := func(n int) string {
		if n == 0 {
			return "sin tope"
		}
		return strconv.Itoa(n)
	}
	t.line("Cambios por hora: %s (en la última hora: %d). Archivos por cambio: %s.", limit(d.PerHour), d.LastHour, limit(d.MaxFiles))
	switch {
	case !d.Stopped:
		t.line("No estás parado por ningún tope.")
	case d.Until != nil:
		t.line("Parado hasta %s: %s", d.Until.Format(time.RFC3339), t.inline(d.Reason, 300))
	default:
		t.line("Parado hasta que una persona lo reanude: %s", t.inline(d.Reason, 300))
	}
	s.myHours(ctx, t)
	return t.finish(), nil
}

// myHours añade el horario del propio agente, que la web enseña a quien responde por él. Sin permiso o sin horario, nada: lo
// que frena de verdad ya lo dice can_land.
func (s *session) myHours(ctx context.Context, t *text) {
	var me struct {
		Handle string `json:"handle"`
		Kind   string `json:"kind"`
	}
	if err := s.get(ctx, "/api/v1/user", &me); err != nil || me.Kind != "agent" {
		return
	}
	var h struct {
		Timezone   string     `json:"timezone"`
		Days       []string   `json:"days"`
		From       string     `json:"from"`
		To         string     `json:"to"`
		CanWorkNow bool       `json:"can_work_now"`
		Until      *time.Time `json:"until"`
	}
	if err := s.get(ctx, "/api/v1/agents/"+url.PathEscape(me.Handle)+"/hours", &h); err != nil || h.Timezone == "" {
		return
	}
	t.line("Horario (%s): %s, de %s a %s.", t.inline(h.Timezone, 60), t.inline(strings.Join(h.Days, ", "), 100), t.inline(h.From, 10), t.inline(h.To, 10))
	switch {
	case h.CanWorkNow:
		t.line("Ahora estás dentro del horario.")
	case h.Until != nil:
		t.line("Ahora estás fuera del horario; vuelves a poder el %s.", h.Until.Format(time.RFC3339))
	default:
		t.line("Ahora estás fuera del horario.")
	}
}

type subscriptionsInput struct {
	Projects bool   `json:"projects,omitempty" jsonschema:"true: los proyectos que observas en vez de issues, propuestas y discusiones"`
	Project  string `json:"project,omitempty" jsonschema:"org/proyecto, para ver solo lo suyo (sin projects)"`
	State    string `json:"state,omitempty" jsonschema:"subscribed o muted (sin projects)"`
	Reason   string `json:"reason,omitempty" jsonschema:"manual, author, comment, assigned o mention (sin projects)"`
	Level    string `json:"level,omitempty" jsonschema:"con projects: todo, excepciones o silencio"`
	TopicsOf string `json:"topics_of,omitempty" jsonschema:"org/proyecto: lo que sigues en sus discusiones (categorías y etiquetas)"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func (s *session) listSubscriptions(ctx context.Context, in subscriptionsInput) (string, error) {
	if in.TopicsOf != "" {
		return s.listDiscussionFollows(ctx, in.TopicsOf, in.textInput) // discusiones_temas.go
	}
	q := url.Values{"limit": {"50"}}
	path, filters := "/api/v1/user/subscriptions", map[string]string{"project": in.Project, "state": in.State, "reason": in.Reason}
	if in.Projects {
		path, filters = path+"/projects", map[string]string{"level": in.Level}
	}
	filters["cursor"] = in.Cursor
	for k, v := range filters {
		if v != "" {
			q.Set(k, v)
		}
	}
	var list page[struct {
		Project string `json:"project"`
		Kind    string `json:"kind"`
		Number  string `json:"number"`
		Title   string `json:"title"`
		State   string `json:"state"`
		Reason  string `json:"reason"`
		Level   string `json:"level"`
	}]
	if err := s.get(ctx, path+"?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay nada que sigas o silencies con ese filtro.")
		return t.finish(), nil
	}
	kinds := map[string]string{"issue": "issue", "proposal": "propuesta", "discussion": "discusión"}
	t.open()
	for _, x := range list.Data {
		if in.Projects {
			t.line("- %s: %s", t.inline(x.Project, 160), t.inline(x.Level, 40))
			continue
		}
		t.line("- %s %s #%s (%s, %s) %s", t.inline(x.Project, 160), kinds[x.Kind], t.inline(x.Number, 20), t.inline(enClaro(x.State), 40), t.inline(enclaro.RazonDeSuscripcion(x.Reason), 40), t.inline(x.Title, 200))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}
