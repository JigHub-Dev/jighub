package jigd

import (
	"context"
	"fmt"
)

// Avisos de reparación de P16 (§4.5, R4; diseño en docs/diseno/P16-JIGHUB.md), leídos con la operación `notices` de jig. En un
// aviso `conflict` jig manda `tx` y `revert_tx` en null (el cambio aprobado no llegó a entrar), así que aquí Tx queda en 0 y
// RevertTx en nil: lo que lo identifica es el ID, C<n> por la aprobación A<n>.

func init() { readOnlyOps["notices"] = true }

// RepairAuthor es quien hizo el cambio que hay que reparar.
type RepairAuthor struct {
	Agent       string          `json:"agent"`
	Responsible *Responsibility `json:"responsible"`
}

// RepairNotice es un choque o una rotura sin reparar. Los plazos los calcula el servidor.
type RepairNotice struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"` // broken | conflict
	Tx        uint64       `json:"tx"`
	RevertTx  *uint64      `json:"revert_tx"`
	Author    RepairAuthor `json:"author"`
	Tests     []string     `json:"tests"`
	State     string       `json:"state"` // pending | claimed (abiertos)
	ClaimedBy *struct {
		Agent string `json:"agent"`
	} `json:"claimed_by"`
	LeaseUntilMs  *int64 `json:"lease_until_ms"`
	CreatedMs     int64  `json:"created_ms"`
	AuthorUntilMs int64  `json:"author_until_ms"`
	ExpiresMs     int64  `json:"expires_ms"`
	Escalated     bool   `json:"escalated"`
}

// RepairNotices son todos los avisos abiertos del proyecto y la hora del servidor con la que comparar sus plazos.
func (c *Client) RepairNotices(ctx context.Context, project string) (nowMs int64, out []RepairNotice, err error) {
	args := map[string]any{"project": project, "state": "open", "limit": 200}
	for {
		var page struct {
			NowMs   int64          `json:"now_ms"`
			Notices []RepairNotice `json:"notices"`
			Next    any            `json:"next"`
		}
		if err := c.Call(ctx, "notices", args, &page); err != nil {
			return 0, nil, err
		}
		nowMs, out = page.NowMs, append(out, page.Notices...)
		if page.Next == nil {
			return nowMs, out, nil
		}
		if next := fmt.Sprint(page.Next); next == "" || next == fmt.Sprint(args["after"]) || len(page.Notices) == 0 {
			return 0, nil, fmt.Errorf("jig: los avisos de reparación de %s no avanzan de página (%s)", project, next) // idioma: no (registro)
		}
		args["after"] = page.Next
	}
}
