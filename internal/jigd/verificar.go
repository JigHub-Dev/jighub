package jigd

import "context"

func init() { writeOps["verify_cancel"] = true }

// VerifyCancelled es la respuesta de `verify_cancel`.
type VerifyCancelled struct {
	Cancelled bool   `json:"cancelled"`
	Phase     string `json:"phase"`
	Tip       uint64 `json:"tip"`
	Runs      int    `json:"runs"`
}

// VerifyCancel detiene la corrida que el verificador tenga en marcha: no anota resultado, no culpa ni revierte y `@verde` no se
// mueve. Cancelled es false si no había nada en marcha.
func (c *Client) VerifyCancel(ctx context.Context, project string) (VerifyCancelled, error) {
	var out VerifyCancelled
	err := c.Call(ctx, "verify_cancel", map[string]any{"project": project}, &out)
	return out, err
}
