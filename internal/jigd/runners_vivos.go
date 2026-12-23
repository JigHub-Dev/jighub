package jigd

import (
	"context"

	"jighub/internal/scope"
)

// `runner_list`: las máquinas que están pidiendo trabajo ahora, con sus etiquetas. jig solo recuerda las del último minuto.
func init() {
	readOnlyOps["runner_list"] = true
	opScopes["runner_list"] = opScope{class: scope.Read}
}

// LiveRunner es una máquina conectada según jig.
type LiveRunner struct {
	ID         string   `json:"id"` // el `sub` de su token: `runner:<id>` para las que registra jighub
	Labels     []string `json:"labels"`
	LastSeenMs int64    `json:"last_seen_ms"`
	// Job es el trabajo que tiene; nil si está libre o el trabajo es de un proyecto que quien pregunta no ve.
	Job *struct {
		Project   string `json:"project"`
		Tx        uint64 `json:"tx"`
		ClaimedMs int64  `json:"claimed_ms"`
	} `json:"job"`
	CooldownUntilMs int64 `json:"cooldown_until_ms"` // hasta entonces no recibe trabajo (se pasó de tiempo)
}

// RunnerList son las máquinas conectadas que pueden tomar trabajo del proyecto.
func (c *Client) RunnerList(ctx context.Context, project string) ([]LiveRunner, error) {
	var out struct {
		Runners []LiveRunner `json:"runners"`
	}
	err := c.Call(ctx, "runner_list", map[string]any{"project": project}, &out)
	return out.Runners, err
}
