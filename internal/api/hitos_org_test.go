package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Hitos de organización por la API: se crean, cambian y cierran en varios proyectos a la vez, con project.land en cada uno;
// quien lee solo ve los de los proyectos que puede leer.
func TestHitosDeOrganizacionAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetReleases(api.ReleaseTools{}) // las rutas de hitos de organización
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	lector := f.token(t, f.ana, f.ana, authz.ProjectRead)
	f.maintains(t, f.ana, f.pub)
	const url = "/api/v1/orgs/acme/milestones"
	apply := func(token, body string) (int, map[string]any) {
		t.Helper()
		code, obj, _ := f.send("POST", url, token, body)
		return code, obj
	}
	count := func(o map[string]any, key string) int {
		list, _ := o[key].([]any)
		return len(list)
	}
	read := func(token, query string) []any {
		t.Helper()
		code, o, _, _ := f.get(url+query, token)
		if code != 200 {
			t.Fatalf("leer: %d %v", code, o)
		}
		return o["milestones"].([]any)
	}

	if code, o := apply(lector, `{"action":"create","title":"v1","projects":["abierto"]}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	if code, o := apply(maint, `{"action":"create","title":"v1"}`); code != 422 {
		t.Fatalf("crear sin decir dónde: %d %v", code, o)
	}
	code, o := apply(maint, `{"action":"create","title":"v1","projects":["abierto","cerrado","nadie"]}`)
	if code != 200 || count(o, "done") != 2 || count(o, "failed") != 1 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o := apply(maint, `{"action":"create","title":"V1","projects":["abierto"]}`); code != 200 || count(o, "unchanged") != 1 {
		t.Fatalf("crear otra vez: %d %v", code, o)
	}

	if got := read("", ""); len(got) != 1 || len(got[0].(map[string]any)["projects"].([]any)) != 1 {
		t.Fatalf("sin token solo el público: %v", got)
	}
	if got := read(maint, ""); len(got) != 1 || len(got[0].(map[string]any)["projects"].([]any)) != 2 {
		t.Fatalf("con token, los dos: %v", got)
	}

	if code, o := apply(maint, `{"action":"edit","title":"v1","due_on":"2099-03-01"}`); code != 200 || count(o, "done") != 2 {
		t.Fatalf("fecha: %d %v", code, o)
	}
	if code, o := apply(maint, `{"action":"close","title":"v1","projects":["abierto"]}`); code != 200 || count(o, "done") != 1 {
		t.Fatalf("cerrar uno: %d %v", code, o)
	}
	if got := read(maint, ""); len(got) != 1 || got[0].(map[string]any)["state"] != "open" {
		t.Fatalf("sigue abierto mientras quede uno: %v", got)
	}
	if code, o := apply(maint, `{"action":"close","title":"v1"}`); code != 200 || count(o, "done") != 1 || count(o, "unchanged") != 1 {
		t.Fatalf("cerrar el resto: %d %v", code, o)
	}
	if got := read(maint, ""); len(got) != 0 {
		t.Fatalf("abiertos tras cerrar: %v", got)
	}
	if got := read(maint, "?state=closed"); len(got) != 1 {
		t.Fatalf("cerrados: %v", got)
	}
}
