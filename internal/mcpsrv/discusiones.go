package mcpsrv

// Discusiones en MCP: listar, leer, abrir, editar, cerrar, marcar la respuesta y convertir. Se responde con `comment` (discussion).

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type discussion struct {
	Number   int       `json:"number"`
	Title    string    `json:"title"`
	Category string    `json:"category"`
	State    string    `json:"state"`
	Reason   string    `json:"state_reason"`
	Original int       `json:"duplicate_of"`
	Locked   bool      `json:"locked"`
	Author   person    `json:"author"`
	Votes    int       `json:"votes"`
	URL      string    `json:"url"`
	Body     string    `json:"body"`
	Comments int       `json:"comments"`
	Answer   string    `json:"answer_comment_id"`
	Answered *bool     `json:"answered"`
	Snippet  string    `json:"snippet"`
	Thread   []comment `json:"thread"`
	Why      []string  `json:"why_notified"`
	Next     string    `json:"thread_next_cursor"`
	Mark     string    `json:"text_version"`
	Poll     *poll     `json:"poll"`
}

type poll struct {
	Multiple bool   `json:"multiple"`
	Voters   int    `json:"voters"`
	Closed   bool   `json:"closed"`
	ClosesAt string `json:"closes_at"`
	Total    int    `json:"total"`
	Options  []struct {
		Number int    `json:"number"`
		Label  string `json:"label"`
		Votes  int    `json:"votes"`
	} `json:"options"`
}

// pollLines enseña los resultados; votar es de personas, así que no hay herramienta para hacerlo.
func (t *text) pollLines(p *poll) {
	if p == nil {
		return
	}
	state := "abierta"
	if p.Closed {
		state = "cerrada"
	}
	if p.ClosesAt != "" && !p.Closed {
		state += ", cierra " + p.ClosesAt
	}
	if p.Multiple {
		t.line("Encuesta %s de varias respuestas, %d personas y %d votos (votan las personas):", state, p.Voters, p.Total)
	} else {
		t.line("Encuesta %s, %d votos (votan las personas):", state, p.Total)
	}
	t.open()
	for _, o := range p.Options {
		t.line("%d. %s: %d", o.Number, t.inline(o.Label, 120), o.Votes)
	}
	t.close()
}

type discussionListInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Category string `json:"category,omitempty" jsonschema:"slug de la categoría"`
	Query    string `json:"query,omitempty" jsonschema:"texto y filtros como en search_discussions: autor:, etiqueta:, categoria:, is:sin-responder, orden:votos…"`
	Label    string `json:"label,omitempty" jsonschema:"nombre de una etiqueta del proyecto"`
	Reason   string `json:"state_reason,omitempty" jsonschema:"solo las cerradas como resolved, outdated o duplicate"`
	State    string `json:"state,omitempty" jsonschema:"abierta o cerrada"`
	Answered *bool  `json:"answered,omitempty" jsonschema:"solo preguntas: respondidas (true) o no"`
	Author   string `json:"author,omitempty" jsonschema:"solo las que abrió esa cuenta; yo eres tú"`
	Sort     string `json:"sort,omitempty" jsonschema:"votes: las más votadas primero; sin él, las de actividad más reciente"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type discussionRef struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número de la discusión"`
	textInput
}

type getDiscussionInput struct {
	discussionRef
	Comments bool `json:"comments,omitempty" jsonschema:"true: solo los comentarios, de 20 en 20"`
	cursorInput
	textFromInput
}

type discussionOpenInput struct {
	idemInput
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Category string `json:"category" jsonschema:"slug de la categoría (list_discussions las dice)"`
	Title    string `json:"title"`
	Body     string `json:"body" jsonschema:"texto en Markdown; si la categoría tiene plantilla (contributing), rellénala"`
	// PollOptions solo vale en las categorías de encuestas; lo decide la API.
	PollOptions  []string `json:"poll_options,omitempty" jsonschema:"solo en una categoría de encuesta: de 2 a 8 opciones"`
	PollClosesAt string   `json:"poll_closes_at,omitempty" jsonschema:"encuesta: cierre opcional, AAAA-MM-DD (UTC) o RFC 3339"`
	PollMultiple bool     `json:"poll_multiple,omitempty" jsonschema:"encuesta: cada persona puede elegir varias opciones"`
}

