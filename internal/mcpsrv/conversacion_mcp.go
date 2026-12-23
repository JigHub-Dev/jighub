package mcpsrv

// Conversación, avisos y preguntas en MCP: corregir un comentario propio, seguir o silenciar un hilo, los avisos, las
// preguntas de los agentes, el resumen del día, las rutas vigiladas y las etiquetas de una discusión. Cada una pide lo que
// pida su ruta de la API; a una pregunta se responde en la web.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/avisoref"
	"jighub/internal/conv"
	"jighub/internal/enclaro"
)

type editCommentInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	CommentID  string `json:"comment_id" jsonschema:"el comentario, como lo enseñan get_issue, get_review y get_discussion"`
	Body       string `json:"body,omitempty" jsonschema:"texto nuevo en Markdown, entero; sin él solo lee el comentario y su etag"`
	ETag       string `json:"etag,omitempty" jsonschema:"al cambiar: el etag que dio al leer; si el texto ya es otro, no se escribe"`
	Issue      int    `json:"issue,omitempty" jsonschema:"número del issue"`
	Proposal   int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change     uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Discussion int    `json:"discussion,omitempty" jsonschema:"número de la discusión"`
	textInput
}

type subscriptionSetInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	State      string `json:"state" jsonschema:"subscribed, all (solo issues: cada comentario), muted, muted_all (solo propuestas: tampoco menciones) o none"`
	Issue      int    `json:"issue,omitempty" jsonschema:"número del issue"`
	Proposal   int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Discussion int    `json:"discussion,omitempty" jsonschema:"número de la discusión"`
	Category   string `json:"category,omitempty" jsonschema:"slug de una categoría de discusiones: seguir las nuevas (subscribed) o dejarla (none)"`
	Label      string `json:"label,omitempty" jsonschema:"etiqueta del proyecto: seguir las discusiones que la lleven (subscribed) o dejarla (none)"`
}

type notificationListInput struct {
	Done    bool   `json:"done,omitempty" jsonschema:"true: también los hechos"`
	Snoozed bool   `json:"snoozed,omitempty" jsonschema:"true: también los pospuestos, con su hora"`
	Saved   bool   `json:"saved,omitempty" jsonschema:"true: solo lo guardado"`
	Unread  bool   `json:"unread,omitempty" jsonschema:"true: solo lo que no has leído ni cerrado"`
	Summary bool   `json:"summary,omitempty" jsonschema:"true: solo cuánto te espera sin leer, por tipo y proyecto; empieza por aquí"`
	Type    string `json:"type,omitempty" jsonschema:"un tipo: aprobacion, decision, incidente, reversion, reparo, parado, atascado, enjambre-atascado, dependencia, analisis-grave, regla-saltada, pase, pregunta, tope-agente, agente-atascado, presupuesto, mencion, revision, propuesta, discusion, despliegue, tarea, solicitud-app, issue, filtro, espacio, clave, caducidad, visibilidad o primera-contribucion"`
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: solo lo de ese"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type questionLimitsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type questionListInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; vacío: todos los proyectos de los que el token es miembro"`
	Query   string `json:"query,omitempty" jsonschema:"para saber si ya se preguntó: palabras o «frase»"`
	State   string `json:"state,omitempty" jsonschema:"waiting, answered (las contestadas), withdrawn o expired"`
	Org     string `json:"org,omitempty" jsonschema:"sin project: solo las de los proyectos de esa organización"`
	Agent   string `json:"agent,omitempty" jsonschema:"solo las de ese agente"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type pathWatchInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Add     []string `json:"add,omitempty" jsonschema:"rutas que pasan a avisarte"`
	Remove  []string `json:"remove,omitempty" jsonschema:"rutas que dejan de avisarte"`
}

type discussionLabelInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Number  int      `json:"number" jsonschema:"número de la discusión"`
	Add     []string `json:"add,omitempty" jsonschema:"etiquetas del proyecto que se ponen"`
	Remove  []string `json:"remove,omitempty" jsonschema:"etiquetas que se quitan"`
}

