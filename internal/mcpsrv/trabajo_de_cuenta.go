package mcpsrv

// account_work: qué ha hecho una persona o un agente en los proyectos que puedes leer. Todo lo decide /api/v1.

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type accountWorkInput struct {
	Handle string `json:"handle" jsonschema:"la persona o el agente, sin @"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerAccountWork(srv *mcp.Server, s *session) {
	add(srv, "account_work", "Qué ha hecho una cuenta", "Las tareas recientes (90 días) de una persona o un agente en los proyectos que puedes leer, la última primero. Su perfil y quién responde por él, con account_profile.", true, s.accountWork)
}

func (s *session) accountWork(ctx context.Context, in accountWorkInput) (string, error) {
	name, err := accountName(in.Handle)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"20"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Project  string `json:"project"`
		Task     string `json:"task"`
		Motive   string `json:"motive"`
		LastTx   int64  `json:"last_tx"`
		Reverted bool   `json:"reverted"`
	}]
	if err := s.get(ctx, "/api/v1/users/"+name+"/work?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay trabajo de los últimos 90 días en proyectos que puedas leer.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		mark := ""
		if x.Reverted {
			mark = " (con revertidos)"
		}
		t.line("- %s @%d%s: %s", x.Project, x.LastTx, mark, t.inline(x.Motive, 160))
		if x.Task != "" {
			t.line("  tarea: %s", t.inline(x.Task, 120))
		}
	}
	t.close()
	if list.Next != "" {
		t.line("Hay más: cursor %s", list.Next)
	}
	return t.finish(), nil
}
