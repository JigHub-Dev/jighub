package jigd

import (
	"context"
	"slices"
	"time"
)

// CapApprovalsAllTrunks y CapApprovalDiff son lo que anuncia el `ping` de un jigd que lista de una vez lo retenido en todos los troncos
// (`approvals` con `all_trunks`) y que da su contenido (`approval` con `diff`), jig @314.
const (
	CapApprovalsAllTrunks = "approvals_all_trunks"
	CapApprovalDiff       = "approval_diff"
)

type approvalCapsSeen struct {
	at              time.Time
	allTrunks, diff bool
}

const (
	approvalCapsTTL     = 30 * time.Second // cuánto vale lo que dijo `ping`
	trunkApprovalsLimit = 1000             // el tope de jig cuenta sobre el total de todos los troncos, abiertas incluidas
)

// approvalCaps recuerda lo que anuncia `ping`. Si no contesta no se recuerda nada y se hace como con un jigd que no anuncia.
func (c *Client) approvalCaps(ctx context.Context) approvalCapsSeen {
	if seen := c.approvalSeen.Load(); seen != nil && time.Since(seen.at) < approvalCapsTTL {
		return *seen
	}
	caps, err := c.capabilities(ctx)
	if err != nil {
		return approvalCapsSeen{}
	}
	seen := approvalCapsSeen{at: time.Now(), allTrunks: slices.Contains(caps, CapApprovalsAllTrunks), diff: slices.Contains(caps, CapApprovalDiff)}
	c.approvalSeen.Store(&seen)
	return seen
}

// ApprovalsAcrossTrunks dice si jigd lista lo retenido de todos los troncos en una llamada.
func (c *Client) ApprovalsAcrossTrunks(ctx context.Context) bool {
	return c.approvalCaps(ctx).allTrunks
}

// AnnouncesHeldDiff dice si jigd anuncia que da el contenido de lo retenido. Un false no es un «no»: de jig @284 a @313 lo da sin
// anunciarlo, y eso lo averigua HeldDiff.
func (c *Client) AnnouncesHeldDiff(ctx context.Context) bool { return c.approvalCaps(ctx).diff }

// TrunkApproval es una fila de la lista de todos los troncos, con el suyo (`principal` incluido).
type TrunkApproval struct {
	Approval
	Trunk string `json:"trunk"`
}

// TrunkApprovals es esa lista, de la más nueva a la más vieja; Truncated dice que quedaron fuera las últimas.
type TrunkApprovals struct {
	Approvals []TrunkApproval `json:"approvals"`
	Truncated bool            `json:"truncated"`
}

// ApprovalsEveryTrunk lista las de principal y las de cada tronco abierto. state "open" deja lo que espera; vacío las trae con las
// decididas. Solo vale si ApprovalsAcrossTrunks: un jigd anterior ignora `all_trunks` y contesta solo principal.
func (c *Client) ApprovalsEveryTrunk(ctx context.Context, project, state string) (TrunkApprovals, error) {
	args := map[string]any{"project": project, "all_trunks": true, "limit": trunkApprovalsLimit}
	if state != "" {
		args["state"] = state
	}
	var out TrunkApprovals
	err := c.Call(WithTrunk(ctx, ""), "approvals", args, &out)
	return out, err
}
