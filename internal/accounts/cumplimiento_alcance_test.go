package accounts

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestLoQueCuentaComoAccesoAmplio(t *testing.T) {
	org, other, project := uuid.New(), uuid.New(), uuid.New()
	perms := []string{"project.read", "project.land", "user.profile", "account.sessions", "org.audit.read", "package.publish"}
	want := []string{"project.land", "package.publish"}
	if got := broadWrites(org, perms, nil, nil); !slices.Equal(got, want) {
		t.Errorf("sin lista: %v", got)
	}
	if got := broadWrites(org, perms, nil, []uuid.UUID{org}); !slices.Equal(got, want) {
		t.Errorf("la organización entera: %v", got)
	}
	if got := broadWrites(org, perms, nil, []uuid.UUID{other}); got != nil {
		t.Errorf("de otra organización: %v", got)
	}
	if got := broadWrites(org, perms, []uuid.UUID{project}, nil); got != nil {
		t.Errorf("con lista de proyectos: %v", got)
	}
}
