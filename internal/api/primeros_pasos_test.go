package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
)

func TestPrimerosPasosSegunDesdeDondeSeTrabaja(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/projects/acme/cerrado/first-steps"
	tok := f.token(t, f.ana, f.ana, "project.read")
	for _, c := range []struct {
		access      api.JigAccess
		where, trae string
	}{
		{api.JigAccess{}, "none", ""},
		{api.JigAccess{Folders: true}, "server", "jig start"},
		{api.JigAccess{Folders: true, Remote: "https://jig.example.com"}, "remote", "jig --server https://jig.example.com"},
		{api.JigAccess{Remote: "https://jig.example.com"}, "remote", "jig login https://jig.example.com"},
	} {
		f.a.SetJigAccess(c.access)
		code, obj, _, _ := f.get(path, tok)
		if code != 200 || obj["where"] != c.where || !strings.Contains(fmt.Sprint(obj["steps"]), c.trae) {
			t.Errorf("%s: %d %v", c.where, code, obj)
		}
	}
	if code, obj, _, _ := f.get(path, f.token(t, f.bot, f.ana, "project.read")); code != 404 {
		t.Errorf("sin acceso al privado: %d %v", code, obj)
	}
}
