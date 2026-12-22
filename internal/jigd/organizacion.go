package jigd

import (
	"context"
	"slices"
)

// CapProjectOrg es la capacidad con la que `ping` anuncia que jigd sabe de quién es cada proyecto (`project_org`).
const CapProjectOrg = "project_org"

func init() { writeOps["project_org"] = true }

// SupportsProjectOrg dice si este jigd entiende `project_org`. Uno anterior no, y jighub no se la envía.
func (c *Client) SupportsProjectOrg(ctx context.Context) (bool, error) {
	caps, err := c.capabilities(ctx)
	return slices.Contains(caps, CapProjectOrg), err
}

// SetProjectOrg le dice a jigd de quién es un proyecto: org (`org:<id>`) del emisor cuyo `iss` es issuer. De eso depende qué
// runners lo prueban. Decir lo mismo otra vez no cambia nada.
func (c *Client) SetProjectOrg(ctx context.Context, project, org, issuer string) error {
	var out struct{}
	return c.Call(ctx, "project_org", map[string]any{"project": project, "org": org, "issuer": issuer}, &out)
}