func registerConversation(srv *mcp.Server, s *session) {
	add(srv, "edit_comment", "Corregir un comentario tuyo", "Cambia un comentario tuyo (di solo un sitio); el anterior queda en el historial. Sin body solo lo lee; con su etag no pisa otro cambio. Pide project.comment.", false, s.editComment)
	add(srv, "set_subscription", "Seguir o silenciar un hilo", "Sigue o silencia un issue, una propuesta o una discusión, o sigue las discusiones de una categoría o de una etiqueta (di solo uno), o quita lo que elegiste. Solo cambia tus avisos.", false, s.setSubscription)
	add(srv, "list_notifications", "Mis avisos", "Tus avisos (done, snoozed y filtros); con summary, solo cuántos te esperan. El id sirve para mark_notification. Pide user.read.", true, s.listNotifications)
	add(srv, "list_questions", "Preguntas de los agentes", "Preguntas de agentes a personas, con estado y respuesta. Mira (query o state: answered) antes de volver a preguntar. Se responden en la web.", true, s.listQuestions)
	add(srv, "question_limits", "Plazo y topes de las preguntas", "Cuánto espera una pregunta antes de caducar y cuántas caben. Se cambia en la web.", true, s.questionLimits)
	add(srv, "today_summary", "Qué han hecho mis agentes", "Para la persona: qué hicieron sus agentes (hours=9: mientras dormía; sin nada, 24 h; agent: uno solo), lo revertido y las propuestas con enlace, preguntas, tareas que tienen tomadas y lo que le espera. Solo personas.", true, s.todaySummary)
	registerCodeWatch(srv, s) // avisos_codigo.go
	add(srv, "watch_paths", "Rutas vigiladas", "Rutas que te avisan al entrar un cambio; add y remove. Solo personas; cambiarlas pide project.comment.", false, s.watchPaths)
	add(srv, "label_discussion", "Etiquetas de una discusión", "Pone (add) y quita (remove) etiquetas del proyecto en una discusión; las demás se quedan. Pide project.land.", false, s.labelDiscussion)
}

// threadPath es la ruta del único hilo que se nombra; vacío si no se nombró exactamente uno.
func threadPath(issue, proposal int, change uint64, discussion int) string {
	var paths []string
	if issue > 0 {
		paths = append(paths, "/issues/"+strconv.Itoa(issue))
	}
	if proposal > 0 {
		paths = append(paths, "/proposals/"+strconv.Itoa(proposal))
	}
	if change > 0 {
		paths = append(paths, "/changes/"+strconv.FormatUint(change, 10))
	}
	if discussion > 0 {
		paths = append(paths, "/discussions/"+strconv.Itoa(discussion))
	}
	if len(paths) != 1 {
		return ""
	}
	return paths[0]
}

func (s *session) editComment(ctx context.Context, in editCommentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	thread := threadPath(in.Issue, in.Proposal, in.Change, in.Discussion)
	if thread == "" {
		return "", errors.New("di exactamente uno: issue, proposal, change o discussion")
	}
	id, err := uuid.Parse(in.CommentID)
	if err != nil {
		return "", errors.New("«comment_id» no es el identificador de un comentario")
	}
	path := base + thread + "/comments/" + id.String()
	if in.Body == "" && in.ETag == "" {
		return s.readComment(ctx, path, in.textInput)
	}
	if strings.TrimSpace(in.Body) == "" {
		return "", errors.New("falta «body»: el texto nuevo, entero")
	}
	err = s.call(ifMatch(ctx, in.ETag), http.MethodPatch, path, map[string]string{"body": in.Body}, nil)
	return "Comentario guardado.", staleError(err, "edit_comment sin body")
}

// readComment es edit_comment sin body: el texto entero que hay y su etag.
func (s *session) readComment(ctx context.Context, path string, in textInput) (string, error) {
	var c struct {
		Author person `json:"author"`
		Body   string `json:"body"`
	}
	etag, err := s.getTagged(ctx, path, &c)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in)
	t.line("etag: %s", etag)
	t.open()
	t.line("Autor: %s", t.who(c.Author))
	t.markdown(c.Body, conv.MaxBody)
	t.close()
	return t.finish(), nil
}

