package jigd

import (
	"context"
	"slices"
)

// CapProjectGroup es la capacidad con la que `ping` anuncia que jigd sabe de quién es cada proyecto (`project_group`).
const CapProjectGroup = "project_group"

func init() { writeOps["project_group"] = true }

// SupportsProjectGroup dice si este jigd entiende `project_group`. Uno anterior no, y jighub no se la envía.
func (c *Client) SupportsProjectGroup(ctx context.Context) (bool, error) {
	caps, err := c.capabilities(ctx)
	return slices.Contains(caps, CapProjectGroup), err
}

// SetProjectGroup le dice a jigd de quién es un proyecto: group es la cadena completa (tokens.JigGroup), la misma que llevan en
// su token las máquinas de ese dueño. De eso depende qué runners lo prueban. Decir lo mismo otra vez no cambia nada.
func (c *Client) SetProjectGroup(ctx context.Context, project, group string) error {
	var out struct{}
	return c.Call(ctx, "project_group", map[string]any{"project": project, "group": group}, &out)
}
