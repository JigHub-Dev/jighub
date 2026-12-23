package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// jh revertir: sin --confirmar no escribe; con él, revierte con el «visto» del ensayo. Sin project.land, y para un agente de otro
// dueño, es un no.
func TestJhRevertir(t *testing.T) {
	f := setup(t)
	var escritos int
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{"revert"}}, ""
		case "approvals":
			return map[string]any{"approvals": []any{}}, ""
		case "log":
			tx := args["from"].(float64)
			return map[string]any{"tip": 3, "records": []any{map[string]any{"tx": tx, "parent": tx - 1, "kind": map[string]any{"type": "land"}, "motive": "arregla el login", "agent": "claude-ana"}}}, ""
		case "revert":
			if args["dry_run"] == true {
				return map[string]any{"dry_run": true, "clean": true, "tip": 3, "files": []any{map[string]any{"path": "login.go", "op": "modify"}}}, ""
			}
			escritos++
			return map[string]any{"landed": true, "tx": 4, "reverts": args["tx"]}, ""
		}
		return nil, "InvalidArgument"
	})})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))

	code, out := jh("revertir", "acme/cerrado", "@3")
	if code != 0 || !strings.Contains(out, "Vista previa") || !strings.Contains(out, "@3 [se revertiría] arregla el login") || !strings.Contains(out, "login.go") || escritos != 0 {
		t.Fatalf("ensayo: %d %d %s", code, escritos, out)
	}
	_, visto, ok := strings.Cut(out, "--visto ")
	if !ok {
		t.Fatalf("sin «visto»: %s", out)
	}
	if code, out := jh("revertir", "acme/cerrado", "@3", "--confirmar", "--motivo", "rompe el acceso"); code != 2 || escritos != 0 {
		t.Fatalf("confirmar sin --visto: %d %s", code, out)
	}
	code, out = jh("revertir", "acme/cerrado", "@3", "--confirmar", "--motivo", "rompe el acceso", "--visto", strings.TrimSpace(visto))
	if code != 0 || !strings.Contains(out, "Revertidos: 1.") || !strings.Contains(out, "entró como @4") || escritos != 1 {
		t.Fatalf("revertir: %d %d %s", code, escritos, out)
	}
	sinPermiso := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := sinPermiso("revertir", "acme/cerrado", "@3"); code != 4 || escritos != 1 {
		t.Fatalf("sin project.land: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("revertir", "acme/cerrado", "@3"); code != 5 || escritos != 1 {
		t.Fatalf("agente de otro dueño: %d %s", code, out)
	}
}