func (s *session) setSubscription(ctx context.Context, in subscriptionSetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	thread := threadPath(in.Issue, in.Proposal, 0, in.Discussion)
	if topic := in.Category + in.Label; topic != "" && in.Issue == 0 && in.Proposal == 0 && in.Discussion == 0 { // discusiones_temas.go
		if in.Category == "" {
			return s.followLabel(ctx, base, in.Label, in.State)
		}
		if in.Label == "" {
			return s.followCategory(ctx, base, in.Category, in.State)
		}
	}
	if thread == "" || in.Category != "" || in.Label != "" {
		return "", errors.New("di exactamente uno: issue, proposal, discussion, category o label")
	}
	path := base + thread + "/subscription"
	var said string
	switch in.State {
	case "none":
		return "Quitado: ni lo sigues ni está silenciado por elección tuya.", s.call(ctx, http.MethodDelete, path, nil, nil)
	case "subscribed":
		said = "Lo sigues."
	case "all":
		if in.Issue == 0 {
			return "", errors.New("all es solo de los issues")
		}
		said = "Lo sigues y te avisamos de cada comentario."
	case "muted":
		said = "Silenciado."
	case "muted_all":
		if in.Proposal == 0 {
			return "", errors.New("muted_all es solo de las propuestas")
		}
		said = "Propuesta silenciada del todo, también las menciones y los pedidos de revisión."
	default:
		return "", errors.New("state es subscribed, all, muted, muted_all o none")
	}
	return said, s.call(ctx, http.MethodPut, path, map[string]string{"state": in.State}, nil)
}

// moreAfter dice cómo pedir lo que sigue de una lista.
func (t *text) moreAfter(next string) {
	if next != "" {
		t.line("Hay más: cursor=%s", t.inline(next, 200))
	}
}

func (s *session) listNotifications(ctx context.Context, in notificationListInput) (string, error) {
	q := url.Values{"limit": {"30"}}
	if in.Done {
		q.Set("done", "true")
	}
	if in.Snoozed {
		q.Set("snoozed", "true")
	}
	if in.Saved {
		q.Set("saved", "true")
	}
	if in.Unread {
		q.Set("unread", "true")
	}
	if in.Type != "" {
		q.Set("type", in.Type)
	}
	if in.Project != "" {
		q.Set("project", in.Project)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.Summary {
		return s.notificationSummary(ctx, q, in.textInput) // avisos_cuantos.go
	}
	var d page[struct {
		ID           string     `json:"id"`
		Kind         string     `json:"kind"`
		Urgency      string     `json:"urgency"`
		State        string     `json:"state"`
		Title        string     `json:"title"`
		Body         string     `json:"body"`
		URL          string     `json:"url"`
		Project      string     `json:"project"`
		Count        int        `json:"count"`
		Saved        bool       `json:"saved"`
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}]
	if err := s.get(ctx, "/api/v1/user/notifications?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay avisos.")
		return t.finish(), nil
	}
	t.open()
	for _, n := range d.Data {
		t.line("[%s] %s · %s · %s · %s · %s", t.inline(n.ID, 40), t.inline(n.Urgency, 20), t.inline(enclaro.Aviso(n.Kind), 40), t.inline(enClaro(n.State), 20), t.inline(n.Project, 120), t.inline(n.Title, 200))
		var marks []string
		if n.Count > 1 {
			marks = append(marks, "x"+strconv.Itoa(n.Count))
		}
		if n.Saved {
			marks = append(marks, "guardado")
		}
		if n.SnoozedUntil != nil {
			marks = append(marks, "pospuesto hasta "+n.SnoozedUntil.Format(time.RFC3339))
		}
		if len(marks) > 0 {
			t.line("  (%s)", strings.Join(marks, ", "))
		}
		if n.Body != "" {
			t.line("  %s", t.inline(n.Body, 200))
		}
		if n.URL != "" {
			t.line("  %s", t.inline(n.URL, 300))
		}
		if _, call := avisoref.Open(n.URL); call != "" {
			t.line("  Ábrelo: %s", t.inline(call, 300))
		}
	}
	t.close()
	t.moreAfter(d.Next)
	return t.finish(), nil
}

type agentQuestion struct {
	ID         string    `json:"id"`
	Project    string    `json:"project"`
	Agent      string    `json:"agent"`
	Question   string    `json:"question"`
	Options    []string  `json:"options"`
	Issue      int       `json:"issue"`
	Path       string    `json:"path"`
	Blocked    bool      `json:"blocked"`
	State      string    `json:"state"`
	Answer     string    `json:"answer"`
	AnsweredBy string    `json:"answered_by"`
	CreatedAt  time.Time `json:"created_at"`
	URL        string    `json:"url"`
}

