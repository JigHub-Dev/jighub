package mcpsrv

// agent_activity: qué ha hecho un agente. Todo lo decide /api/v1.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type agentActivityInput struct {
	Agent   string `json:"agent,omitempty" jsonschema:"el agente, sin @; vacío: tú mismo, si la conexión es de un agente"`
	From    string `json:"from,omitempty" jsonschema:"desde, AAAA-MM-DD; sin nada, los últimos 7 días"`
	Until   string `json:"until,omitempty" jsonschema:"hasta, AAAA-MM-DD, incluido"`
	Days    int    `json:"days,omitempty" jsonschema:"sin from: cuántos días hacia atrás, contando hoy (1 a 366)"`
	Org     string `json:"org,omitempty" jsonschema:"solo lo de esa organización; a su dueña le hace falta para ver el agente de otra persona"`
	Project string `json:"project,omitempty" jsonschema:"solo lo de ese proyecto, org/proyecto"`
	Kind    string `json:"kind,omitempty" jsonschema:"solo un tipo: cambio, propuesta, issue, discusion, comentario, ejecucion o auditoria"`
	Summary bool   `json:"summary,omitempty" jsonschema:"true: solo cuántas acciones de cada tipo y en cada proyecto"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerAgentActivity(srv *mcp.Server, s *session) {
	add(srv, "agent_activity", "Qué ha hecho un agente", "Acciones de un agente en un periodo, la última primero, o resumen (summary). Lo lee él, quien responde por él (con account.sessions) y la dueña de una organización (org).", true, s.agentActivity)
}

func (s *session) agentActivity(ctx context.Context, in agentActivityInput) (string, error) {
	name, err := s.ownAgent(in.Agent)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for k, v := range map[string]string{"from": in.From, "until": in.Until, "org": in.Org, "project": in.Project, "kind": in.Kind} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	if in.Days != 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	path := "/api/v1/agents/" + url.PathEscape(name) + "/activity"
	t := newText(ctx, in.textInput)
	if in.Summary {
		type count struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}
		var d struct {
			From     time.Time `json:"from"`
			Until    time.Time `json:"until"`
			Org      string    `json:"org"`
			Total    int       `json:"total"`
			Kinds    []count   `json:"kinds"`
			Projects []count   `json:"projects"`
			Tokens   int64     `json:"tokens"`
		}
		if err := s.get(ctx, path+"/summary?"+q.Encode(), &d); err != nil {
			return "", err
		}
		t.line("Del %s al %s: %d acciones.", d.From.Format("2006-01-02"), d.Until.Format("2006-01-02"), d.Total)
		if d.Org != "" {
			t.line("Solo lo de la organización %s.", d.Org)
		}
		for _, group := range [][]count{d.Kinds, d.Projects} {
			for _, c := range group {
				t.line("- %s: %d", c.Name, c.Count)
			}
		}
		if d.Tokens > 0 {
			t.line("Tokens enviados: %d", d.Tokens)
		}
		return t.finish(), nil
	}
	q.Set("limit", "30")
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		At      time.Time `json:"at"`
		Kind    string    `json:"kind"`
		Org     string    `json:"org"`
		Project string    `json:"project"`
		Ref     string    `json:"ref"`
		Title   string    `json:"title"`
		State   string    `json:"state"`
	}]
	if err := s.get(ctx, path+"?"+q.Encode(), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		t.line("Nada en ese periodo, o nada que puedas leer.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		where := x.Project
		if where == "" {
			where = x.Org
		}
		state := ""
		if x.State != "" {
			state = " (" + enClaro(x.State) + ")"
		}
		t.line("- %s %s %s %s%s %s", x.At.Format("2006-01-02 15:04"), x.Kind, where, x.Ref, state, t.inline(x.Title, 160))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}
