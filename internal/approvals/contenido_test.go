package approvals_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/approvals"
)

// El motivo y la tarea de lo retenido salen con las claves tapadas, como sus diffs.
func TestLoRetenidoNoEnsenaClavesEnMotivoNiTarea(t *testing.T) {
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	jig := &jigUnaAprobacion{state: "pending", fields: map[string]any{"motive": "conecta con " + key, "task": "rotar " + key}}
	held, err := approvals.ReadHeld(context.Background(), jig.client(t), "demo", "A1", "")
	if err != nil {
		t.Fatal(err)
	}
	a := held.Approval
	if strings.Contains(a.Motive+a.Task, key) {
		t.Fatalf("la clave sale entera: motivo %q, tarea %q", a.Motive, a.Task)
	}
	if !strings.HasPrefix(a.Motive, "conecta con ") || !strings.HasPrefix(a.Task, "rotar ") {
		t.Fatalf("lo demás se conserva: motivo %q, tarea %q", a.Motive, a.Task)
	}
}
