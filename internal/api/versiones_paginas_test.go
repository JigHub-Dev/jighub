package api_test

import (
	"net/http"
	"slices"
	"testing"

	"jighub/internal/authz"
)

// La lista de versiones se lee por páginas: juntas dan lo mismo y en el mismo orden que sin pedir página, y un cursor de un
// borrador no le sirve a quien no los ve.
func TestListaDeVersionesPorPaginas(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/abierto/releases"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	for _, body := range []string{`{"tag":"v0.1","tx":2,"publish":true}`, `{"tag":"v0.2","tx":3,"publish":true}`, `{"tag":"v0.3","tx":4}`} {
		if code, o, _ := f.send("POST", base, maint, body); code != http.StatusCreated {
			t.Fatalf("crear: %d %v", code, o)
		}
	}
	code, o, arr, _ := f.get(base, maint)
	all := slugs(arr, "tag")
	if code != http.StatusOK || len(all) != 3 || o["next_cursor"] != nil {
		t.Fatalf("sin pedir página: %d %v", code, o)
	}
	var seen []string
	var first string
	for path := base + "?limit=1"; path != "" && len(seen) <= len(all); {
		code, o, arr, h := f.get(path, maint)
		if code != http.StatusOK || len(arr) != 1 {
			t.Fatalf("página: %d %v", code, o)
		}
		seen = append(seen, slugs(arr, "tag")...)
		path = ""
		if next, _ := o["next_cursor"].(string); next != "" {
			if h.Get("Link") == "" {
				t.Fatal("falta la cabecera Link")
			}
			if first == "" {
				first = next
			}
			path = base + "?limit=1&cursor=" + next
		}
	}
	if !slices.Equal(seen, all) {
		t.Fatalf("por páginas %v, entera %v", seen, all)
	}
	// El borrador es el más nuevo: la primera página acaba en él y ese cursor no vale sin permiso.
	if all[0] != "v0.3" {
		t.Fatalf("orden: %v", all)
	}
	if code, o, _, _ := f.get(base+"?cursor="+first, ""); code != http.StatusBadRequest || errCode(o) != "invalid_cursor" {
		t.Fatalf("cursor de un borrador sin permiso: %d %v", code, o)
	}
}
