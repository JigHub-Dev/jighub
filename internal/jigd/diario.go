package jigd

import "context"

// EventsAfter lee hasta limit eventos (máximo 1000) posteriores al cursor after, sin esperar. Con after 0, desde el más viejo que
// jig conserve.
func (c *Client) EventsAfter(ctx context.Context, project string, after int64, limit int) (EventsResult, error) {
	var out EventsResult
	err := c.Call(ctx, "events", map[string]any{"project": project, "after": after, "limit": limit}, &out)
	return out, err
}
