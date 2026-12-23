package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAccountSteps(srv *mcp.Server, s *session) {
	add(srv, "account_first_steps", "Primeros pasos de la cuenta", "Qué le falta a la cuenta para empezar. Solo token de persona: lo que pide su presencia díselo, no lo intentes.", true, s.accountFirstSteps)
}

func (s *session) accountFirstSteps(ctx context.Context, in textInput) (string, error) {
	var out struct {
		Done  int `json:"done"`
		Total int `json:"total"`
		Steps []struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
			Done   bool   `json:"done"`
			URL    string `json:"url"`
		} `json:"steps"`
	}
	if err := s.get(ctx, "/api/v1/user/first-steps", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in)
	t.line("%d de %d hechos.", out.Done, out.Total)
	for _, st := range out.Steps {
		if st.Done {
			t.line("[x] %s", st.Title)
			continue
		}
		t.line("[ ] %s: %s %s", st.Title, st.Detail, st.URL)
	}
	return t.finish(), nil
}