type discussionSetInput struct {
	Project string  `json:"project" jsonschema:"org/proyecto"`
	Number  int     `json:"number,omitempty" jsonschema:"número de la discusión"`
	State   string  `json:"state,omitempty" jsonschema:"abierta o cerrada"`
	Answer  *string `json:"answer_comment_id,omitempty" jsonschema:"id del comentario que responde la pregunta; vacío lo quita"`
	Reason  string  `json:"state_reason,omitempty" jsonschema:"al cerrar, opcional: resolved (resuelta), outdated (desactualizada) o duplicate (duplicada)"`
	Of      int     `json:"duplicate_of,omitempty" jsonschema:"con duplicate: número de la discusión original"`
	Title   string  `json:"title,omitempty" jsonschema:"título nuevo (con to_issue, el del issue)"`
	Body    string  `json:"body,omitempty" jsonschema:"texto nuevo en Markdown, entero"`
	Mark    string  `json:"text_version,omitempty" jsonschema:"la marca que dio get_discussion: si el título o el texto ya son otros, no se escribe"`
	// Lo de quien mantiene el proyecto, persona o agente.
	Category  string `json:"category,omitempty" jsonschema:"slug de la categoría nueva (o la de la discusión, con from_issue)"`
	ToIssue   bool   `json:"to_issue,omitempty" jsonschema:"convertir la discusión en un issue"`
	FromIssue int    `json:"from_issue,omitempty" jsonschema:"número de un issue que se convierte en discusión; pide category y no lleva number"`
	Pinned    *bool  `json:"pinned,omitempty" jsonschema:"true: fijarla arriba de la lista y en el inicio del proyecto; false: soltarla"`
	idemInput
}

// closedState es el estado con su motivo: «cerrada (duplicate de 3)».
func (d discussion) closedState() string {
	switch {
	case d.Reason == "":
		return enClaraF(d.State)
	case d.Original > 0:
		return enClaraF(d.State) + " (" + enClaraF(d.Reason) + " de " + strconv.Itoa(d.Original) + ")"
	}
	return enClaraF(d.State) + " (" + enClaraF(d.Reason) + ")"
}

// answeredMark es « · sin responder» o « · respondida» en una pregunta; nada en lo demás.
func (d discussion) answeredMark() string {
	switch {
	case d.Answered == nil:
		return ""
	case *d.Answered:
		return " · respondida"
	}
	return " · sin responder"
}

func registerDiscussions(srv *mcp.Server, s *session) {
	registerDiscussionSearch(srv, s) // busqueda_discusiones.go
	add(srv, "list_discussions", "Listar discusiones", "Las discusiones de un proyecto y sus categorías. Son aparte de los issues.", true, s.listDiscussions)
	add(srv, "get_discussion", "Leer una discusión", "Una discusión con sus últimos comentarios.", true, s.getDiscussion)
	addCreate(srv, "open_discussion", "Abrir una discusión", "Abre una discusión (un fallo, open_issue); mira antes list_discussions. En una encuesta, poll_options (votan personas). Pide project.comment.", s.openDiscussion)
	addCreate(srv, "set_discussion", "Cambiar una discusión", "Edita, cierra o reabre tu discusión, o marca el comentario que responde tu pregunta (directo, no dentro de un hilo). Fijar, cambiar de categoría y convertir es de quien mantiene (project.settings).", s.setDiscussion)
	add(srv, "edit_discussion_category", "Categorías de discusión", "Crea, edita, ordena, archiva, restaura o borra una categoría. Borrar solo vale para una que no es de origen y no tiene discusiones. Es de quien mantiene el proyecto (project.settings).", false, s.editDiscussionCategory)
}

type discussionCategoryInput struct {
	Project     string  `json:"project" jsonschema:"org/proyecto"`
	Action      string  `json:"action" jsonschema:"create, update, move_up, move_down, archive, restore o delete"`
	Category    string  `json:"category,omitempty" jsonschema:"slug de la categoría (list_discussions las dice); no con create"`
	Name        *string `json:"name,omitempty" jsonschema:"create y update"`
	Description *string `json:"description,omitempty" jsonschema:"create y update"`
	Kind        string  `json:"kind,omitempty" jsonschema:"create: general, pregunta, anuncio o encuesta (cada discusión lleva opciones para votar)"`
}

