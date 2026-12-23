package api_test

import (
	"github.com/google/uuid"

	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// PUT …/subscription con "all": se sigue el issue y se pide cada comentario; volver a "subscribed" o silenciar lo apaga, y al
// transferir el issue la elección se muda con él.
func TestIssueSubscribeAllAPI(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := issues.New(f.pool, f.q, c, l)
	// La web lo conecta a authz: sin decir quién lee el destino, transferir no se lleva la suscripción.
	svc.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	f.a.SetIssues(api.IssueTools{Issues: svc, Conv: c, Labels: l})
	src := "/api/v1/projects/acme/abierto"
	dst := "/api/v1/projects/acme/cerrado"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Con ruido"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	estado := func(path string) string {
		t.Helper()
		code, obj, _ := f.send("GET", path, maint, "")
		if code != 200 {
			t.Fatalf("GET %s: %d %v", path, code, obj)
		}
		s, _ := obj["subscription"].(string)
		return s
	}
	for _, c := range []string{"all", "subscribed", "all", "muted", "all"} {
		code, obj, _ := f.send("PUT", src+"/issues/1/subscription", maint, `{"state":"`+c+`"}`)
		if code != 200 || obj["state"] != c || estado(src+"/issues/1") != c {
			t.Fatalf("%s: %d %v %s", c, code, obj, estado(src+"/issues/1"))
		}
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{"project":"cerrado"}`); code != 201 {
		t.Fatalf("transferir: %d %v", code, obj)
	}
	if got := estado(dst + "/issues/1"); got != "all" {
		t.Fatalf("al transferir: %q", got)
	}
}
