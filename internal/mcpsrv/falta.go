package mcpsrv

import (
	"context"
	"strconv"
)

// proposalMissing es get_review con `missing`: la lista de lo que falta para unir (GET …/proposals/{n}/missing).
func (s *session) proposalMissing(ctx context.Context, base string, in reviewInput) (string, error) {
	var m struct {
		Number  int    `json:"number"`
		Version int    `json:"version"`
		State   string `json:"state"`
		Ready   bool   `json:"ready"`
		Items   []struct {
			Key      string `json:"key"`
			State    string `json:"state"`
			Title    string `json:"title"`
			Detail   string `json:"detail"`
			Who      string `json:"who"`
			Action   string `json:"action"`
			Optional bool   `json:"optional"`
		} `json:"items"`
	}
	if err := s.get(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"/missing", &m); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	ready := "no puedes unirla todavía"
	if m.Ready {
		ready = "puedes unirla"
	}
	t.line("Propuesta #%d · %s · versión %d: %s.", m.Number, enClaraF(m.State), m.Version, ready)
	// Los textos llevan nombres, rutas y motivos escritos por otros.
	t.open()
	for _, n := range m.Items {
		state := map[string]string{"done": "cumplido", "missing": "falta", "blocked": "bloquea"}[n.State]
		if n.Optional {
			state += " (no impide unir)"
		}
		t.line("%s [%s]: %s", state, t.inline(n.Key, 40), t.inline(n.Title, 200))
		if n.State == "done" {
			continue
		}
		if n.Detail != "" {
			t.line("  %s", t.inline(n.Detail, 600))
		}
		if n.Who != "" {
			t.line("  quién: %s", t.inline(n.Who, 200))
		}
		if n.Action != "" {
			t.line("  qué hacer: %s", t.inline(n.Action, 300))
		}
	}
	t.close()
	return t.finish(), nil
}