func (s *session) editDiscussionCategory(ctx context.Context, in discussionCategoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/discussion-categories"
	body := map[string]any{}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.Description != nil {
		body["description"] = *in.Description
	}
	if in.Action == "create" {
		body["kind"] = in.Kind
		var out struct {
			Slug string `json:"slug"`
		}
		if err := s.post(ctx, base, body, &out); err != nil {
			return "", err
		}
		return s.dice("Creada la categoría ") + out.Slug + s.dice(" en ") + in.Project + ".", nil
	}
	slug := strings.TrimSpace(in.Category)
	if slug == "" || slug == "." || slug == ".." {
		return "", errors.New("falta «category»: el slug de la categoría")
	}
	method := http.MethodPatch
	switch in.Action {
	case "update":
	case "move_up":
		body = map[string]any{"move": "up"}
	case "move_down":
		body = map[string]any{"move": "down"}
	case "archive":
		body = map[string]any{"archived": true}
	case "restore":
		body = map[string]any{"archived": false}
	case "delete":
		method, body = http.MethodDelete, nil
	default:
		return "", errors.New("«action» es create, update, move_up, move_down, archive, restore o delete")
	}
	var payload any
	if body != nil {
		payload = body
	}
	if err := s.call(ctx, method, base+"/"+url.PathEscape(slug), payload, nil); err != nil {
		return "", err
	}
	return s.dice("Hecho."), nil
}

