package api_test

import (
	"net/url"
	"testing"

	"jighub/internal/authz"
)

// Las dos listas globales se leen de a páginas de la base: siguiendo el cursor sale todo, sin repetir y con el mismo permiso.
func TestListasGlobalesPaginadas(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	for _, title := range []string{"uno", "dos", "tres"} {
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", ana, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", title, code, obj)
		}
	}
	walk := func(path, key, total string) []string {
		var got []string
		cursor := ""
		for range 10 {
			code, obj, arr, h := f.get(path+"?limit=1&cursor="+url.QueryEscape(cursor), ana)
			if code != 200 || len(arr) > 1 {
				t.Fatalf("%s: %d %v", path, code, obj)
			}
			if h.Get("X-Total-Count") != total {
				t.Errorf("%s: total %q, se esperaba %q", path, h.Get("X-Total-Count"), total)
			}
			got = append(got, slugs(arr, key)...)
			next, more := obj["next_cursor"].(string)
			if !more {
				return got
			}
			cursor = next
		}
		t.Fatalf("%s: la lista no termina: %v", path, got)
		return nil
	}
	if got := walk("/api/v1/projects", "slug", ""); len(got) != 2 || got[0] != "abierto" || got[1] != "cerrado" {
		t.Errorf("proyectos: %v", got)
	}
	for _, path := range []string{"/api/v1/issues", "/api/v1/projects/acme/abierto/issues"} {
		if got := walk(path, "title", "3"); len(got) != 3 || got[0] == got[1] || got[1] == got[2] || got[0] == got[2] {
			t.Errorf("%s: %v", path, got)
		}
	}
	if code, obj, _, _ := f.get("/api/v1/issues?cursor=bm8", ana); code != 400 || errCode(obj) != "invalid_cursor" {
		t.Errorf("un cursor ajeno se rechaza: %d %v", code, obj)
	}
}
