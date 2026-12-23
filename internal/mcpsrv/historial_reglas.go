package mcpsrv

// El historial de las reglas de un proyecto: GET …/rules/history, con sus permisos.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ruleHistoryInput struct {
	textInput
	cursorInput
	Project string `json:"project" jsonschema:"org/proyecto"`
}

type ruleEventOut struct {
	At      time.Time      `json:"at"`
	Action  string         `json:"action"`
	Result  string         `json:"result"`
	Actor   string         `json:"actor"`
	FromOrg bool           `json:"from_org"`
	Detail  map[string]any `json:"detail"`
}

func registerRuleHistory(srv *mcp.Server, s *session) {
	add(srv, "rule_history", "Historial de las reglas", "Quién cambió las reglas de un proyecto, qué frenaron y quién se las saltó. Pide project.settings.", true, s.ruleHistory)
}

func (s *session) ruleHistory(ctx context.Context, in ruleHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[ruleEventOut]
	if err := s.get(ctx, withCursor(base+"/rules/history?limit=50", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay nada apuntado sobre las reglas de este proyecto.")
		return t.finish(), nil
	}
	t.open()
	for _, e := range d.Data {
		what := e.Action
		if e.FromOrg {
			what += " (organización)"
		}
		if e.Result == "denied" {
			what += " (negado)"
		}
		who := e.Actor
		if who == "" {
			who = "jighub"
		}
		detail, _ := json.Marshal(e.Detail)
		t.line("- %s · %s · %s · %s", e.At.UTC().Format(time.RFC3339), what, who, t.inline(string(detail), 600))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