func (s *session) questionLimits(ctx context.Context, in questionLimitsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var l struct {
		TTLHours    int `json:"ttl_hours"`
		PerAgent    int `json:"per_agent"`
		PerOwner    int `json:"per_owner"`
		PerProject  int `json:"per_project"`
		PerDayOwner int `json:"per_day_owner"`
	}
	if err := s.get(ctx, base+"/questions/limits", &l); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Una pregunta caduca a las %d horas.", l.TTLHours)
	t.line("Esperando a la vez: %d por agente, %d por responsable, %d en el proyecto.", l.PerAgent, l.PerOwner, l.PerProject)
	t.line("En 24 horas, %d por responsable.", l.PerDayOwner)
	return t.finish(), nil
}

func (s *session) listQuestions(ctx context.Context, in questionListInput) (string, error) {
	q := url.Values{"limit": {"30"}}
	path := "/api/v1/search/questions"
	// La lista de un proyecto (lo que espera, primero) solo si no se busca nada.
	project := strings.TrimSpace(in.Project)
	searching := project == "" || in.Query != "" || in.State != "" || in.Org != ""
	if project != "" {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		if !searching {
			path = base + "/questions"
		} else {
			q.Set("project", project)
		}
	}
	for name, v := range map[string]string{"q": in.Query, "state": in.State, "org": in.Org} {
		if v != "" {
			q.Set(name, v)
		}
	}
	if in.Agent != "" {
		q.Set("agent", in.Agent)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var d page[struct {
		agentQuestion
		Org string `json:"org"`
	}]
	if err := s.get(ctx, path+"?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		if searching {
			t.line("Ninguna pregunta coincide en los proyectos de los que eres miembro.")
		} else {
			t.line("Ningún agente ha preguntado nada.")
		}
		return t.finish(), nil
	}
	t.open()
	for _, x := range d.Data {
		stopped := ""
		if x.Blocked && x.State == "waiting" {
			stopped = " (el agente está parado)"
		}
		t.line("%s · %s · %s · %s%s", t.inline(x.ID, 40), t.inline(x.Agent, 80), day(x.CreatedAt), t.inline(enClaraF(x.State), 20), stopped)
		t.line("  %s", t.inline(x.Question, 1000))
		if x.Org != "" { // de la búsqueda entre proyectos
			t.line("  Proyecto: %s/%s", x.Org, x.Project)
		}
		if x.Issue > 0 {
			t.line("  Issue %d", x.Issue)
		}
		if x.Path != "" {
			t.line("  Ruta: %s", t.path(x.Path))
		}
		if len(x.Options) > 0 {
			t.line("  Opciones: %s", t.inline(strings.Join(x.Options, " | "), 600))
		}
		switch {
		case x.Answer != "":
			t.line("  Respuesta de %s: %s", t.inline(x.AnsweredBy, 80), t.inline(x.Answer, 2000))
		case x.State == "waiting" && x.URL != "":
			t.line("  Se responde en %s", t.inline(x.URL, 300))
		}
	}
	t.close()
	t.moreAfter(d.Next)
	return t.finish(), nil
}

type todayInput struct {
	Hours int    `json:"hours,omitempty" jsonschema:"las últimas N horas, de 1 a 168; sin nada, 24"`
	Agent string `json:"agent,omitempty" jsonschema:"solo lo de ese agente tuyo, sin @"`
	textInput
}

// todayAgent es lo que hizo un agente en el resumen del día.
type todayAgent struct {
	Agent    string   `json:"agent"`
	Changes  int      `json:"changes"`
	Reverted int      `json:"reverted"`
	Projects []string `json:"projects"`
}

// Cuántos agentes y reversiones nombra today_summary; las cifras de arriba cuentan todos.
const (
	todayAgentsShown  = 30
	todayRevertsShown = 20
)

