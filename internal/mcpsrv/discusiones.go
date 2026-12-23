package mcpsrv

// Discusiones en MCP: listar, leer y abrir. Se responde con `comment` (discussion).

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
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
	Thread   []comment `json:"thread"`
	Next     string    `json:"thread_next_cursor"`
}

type discussionListInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Category string `json:"category,omitempty" jsonschema:"slug de la categoría"`
	Query    string `json:"query,omitempty" jsonschema:"texto en el título"`
	Label    string `json:"label,omitempty" jsonschema:"nombre de una etiqueta del proyecto"`
	Reason   string `json:"state_reason,omitempty" jsonschema:"solo las cerradas como resolved, outdated o duplicate"`
	textInput
}

type discussionRef struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Number  int    `json:"number" jsonschema:"número de la discusión"`
	textInput
}

type discussionOpenInput struct {
	Project  string `json:"project" jsonschema:"organización/proyecto"`
	Category string `json:"category" jsonschema:"slug de la categoría (list_discussions las dice)"`
	Title    string `json:"title"`
	Body     string `json:"body" jsonschema:"texto en Markdown"`
}

type discussionSetInput struct {
	Project string  `json:"project" jsonschema:"organización/proyecto"`
	Number  int     `json:"number" jsonschema:"número de la discusión"`
	State   string  `json:"state,omitempty" jsonschema:"abierta o cerrada"`
	Answer  *string `json:"answer_comment_id,omitempty" jsonschema:"id del comentario que responde la pregunta; vacío lo quita"`
	Reason  string  `json:"state_reason,omitempty" jsonschema:"al cerrar, opcional: resolved (resuelta), outdated (desactualizada) o duplicate (duplicada)"`
	Of      int     `json:"duplicate_of,omitempty" jsonschema:"con duplicate: número de la discusión original"`
}

// closedState es el estado con su motivo: «cerrada (duplicate de 3)».
func (d discussion) closedState() string {
	switch {
	case d.Reason == "":
		return d.State
	case d.Original > 0:
		return d.State + " (" + d.Reason + " de " + strconv.Itoa(d.Original) + ")"
	}
	return d.State + " (" + d.Reason + ")"
}

func registerDiscussions(srv *mcp.Server, s *session) {
	add(srv, "list_discussions", "Listar discusiones", "Las discusiones de un proyecto y sus categorías. Son aparte de los issues.", true, s.listDiscussions)
	add(srv, "get_discussion", "Leer una discusión", "Una discusión con sus últimos comentarios.", true, s.getDiscussion)
	add(srv, "open_discussion", "Abrir una discusión", "Abre una discusión (una pregunta o una idea; para un fallo, open_issue). Mira antes list_discussions. El token necesita project.comment.", false, s.openDiscussion)
	add(srv, "set_discussion", "Cerrar o responder una discusión", "Cierra (con motivo si quieres) o reabre una discusión tuya, o marca qué comentario responde tu pregunta (get_discussion da los id).", false, s.setDiscussion)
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
	var list struct {
		Data []discussion `json:"data"`
	}
	if err := s.get(ctx, base+"/discussions?"+q.Encode(), &list); err != nil {
		return "", err
	}
	var cats struct {
		Data []struct {
			Slug string `json:"slug"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/discussion-categories", &cats); err != nil {
		return "", err
	}
	var slugs []string
	for _, c := range cats.Data {
		slugs = append(slugs, c.Slug)
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay discusiones.")
	}
	t.open()
	for _, d := range list.Data {
		t.line("%d · %s · %s · %d votos · %s · de %s", d.Number, t.inline(d.Category, 40), d.closedState(), d.Votes, t.inline(d.Title, 120), t.who(d.Author))
	}
	t.line("Categorías: %s", t.inline(orNone(slugs), 400))
	t.close()
	return t.finish(), nil
}

func (s *session) getDiscussion(ctx context.Context, in discussionRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	sheet := base + "/discussions/" + strconv.Itoa(in.Number) + "?limit=100"
	var d discussion
	if err := s.get(ctx, sheet, &d); err != nil {
		return "", err
	}
	// Las páginas van de lo más antiguo a lo más nuevo: se siguen (con tope) y quedan los últimos 12.
	cs := d.Thread[max(len(d.Thread)-12, 0):]
	for n := 0; d.Next != "" && n < 20; n++ {
		var next discussion
		s.drop()
		if err := s.get(ctx, sheet+"&cursor="+url.QueryEscape(d.Next), &next); err != nil {
			return "", err
		}
		cs, d.Next = append(cs, next.Thread...), next.Next
		cs = cs[max(len(cs)-12, 0):]
	}
	t := newText(ctx, in.textInput)
	t.inProject(d.URL)
	t.line("Discusión %d de %s · %s · %d votos", d.Number, in.Project, d.closedState(), d.Votes)
	if d.Locked {
		t.line("Está bloqueada: no admite respuestas.")
	}
	t.open()
	t.line("%s · de %s", t.inline(d.Category, 40), t.who(d.Author))
	t.line("  %s", t.inline(d.Title, 200))
	t.markdown(d.Body, 4000)
	t.close()
	if n := d.Comments - len(cs); n > 0 {
		t.line("\n(%d comentarios omitidos; están en %s)", n, d.URL)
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
		t.markdown(c.Body, 1200)
		t.close()
	}
	t.line("\n%s", d.URL)
	return t.finish(), nil
}

func (s *session) openDiscussion(ctx context.Context, in discussionOpenInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d discussion
	if err := s.post(ctx, base+"/discussions", map[string]any{"category": in.Category, "title": in.Title, "body": in.Body}, &d); err != nil {
		return "", err
	}
	return "Abierta la discusión " + strconv.Itoa(d.Number) + " de " + in.Project + ": " + d.URL, nil
}

func (s *session) setDiscussion(ctx context.Context, in discussionSetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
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
	var d discussion
	if err := s.call(ctx, http.MethodPatch, base+"/discussions/"+strconv.Itoa(in.Number), body, &d); err != nil {
		return "", err
	}
	return "Discusión " + strconv.Itoa(d.Number) + " de " + in.Project + ": " + d.closedState() + ".", nil
}
