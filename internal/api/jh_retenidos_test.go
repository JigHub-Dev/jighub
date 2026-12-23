package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// jh aprobacion ver: un agente miembro lee lo que cambiaría lo retenido, con las claves tapadas, y no puede aprobarlo aunque su
// token lleve project.approve; un agente de otro dueño no lee nada.
func TestJhAprobacionVer(t *testing.T) {
	f := setup(t)
	clave := "ghp_" + strings.Repeat("a1B2c3", 6) // inventada; se arma aquí para no dejarla escrita
	var decididas int
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "approve", "reject":
			decididas++
			return map[string]any{"id": args["id"], "state": "landed"}, ""
		case "approval":
			out := map[string]any{"id": args["id"], "state": "pending", "agent": "claude-ana", "motive": "cambia el login", "base_tx": 7}
			if args["diff"] == true {
				out["label"] = map[string]any{"kind": "approval"}
				out["added"], out["removed"] = 2, 1
				out["files"] = []any{map[string]any{"path": "login.go", "op": "modify", "added": 2, "removed": 1, "diff": "@@ -1,1 +1,2 @@\n-viejo\n+nuevo\n+token := \"" + clave + "\"\n"}}
			}
			return out, ""
		}
		return nil, "InvalidArgument"
	})})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectApprove, authz.UserRead))

	code, out := jh("aprobacion", "ver", "acme/cerrado", "A1")
	if code != 0 {
		t.Fatalf("ver: %d %s", code, out)
	}
	for _, want := range []string{"A1  pendiente  @claude-ana  sobre @7  cambia el login", "modify  login.go", "-viejo", "+nuevo"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if strings.Contains(out, clave) {
		t.Errorf("la clave salió sin tapar:\n%s", out)
	}
	if code, out := jh("aprobar", "acme/cerrado", "A1"); code != 4 || decididas != 0 {
		t.Fatalf("un agente no aprueba su propio cambio: %d %d %s", code, decididas, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("aprobacion", "ver", "acme/cerrado", "A1"); code != 5 || strings.Contains(out, "nuevo") {
		t.Fatalf("agente de otro dueño en un privado: %d %s", code, out)
	}
	if code, out := ajeno("aprobacion", "ver", "acme/abierto", "A1"); code != 4 || strings.Contains(out, "nuevo") {
		t.Fatalf("agente que no es miembro de un público: %d %s", code, out)
	}
}
