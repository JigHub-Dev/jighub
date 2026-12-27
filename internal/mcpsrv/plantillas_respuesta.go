package mcpsrv

// Respuestas guardadas y plantillas de respuesta en MCP: con project, las del proyecto y su organización; con org, las de la
// organización; sin ninguno, las propias de la persona del token.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type replyTemplate struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Scope string `json:"scope"`
	Text  string `json:"text"`
	URL   string `json:"url"` // solo al crearla
}

// shown es el texto que se enseña: con las variables puestas si las hay.
func (x replyTemplate) shown() string {
	if x.Text != "" {
		return x.Text
	}
	return x.Body
}

type replyTemplatesInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; vacío: las respuestas guardadas de la persona del token"`
	Org     string `json:"org,omitempty" jsonschema:"organización: solo sus plantillas, sin project"`
	Number  int    `json:"number,omitempty" jsonschema:"número de la conversación, para {numero}"`
	Author  string `json:"author,omitempty" jsonschema:"quién la abrió, para {autor}"`
	textFromInput
	textInput
}

type saveReplyInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: plantilla del proyecto; vacío: respuesta propia"`
	Org     string `json:"org,omitempty" jsonschema:"organización: plantilla de todos sus proyectos, sin project"`
	ID      string `json:"id,omitempty" jsonschema:"el id de la que cambias; vacío crea una"`
	Title   string `json:"title,omitempty" jsonschema:"título, hasta 60 caracteres"`
	Body    string `json:"body,omitempty" jsonschema:"texto en Markdown; admite {autor}, {yo}, {proyecto} y {numero}"`
	idemInput
}

type replyRefInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto si es una plantilla del proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"organización si es una plantilla suya"`
	ID      string `json:"id" jsonschema:"el id que da reply_templates"`
}

func registerReplyTemplates(srv *mcp.Server, s *session) {
	add(srv, "reply_templates", "Plantillas de respuesta", "Plantillas de respuesta del proyecto o de la organización o, sin ninguno, las tuyas. Míralas antes de comentar.", true, s.replyTemplates)
	addCreate(srv, "save_reply_template", "Guardar una plantilla de respuesta", "Crea o cambia (con id) una plantilla del proyecto (project.settings), de la organización (org.defaults) o una respuesta guardada de la persona.", s.saveReplyTemplate)
	add(srv, "delete_reply_template", "Borrar una plantilla de respuesta", "Borra una plantilla del proyecto o de la organización, o una respuesta guardada. No se puede deshacer.", false, s.deleteReplyTemplate)
}

func replyTemplatesPath(project, org string) (string, error) {
	if org != "" {
		if project != "" {
			return "", errors.New("«project» u «org», no los dos")
		}
		base, err := orgPath(org)
		if err != nil {
			return "", err
		}
		return base + "/reply-templates", nil
	}
	if project == "" {
		return "/api/v1/user/saved-replies", nil
	}
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return base + "/reply-templates", nil
}

func (s *session) replyTemplates(ctx context.Context, in replyTemplatesInput) (string, error) {
	path, err := replyTemplatesPath(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"100"}}
	if in.Number > 0 {
		q.Set("number", strconv.Itoa(in.Number))
	}
	if in.Author != "" {
		q.Set("author", in.Author)
	}
	var list []replyTemplate
	for n := 0; n < 3; n++ {
		var d struct {
			Data []replyTemplate `json:"data"`
			Next string          `json:"next_cursor"`
		}
		if err := s.get(ctx, path+"?"+q.Encode(), &d); err != nil {
			return "", err
		}
		list = append(list, d.Data...)
		if d.Next == "" {
			break
		}
		q.Set("cursor", d.Next)
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		texts := map[string]string{}
		for _, x := range list {
			texts[x.ID] = x.shown()
		}
		return t.restOf(in.TextFrom, false, texts)
	}
	if len(list) == 0 {
		t.line("No hay ninguna.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list {
		de := map[string]string{"project": " (del proyecto)", "organization": " (de la organización)"}[x.Scope]
		t.line("- %s: %s%s", x.ID, t.inline(x.Title, 80), de)
		t.longMarkdown(x.shown(), 0, 1500, x.ID)
	}
	return t.finish(), nil
}

func (s *session) saveReplyTemplate(ctx context.Context, in saveReplyInput) (string, error) {
	path, err := replyTemplatesPath(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Title != "" {
		body["title"] = in.Title
	}
	if in.Body != "" {
		body["body"] = in.Body
	}
	method := http.MethodPost
	if in.ID != "" {
		method, path = http.MethodPatch, path+"/"+url.PathEscape(in.ID)
	}
	if len(body) == 0 {
		return "", errors.New("falta «title» y «body»")
	}
	var x replyTemplate
	if err := s.call(ctx, method, path, body, &x); err != nil {
		return "", err
	}
	said := "Guardada: " + x.ID
	if x.URL != "" {
		said += "\n" + oneLine(x.URL, 300)
	}
	if method == http.MethodPost {
		said += s.deshacer("delete_reply_template con id=" + oneLine(x.ID, 40) + " la borra")
	}
	return said, nil
}

func (s *session) deleteReplyTemplate(ctx context.Context, in replyRefInput) (string, error) {
	path, err := replyTemplatesPath(in.Project, in.Org)
	if err != nil {
		return "", err
	}
	if in.ID == "" {
		return "", errors.New("falta «id»")
	}
	if err := s.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(in.ID), nil, nil); err != nil {
		return "", err
	}
	return s.dice("Borrada."), nil
}