func (s *session) listDiscussions(ctx context.Context, in discussionListInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"30"}}
	if in.Category != "" {
		q.Set("category", in.Category)
	}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Label != "" {
		q.Set("label", in.Label)
	}
	if in.Reason != "" {
		q.Set("state_reason", in.Reason)
	}
	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Answered != nil {
		q.Set("answered", strconv.FormatBool(*in.Answered))
		if !*in.Answered && in.State == "" && in.Reason == "" {
			q.Set("state", "abierta")
		}
	}
	if in.Author != "" {
		q.Set("author", in.Author)
	}
	if in.Sort != "" {
		q.Set("sort", in.Sort)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[discussion]
	if err := s.get(ctx, base+"/discussions?"+q.Encode(), &list); err != nil {
		return "", err
	}
	var cats struct {
		Data []struct {
			Slug     string `json:"slug"`
			Kind     string `json:"kind"`
			Archived bool   `json:"archived"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/discussion-categories?archived=true&limit=100", &cats); err != nil {
		return "", err
	}
	var slugs []string
	for _, c := range cats.Data {
		if c.Kind == "encuesta" {
			c.Slug += " (encuesta)"
		}
		if c.Archived {
			c.Slug += " (archivada)"
		}
		slugs = append(slugs, c.Slug)
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay discusiones.")
	}
	t.open()
	for _, d := range list.Data {
		t.line("%d · %s · %s%s · %d votos · %s · de %s", d.Number, t.inline(d.Category, 40), d.closedState(), d.answeredMark(), d.Votes, t.inline(d.Title, 120), t.who(d.Author))
		if d.Snippet != "" {
			t.line("  %s", t.inline(d.Snippet, 200))
		}
	}
	t.line("Categorías: %s", t.inline(orNone(slugs), 400))
	t.close()
	if list.Next != "" {
		t.line("Hay más: repite la misma lista con cursor=%q.", list.Next)
	}
	return t.finish(), nil
}

func (s *session) getDiscussion(ctx context.Context, in getDiscussionInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.TextFrom != "" {
		return s.threadTextRest(ctx, base+"/discussions/"+strconv.Itoa(in.Number), in.TextFrom, in.textInput)
	}
	if in.Comments || in.Cursor != "" {
		return s.commentsPage(ctx, base+"/discussions/"+strconv.Itoa(in.Number), in.Cursor, in.textInput)
	}
	sheet := base + "/discussions/" + strconv.Itoa(in.Number) + "?limit=100"
	var d discussion
	if err := s.get(ctx, sheet, &d); err != nil {
		return "", err
	}
	// Las páginas van de lo más antiguo a lo más nuevo: se siguen (con tope) y quedan los últimos 12.
	cs := d.Thread[max(len(d.Thread)-12, 0):]
	var accepted *comment // la respuesta marcada sale aunque no esté entre los últimos
	keep := func(page []comment) {
		for _, c := range page {
			if d.Answer != "" && c.ID == d.Answer {
				c := c
				accepted = &c
			}
		}
	}
	keep(d.Thread)
	for n := 0; d.Next != "" && n < 20; n++ {
		var next discussion
		s.drop()
		if err := s.get(ctx, sheet+"&cursor="+url.QueryEscape(d.Next), &next); err != nil {
			return "", err
		}
		keep(next.Thread)
		cs, d.Next = append(cs, next.Thread...), next.Next
		cs = cs[max(len(cs)-12, 0):]
	}
	t := newText(ctx, in.textInput)
	t.inProject(d.URL)
	t.line("Discusión %d de %s · %s%s · %d votos", d.Number, in.Project, d.closedState(), d.answeredMark(), d.Votes)
	if d.Locked {
		t.line("Está bloqueada: no admite respuestas.")
	}
	for _, why := range d.Why {
		t.line("%s", t.inline(why, 200))
	}
	t.open()
	t.line("%s · de %s", t.inline(d.Category, 40), t.who(d.Author))
	t.line("  %s", t.inline(d.Title, 200))
	t.longMarkdown(d.Body, 0, 4000, "body")
	t.close()
	s.issueImages(ctx, t, d.Body)
	t.pollLines(d.Poll)
	if d.Mark != "" {
		t.line("text_version: %s", t.inline(d.Mark, 40))
	}
	if accepted != nil && !slices.ContainsFunc(cs, func(c comment) bool { return c.ID == accepted.ID }) {
		cs = append([]comment{*accepted}, cs...)
	}
	if n := d.Comments - len(cs); n > 0 {
		t.line("\n(%d comentarios omitidos: léelos desde el primero con comments=true)", n)
	}
	for _, c := range cs {
		mark := ""
		if c.Reply {
			mark = "↳ "
		}
		if c.ID == d.Answer {
			mark += "Respuesta marcada. "
		}
		t.line("\n%sComentario %s, %s:", mark, c.ID, c.CreatedAt.Format(time.DateOnly))
		t.open()
		t.line("de %s:", t.who(c.Author))
		t.longMarkdown(c.Body, 0, 1200, c.ID)
		t.close()
		s.issueImages(ctx, t, c.Body)
	}
	t.line("\n%s", d.URL)
	if !d.Locked {
		t.line("Para responder: comment con discussion=%d; dentro de un hilo, thread_id con el id de un comentario sin ↳.", in.Number)
		if d.Answered != nil {
			t.line("La respuesta la marca quien preguntó o quien modera (set_discussion con answer_comment_id, un comentario sin ↳); si no eres ninguno, basta con responder.")
		}
	}
	return t.finish(), nil
}

func (s *session) openDiscussion(ctx context.Context, in discussionOpenInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d discussion
	body := map[string]any{"category": in.Category, "title": in.Title, "body": in.Body}
	if len(in.PollOptions) > 0 {
		body["poll_options"] = in.PollOptions
	}
	if in.PollClosesAt != "" {
		body["poll_closes_at"] = in.PollClosesAt
	}
	if in.PollMultiple {
		body["poll_multiple"] = true
	}
	if err := s.post(ctx, base+"/discussions", body, &d); err != nil {
		return "", err
	}
	n := strconv.Itoa(d.Number)
	return "Abierta la discusión " + n + " de " + in.Project + ": " + d.URL + "\nLas respuestas, con get_discussion (number=" + n + ") o wait_for." +
		s.deshacer("set_discussion con number="+n+" y state=cerrada la cierra"), nil
}

func (s *session) setDiscussion(ctx context.Context, in discussionSetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.FromIssue != 0 {
		var d discussion
		if err := s.post(ctx, base+"/issues/"+strconv.Itoa(in.FromIssue)+"/convert", map[string]any{"category": in.Category}, &d); err != nil {
			return "", err
		}
		return "El issue " + strconv.Itoa(in.FromIssue) + " de " + in.Project + " es ahora la discusión " + strconv.Itoa(d.Number) + ": " + d.URL, nil
	}
	path := base + "/discussions/" + strconv.Itoa(in.Number)
	if in.ToIssue {
		body := map[string]any{}
		if in.Title != "" {
			body["title"] = in.Title
		}
		var made struct {
			Number int    `json:"number"`
			URL    string `json:"url"`
		}
		if err := s.post(ctx, path+"/convert", body, &made); err != nil {
			return "", err
		}
		return "La discusión " + strconv.Itoa(in.Number) + " de " + in.Project + " es ahora el issue " + strconv.Itoa(made.Number) + ": " + made.URL, nil
	}
	body := map[string]any{}
	for k, v := range map[string]string{"title": in.Title, "body": in.Body, "text_version": in.Mark, "category": in.Category} {
		if v != "" {
			body[k] = v
		}
	}
	if in.State != "" {
		body["state"] = in.State
	}
	if in.Answer != nil {
		body["answer_comment_id"] = *in.Answer
	}
	if in.Reason != "" {
		body["state_reason"] = in.Reason
	}
	if in.Of != 0 {
		body["duplicate_of"] = in.Of
	}
	if in.Pinned != nil {
		body["pinned"] = *in.Pinned
	}
	var d discussion
	if err := s.call(ctx, http.MethodPatch, path, body, &d); err != nil {
		return "", err
	}
	pin := ""
	if in.Pinned != nil {
		pin = ", sin fijar"
		if *in.Pinned {
			pin = ", fijada"
		}
	}
	return "Discusión " + strconv.Itoa(d.Number) + " de " + in.Project + ": " + d.closedState() + pin + ".", nil
}
