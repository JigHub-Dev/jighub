package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// Un pedido sin decidir dice quién puede dar el visto bueno y cuándo caduca.
func TestElPedidoDiceQuienDecideYCuandoCaduca(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	f.seedTrunk(t, f.pub, 5)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	if _, _, err := svc.SaveEnvironment(t.Context(), f.pub, whoOf(f.ana),
		deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true, ExpireHours: 24, Approvers: []string{"ana"}}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectDeploy, authz.UserRead)
	base := "/api/v1/projects/acme/abierto/deployments"
	code, obj, _ := f.send("POST", base, tok, `{"environment":"produccion","tx":3}`)
	if code != 201 || obj["expires_at"] == nil || obj["approvers"] == nil {
		t.Fatalf("pedido: %d %v", code, obj)
	}
	jh := jhDe(t, f.servidor(t), tok)
	code, out := jh("despliegue", "ver", "acme/abierto", obj["id"].(string))
	if code != 0 || !strings.Contains(out, "Dan el visto bueno: ana") || !strings.Contains(out, "Si nadie decide, caduca") {
		t.Fatalf("jh despliegue ver: %d %s", code, out)
	}
}
