package jigd

import (
	"context"
	"testing"
)

// `approval` (una aprobación por su id) es una lectura que Propuestas usa para saber cuándo entra un land retenido por una zona.
func TestApprovalDecodes(t *testing.T) {
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op != "approval" || args["project"] != "demo" || args["id"] != "A3" {
			return nil, &Error{Code: "InvalidArgument", Message: "petición inesperada"}
		}
		return map[string]any{
			"id": "A3", "state": "blocked", "tx": nil, "decision": map[string]any{"by": "duena", "human": "duena", "reason": "", "time": 1},
			"report": map[string]any{"code": "Conflict", "message": "choca en main.go"},
		}, nil
	})
	a, err := c.Approval(context.Background(), "demo", "A3")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "A3" || a.State != "blocked" || a.Tx != nil || a.Decision == nil || a.Decision.By != "duena" || a.ReportMessage() != "choca en main.go" {
		t.Fatalf("aprobación mal leída: %+v", a)
	}
}
