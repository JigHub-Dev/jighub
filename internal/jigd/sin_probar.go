package jigd

import "context"

// Runners de P16 (diseño en docs/diseno/P16-JIGHUB.md). jig todavía no los tiene: `untested` no llega y la pantalla no cambia.

func init() {
	writeOps["run_approve"] = true
}

// Untested es por qué hay cambios que nadie está probando (`verify_status.untested`).
type Untested struct {
	SinceMs int64  `json:"since_ms"`
	Reason  string `json:"reason"` // no_runner | no_matching_runner | needs_run_approval
}

// RunApprove deja que los runners prueben los cambios retenidos del tronco principal hasta @tx, a nombre de `by`.
func (c *Client) RunApprove(ctx context.Context, project string, tx uint64, by string) error {
	return c.Call(ctx, "run_approve", map[string]any{"project": project, "trunk": "principal", "tx": tx, "by": by}, nil)
}