func (s *session) todaySummary(ctx context.Context, in todayInput) (string, error) {
	var d struct {
		Changes int          `json:"changes"`
		Agents  []todayAgent `json:"agents"`
		Reverts []struct {
			Project    string `json:"project"`
			Tx         int64  `json:"tx"`
			RevertedTx int64  `json:"reverted_tx"`
			Agent      string `json:"agent"`
			URL        string `json:"url"`
		} `json:"reverts"`
		Taken []struct {
			Agent   string `json:"agent"`
			Project string `json:"project"`
			Number  int    `json:"number"`
			Title   string `json:"title"`
			URL     string `json:"url"`
		} `json:"taken"`
		Questions []struct {
			agentQuestion
			AskedAt time.Time `json:"asked_at"` // así la llama el resumen del día
		} `json:"questions"`
		Proceeded []struct {
			Project    string `json:"project"`
			ID         string `json:"id"`
			Agent      string `json:"agent"`
			Question   string `json:"question"`
			IfNoAnswer string `json:"if_no_answer"`
			URL        string `json:"url"`
		} `json:"proceeded_questions"`
		MoreProceeded bool `json:"more_proceeded"`
		Proposals     []struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
			Title   string `json:"title"`
			Author  string `json:"author"`
			URL     string `json:"url"`
		} `json:"proposals"`
		Pending []struct {
			Count int `json:"count"`
		} `json:"pending"`
		Announcements []struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
			Title   string `json:"title"`
		} `json:"announcements"`
		MoreAnnouncements bool `json:"more_announcements"`
		Truncated         bool `json:"truncated"`
		ToReviewTotal     int  `json:"to_review_total"`
		MoreQuestions     bool `json:"more_questions"`
		MoreProposals     bool `json:"more_proposals"`
	}
	path, hours := "/api/v1/user/today", 24
	q := url.Values{}
	if in.Hours != 0 {
		q.Set("hours", strconv.Itoa(in.Hours))
		hours = in.Hours
	}
	who := "tus agentes"
	if agent := strings.TrimPrefix(strings.TrimSpace(in.Agent), "@"); agent != "" {
		q.Set("agent", agent)
		who = oneLine(agent, 80)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Cambios de %s en %d horas: %d", who, hours, d.Changes)
	pending := 0
	for _, p := range d.Pending {
		pending += p.Count
	}
	if pending > 0 {
		t.line("Avisos sin ver: %d (list_notifications).", pending)
	}
	if d.ToReviewTotal > 0 {
		t.line("Te toca revisar: %d (review_queue).", d.ToReviewTotal)
	}
	if d.Truncated {
		t.line("Hubo demasiado para contarlo todo: las cifras son de una parte.")
	}
	if len(d.Agents)+len(d.Reverts)+len(d.Questions)+len(d.Proceeded)+len(d.Proposals)+len(d.Announcements)+len(d.Taken) == 0 {
		return t.finish(), nil
	}
	t.open()
	moreAgents := len(d.Agents) - todayAgentsShown
	if moreAgents > 0 { // que no se queden fuera los que hay que mirar
		slices.SortStableFunc(d.Agents, func(a, b todayAgent) int {
			return cmp.Or(cmp.Compare(b.Reverted, a.Reverted), cmp.Compare(b.Changes, a.Changes))
		})
		d.Agents = d.Agents[:todayAgentsShown]
	}
	for _, a := range d.Agents {
		t.line("- %s: %d cambios, %d revertidos, en %s", t.inline(a.Agent, 80), a.Changes, a.Reverted, t.inline(strings.Join(a.Projects, ", "), 300))
	}
	if moreAgents > 0 {
		t.line("(y %d agentes más, con menos revertidos o cambios: my_agents)", moreAgents)
	}
	if len(d.Reverts) > 0 {
		t.line("Revertido:")
		for _, r := range d.Reverts[:min(len(d.Reverts), todayRevertsShown)] {
			t.line("- %s @%d deshizo @%d (%s) %s", t.inline(r.Project, 120), r.Tx, r.RevertedTx, t.inline(r.Agent, 80), t.inline(r.URL, 300))
		}
		if n := len(d.Reverts) - todayRevertsShown; n > 0 {
			t.line("(y %d reversiones más antiguas: agent_report del agente)", n)
		}
	}
	if len(d.Questions) > 0 {
		t.line("Te preguntan (se responde en la web):")
		for _, x := range d.Questions {
			stopped := ""
			if x.Blocked {
				stopped = " (el agente está parado)"
			}
			t.line("- %s · %s · %s · %s%s: %s", t.inline(x.Project, 120), t.inline(x.ID, 40), t.inline(x.Agent, 80), day(x.AskedAt), stopped, t.inline(x.Question, 1000))
			if x.URL != "" {
				t.line("  Se contesta en %s", t.inline(x.URL, 300))
			}
		}
		if d.MoreQuestions {
			t.line("(hay más preguntas: list_questions de cada proyecto)")
		}
	}
	if len(d.Proceeded) > 0 {
		t.line("Siguieron sin respuesta (nadie lo aprobó; lo mira o lo corrige una persona en la web):")
		for _, x := range d.Proceeded {
			t.line("- %s · %s · %s: %s", t.inline(x.Project, 120), t.inline(x.ID, 40), t.inline(x.Agent, 80), t.inline(x.Question, 1000))
			t.line("  Siguió con: %s", t.inline(x.IfNoAnswer, 500))
			if x.URL != "" {
				t.line("  Se ve en %s", t.inline(x.URL, 300))
			}
		}
		if d.MoreProceeded {
			t.line("(hay más: list_questions de cada proyecto)")
		}
	}
	if len(d.Proposals) > 0 {
		t.line("Propuestas que te esperan:")
		for _, p := range d.Proposals {
			t.line("- %s #%d %s (de %s) %s", t.inline(p.Project, 120), p.Number, t.inline(p.Title, 200), t.inline(p.Author, 80), t.inline(p.URL, 300))
		}
		if d.MoreProposals {
			t.line("(hay más propuestas: review_queue)")
		}
	}
	if len(d.Taken) > 0 {
		t.line("Tienen tomado ahora:")
		for _, x := range d.Taken {
			t.line("- %s · %s #%d %s %s", t.inline(x.Agent, 80), t.inline(x.Project, 120), x.Number, t.inline(x.Title, 200), t.inline(x.URL, 300))
		}
	}
	if len(d.Announcements) > 0 {
		t.line("Anuncios de organizaciones que sigues:")
		for _, a := range d.Announcements {
			t.line("- %s #%d %s", t.inline(a.Project, 120), a.Number, t.inline(a.Title, 200))
		}
		if d.MoreAnnouncements {
			t.line("(hay más anuncios)")
		}
	}
	t.close()
	if len(d.Agents)+len(d.Taken) > 0 {
		t.line("Lo de cada agente (lo entrado, lo que abrió y comentó, lo que dejó a medias): agent_report.")
	}
	return t.finish(), nil
}

