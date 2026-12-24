package onboarding_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// Un proyecto que nace público se le dice a jig en el mismo alta; uno privado, no.
func TestAltaPublicaAvisaAJig(t *testing.T) {
	e := newEnv(t)
	var told []string
	e.svc.TellPublic = func(_ context.Context, jigdProject string) { told = append(told, jigdProject) }
	if _, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "cerrado", Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "abierto", Visibility: authz.VisPublic})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, []string{p.JigdProject}) {
		t.Fatalf("avisados: %v", told)
	}
}
