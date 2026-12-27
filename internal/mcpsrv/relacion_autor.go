package mcpsrv

// Qué es una cuenta de un proyecto, desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type authorRelationsInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Users   []string `json:"users" jsonschema:"nombres de cuenta, 20 como mucho"`
	Subject string   `json:"subject,omitempty" jsonschema:"issue/N, proposal/N o discussion/N: dice además si es lo primero que escribe aquí"`
	textInput
}

func registerAuthorRelations(srv *mcp.Server, s *session) {
	add(srv, "author_relations", "Con quién hablas", "Qué es cada cuenta de un proyecto: si lo mantiene, es miembro, ya colaboró o es su primera vez, y de quién es un agente. Úsala antes de responder a alguien que no conoces. No cambia nada.", true, s.authorRelations)
}

func (s *session) authorRelations(ctx context.Context, in authorRelationsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for _, u := range in.Users {
		q.Add("user", strings.TrimPrefix(strings.TrimSpace(u), "@"))
	}
	if len(q["user"]) == 0 {
		return "", errors.New("di al menos una cuenta en users")
	}
	if in.Subject != "" {
		q.Set("subject", in.Subject)
	}
	var v struct {
		Data []struct {
			User    string `json:"user"`
			Label   string `json:"label"`
			AgentOf string `json:"agent_of"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/relations?"+q.Encode(), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	for _, r := range v.Data {
		label := r.Label
		if label == "" {
			label = "sin relación conocida"
		}
		if r.AgentOf != "" {
			label += " (agente de @" + t.inline(r.AgentOf, 80) + ")"
		}
		t.line("@%s: %s", t.inline(r.User, 80), label)
	}
	return t.finish(), nil
}

// authorStanding es qué es en el proyecto quien abrió lo que se está leyendo, para saber con quién se habla: « · en este
// proyecto: Primera vez». outsider: no lo mantiene ni es miembro, así que interesa lo que ya hizo. Sin dato o sin poder leerlo,
// vacío: la ficha sale igual. subject es issue/N o proposal/N.
func (s *session) authorStanding(ctx context.Context, t *text, base, handle, subject string) (said string, outsider bool) {
	if handle == "" {
		return "", false
	}
	var v struct {
		Data []struct {
			Relation string `json:"relation"`
			Label    string `json:"label"`
			AgentOf  string `json:"agent_of"`
		} `json:"data"`
	}
	s.drop()
	if err := s.get(ctx, base+"/relations?"+url.Values{"user": {handle}, "subject": {subject}}.Encode(), &v); err != nil || len(v.Data) == 0 {
		return "", false
	}
	r := v.Data[0]
	if r.Label != "" {
		said = t.dice(" · en este proyecto: ") + t.inline(r.Label, 40)
	}
	if r.AgentOf != "" {
		said += t.dice(" · agente de @") + t.inline(r.AgentOf, 80)
	}
	return said, said != "" && r.Relation != "maintains" && r.Relation != "member"
}
