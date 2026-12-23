package mcpsrv

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type landQueueInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Recent  int    `json:"recent,omitempty" jsonschema:"cuántos lotes cerrados, de 1 a 50; 10 por omisión"`
	textInput
}

func registerLandQueue(srv *mcp.Server, s *session) {
	add(srv, "land_queue", "Cola de land", "Quién espera para entrar al tronco y cómo fue a los últimos. Úsala si tu land tarda o chocó.", true, s.landQueue)
}

type landMember struct {
	Agent   string `json:"agent"`
	Task    string `json:"task"`
	Outcome string `json:"outcome"`
	Why     string `json:"why"`
}

func (s *session) landQueue(ctx context.Context, in landQueueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	limit := 10
	if in.Recent > 0 {
		limit = min(in.Recent, 50)
	}
	var out struct {
		Running *struct {
			ID      int64        `json:"id"`
			Phase   string       `json:"phase"`
			Seconds int64        `json:"elapsed_seconds"`
			Stuck   bool         `json:"stuck"`
			Members []landMember `json:"members"`
		} `json:"running"`
		Waiting []struct {
			Position int    `json:"position"`
			Agent    string `json:"agent"`
			Task     string `json:"task"`
			Files    int    `json:"files"`
			Seconds  int64  `json:"waiting_seconds"`
			Stuck    bool   `json:"stuck"`
		} `json:"waiting"`
		Recent []struct {
			ID      int64        `json:"id"`
			Txs     []uint64     `json:"txs"`
			Outcome string       `json:"outcome"`
			Members []landMember `json:"members"`
		} `json:"recent"`
	}
	if err := s.get(ctx, base+"/land-queue?limit="+strconv.Itoa(limit), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if out.Running == nil && len(out.Waiting) == 0 {
		t.line("Cola libre: no se une ningún lote ni espera nadie.")
		if len(out.Recent) == 0 {
			return t.finish(), nil
		}
	}
	stuck := func(x bool) string {
		if x {
			return ", atascado"
		}
		return ""
	}
	t.open() // tareas y nombres los escribe cada quien
	if r := out.Running; r != nil {
		t.line("Uniendo el lote %d (%s), %d s%s:", r.ID, t.inline(enClaro(r.Phase), 20), r.Seconds, stuck(r.Stuck))
		for _, m := range r.Members {
			t.line("  %s: %s", t.inline(m.Agent, 80), t.inline(m.Task, 200))
		}
	}
	for _, w := range out.Waiting {
		t.line("Espera %d.º %s: %s (%d arch., %d s%s)", w.Position, t.inline(w.Agent, 80), t.inline(w.Task, 200), w.Files, w.Seconds, stuck(w.Stuck))
	}
	for _, b := range out.Recent {
		t.line("Lote %d: %s %s", b.ID, t.inline(enClaro(b.Outcome), 40), txs(b.Txs))
		for _, m := range b.Members {
			if m.Outcome != "entered" {
				t.line("  %s (%s): %s. %s", t.inline(m.Agent, 80), t.inline(m.Task, 160), t.inline(enClaro(m.Outcome), 40), t.inline(m.Why, 300))
			}
		}
	}
	t.close()
	return t.finish(), nil
}
