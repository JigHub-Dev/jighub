package mcpsrv

// list_notifications con summary: cuánto te espera, sin la lista.

import (
	"context"
	"maps"
	"net/url"
	"slices"
)

func (s *session) notificationSummary(ctx context.Context, q url.Values, ti textInput) (string, error) {
	q.Set("summary", "true")
	var d struct {
		Total     int            `json:"total"`
		ByType    map[string]int `json:"by_type"`
		ByProject map[string]int `json:"by_project"`
		Truncated bool           `json:"truncated"`
	}
	if err := s.get(ctx, "/api/v1/user/notifications?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, ti)
	if d.Total == 0 {
		t.line("No te espera nada sin leer.")
		return t.finish(), nil
	}
	t.line("Sin leer: %d.", d.Total)
	if d.Truncated {
		t.line("Hay más de lo que se llegó a contar.")
	}
	t.open()
	for _, k := range slices.Sorted(maps.Keys(d.ByType)) {
		t.line("- tipo %s: %d", t.inline(k, 40), d.ByType[k])
	}
	for _, k := range slices.Sorted(maps.Keys(d.ByProject)) {
		t.line("- proyecto %s: %d", t.inline(k, 160), d.ByProject[k])
	}
	t.close()
	t.line("Para ver los de uno: list_notifications con unread y type o project.")
	return t.finish(), nil
}
