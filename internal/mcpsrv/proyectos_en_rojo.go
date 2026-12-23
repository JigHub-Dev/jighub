package mcpsrv

// red_projects: cuáles de tus proyectos (o de una organización) están en rojo, en una llamada (GET /api/v1/user/red-projects).

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type redProjectsInput struct {
	Org    string `json:"org,omitempty" jsonschema:"organización (nombre corto): sus proyectos que puedes ver; sin ella, los tuyos"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type redProject struct {
	Project  string    `json:"project"`
	RedSince time.Time `json:"red_since"`
	Tip      int64     `json:"tip"`
	GreenTip int64     `json:"green_tip"`
}

func registerRedProjects(srv *mcp.Server, s *session) {
	add(srv, "red_projects", "Proyectos en rojo", "Cuáles de tus proyectos (con org, los de una organización) están en rojo según la última corrida del verificador, con desde cuándo. Úsala en vez de mirar uno por uno; el detalle de uno, con incidents y why_red.", true, s.redProjects)
}

// myRedProjects es la parte de my_work: los suyos que están en rojo. Si no hay ninguno no dice nada; si no se puede leer lo
// dice, para que callar no parezca que todo está en verde.
func (s *session) myRedProjects(ctx context.Context, t *text) {
	var d page[redProject]
	if err := s.get(ctx, "/api/v1/user/red-projects?limit=5", &d); err != nil {
		t.line("\nProyectos en rojo: %s", err)
		return
	}
	if len(d.Data) == 0 {
		return
	}
	t.line("\nProyectos tuyos en rojo:")
	t.open()
	for _, p := range d.Data {
		t.redLine(p)
	}
	t.close()
	if d.Next != "" {
		t.line("(hay más: sigue con red_projects)")
	}
}

// redLine es un proyecto en rojo en una línea.
func (t *text) redLine(p redProject) {
	green := ", nunca estuvo en verde"
	if p.GreenTip > 0 {
		green = ", último verde @" + strconv.FormatInt(p.GreenTip, 10)
	}
	t.line("- %s: en rojo desde %s, probado hasta @%d%s", t.inline(p.Project, 120), p.RedSince.UTC().Format("2006-01-02 15:04"), p.Tip, green)
}

func (s *session) redProjects(ctx context.Context, in redProjectsInput) (string, error) {
	q := url.Values{"limit": {"30"}}
	if org := strings.TrimSpace(in.Org); org != "" {
		q.Set("org", org)
	}
	var d page[redProject]
	if err := s.get(ctx, withCursor("/api/v1/user/red-projects?"+q.Encode(), in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Ninguno en rojo, según las corridas del verificador que jighub ha visto.")
		return t.finish(), nil
	}
	t.line("En rojo (hora UTC), el que lleva más tiempo primero:")
	t.open()
	for _, p := range d.Data {
		t.redLine(p)
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
