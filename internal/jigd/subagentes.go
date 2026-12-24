package jigd

import (
	"context"

	"jighub/internal/tapado"
)

// RecentEvents recorre, del más viejo al más nuevo, los últimos n eventos del diario del tronco.
func (c *Client) RecentEvents(ctx context.Context, project string, n int64, fn func(Event)) error {
	var head EventsResult
	if err := c.Call(ctx, "events", map[string]any{"project": project}, &head); err != nil {
		return err
	}
	for after := max(head.Cursor-n, 0); after < head.Cursor; {
		var res EventsResult
		if err := c.Call(ctx, "events", map[string]any{"project": project, "after": after, "limit": 1000}, &res); err != nil {
			return err
		}
		for _, e := range res.Events {
			e.Task, e.Subtask = tapado.Texto(e.Task), tapado.Texto(e.Subtask)
			fn(e)
		}
		if !res.More || res.Cursor <= after {
			break
		}
		after = res.Cursor
	}
	return nil
}
