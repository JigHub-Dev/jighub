package api

import "testing"

func TestEventTouches(t *testing.T) {
	tx := int64(7)
	for _, c := range []struct {
		typ      string
		tx       *int64
		data     map[string]any
		change   int64
		proposal int32
	}{
		{"land.created", &tx, map[string]any{}, 7, 0},
		{"land.created", &tx, map[string]any{"tronco": "v1"}, 0, 0},
		{"proposal.opened", nil, map[string]any{"number": float64(3)}, 0, 3},
		{"proposal.merged", &tx, map[string]any{"number": float64(3)}, 0, 3},
		{"comment.created", nil, map[string]any{"subject": map[string]any{"kind": "proposal", "key": "4"}}, 0, 4},
		{"issue.opened", &tx, map[string]any{"number": float64(3)}, 0, 0},
	} {
		if change, proposal := eventTouches(c.typ, c.tx, c.data); change != c.change || proposal != c.proposal {
			t.Errorf("%s: %d, %d", c.typ, change, proposal)
		}
	}
}
