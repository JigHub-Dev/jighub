package jigd

import (
	"context"
	"testing"
)

func TestApprovalsEveryTrunk(t *testing.T) {
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op == "ping" {
			return map[string]any{"capabilities": []string{CapApprovalsAllTrunks, CapApprovalDiff}}, nil
		}
		if op != "approvals" || args["all_trunks"] != true || args["state"] != "open" || args["trunk"] != nil {
			return nil, &Error{Code: "InvalidArgument", Message: "petición inesperada"}
		}
		return map[string]any{"all_trunks": true, "truncated": false, "approvals": []map[string]any{{"id": "A1", "state": "pending", "trunk": "v1"}}}, nil
	})
	ctx := WithTrunk(context.Background(), "v1")
	if !c.ApprovalsAcrossTrunks(ctx) || !c.AnnouncesHeldDiff(ctx) {
		t.Fatal("no vio las capacidades")
	}
	list, err := c.ApprovalsEveryTrunk(ctx, "p", "open")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Approvals) != 1 || list.Approvals[0].ID != "A1" || list.Approvals[0].Trunk != "v1" || !list.Approvals[0].Pending() {
		t.Fatalf("lista: %+v", list)
	}
}