func (s *session) watchPaths(ctx context.Context, in pathWatchInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/path-watch"
	var d struct {
		Paths []string `json:"paths"`
	}
	if err := s.get(ctx, base, &d); err != nil {
		return "", err
	}
	if len(in.Add)+len(in.Remove) > 0 {
		// El PUT sustituye la lista entera: se parte de la que hay.
		kept := []string{}
		for _, x := range append(d.Paths, in.Add...) {
			if !slices.Contains(in.Remove, x) && !slices.Contains(kept, x) {
				kept = append(kept, x)
			}
		}
		if err := s.call(ctx, http.MethodPut, base, map[string]any{"paths": kept}, &d); err != nil {
			return "", err
		}
	}
	t := newText(ctx, textInput{})
	if len(d.Paths) == 0 {
		t.line("No vigilas ninguna ruta.")
	}
	for _, x := range d.Paths {
		t.line("- %s", t.path(x))
	}
	return t.finish(), nil
}

func (s *session) labelDiscussion(ctx context.Context, in discussionLabelInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number < 1 {
		return "", errors.New("falta «number»: el de la discusión")
	}
	if len(in.Add)+len(in.Remove) == 0 {
		return "", errors.New("di qué etiquetas van en «add» o en «remove»")
	}
	path := base + "/discussions/" + strconv.Itoa(in.Number)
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
			if err := s.call(ctx, step.method, path+"/labels/"+url.PathEscape(label), nil, nil); err != nil {
				return "", aMedias(fmt.Errorf("con la etiqueta «%s»: %w", oneLine(label, 80), err), done)
			}
			verb := "puesta"
			if step.method == http.MethodDelete {
				verb = "quitada"
			}
			done = append(done, verb+" «"+oneLine(label, 80)+"»")
		}
	}
	var out struct {
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return sinReleer(done, err)
	}
	t := newText(ctx, textInput{})
	if len(out.Labels) == 0 {
		t.line("Sin etiquetas.")
		return t.finish(), nil
	}
	names := make([]string, len(out.Labels))
	for i, l := range out.Labels {
		names[i] = t.inline(l.Name, 80)
	}
	t.open()
	t.line("Etiquetas: %s", strings.Join(names, ", "))
	t.close()
	return t.finish(), nil
}
