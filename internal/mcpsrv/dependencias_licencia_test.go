package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestDependenciesFiltraPorLicencia(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"computed":true,"tx":7,"data":[]}`, &seen)
	_, err := s.dependencies(ctx, depsInput{Project: "a/b", List: true, License: "MIT"})
	if err != nil || !strings.Contains(seen, "license=MIT") {
		t.Fatalf("%v %q", err, seen)
	}
	if _, err := s.dependencies(ctx, depsInput{Project: "a/b", License: "MIT"}); err == nil {
		t.Error("license sin list debe fallar")
	}
}
