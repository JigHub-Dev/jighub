package api_test

import (
	"strconv"
	"testing"

	"jighub/internal/authz"
)

// Borrar es recuperable. Restaura la cuenta que borró o quien mantiene; un agente sin permiso y otro dueño reciben un no.
func TestWikiAPIRestaurarBorradas(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)

	code, obj, _ := f.send("POST", wikiPriv+"/pages", ana, `{"title":"Plan","body":"texto"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id, slug, rev := obj["id"].(string), obj["slug"].(string), int(obj["rev"].(float64))
	del := wikiPriv + "/pages/" + slug + "?page_id=" + id + "&base_rev=" + strconv.Itoa(rev)
	if code, obj, _ := f.send("DELETE", del, ana, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, obj)
	}
	restore := wikiPriv + "/deleted/" + id + "/restore"

	// El agente sin acceso al privado, con su token, y otra persona de fuera: como si no existiera.
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead)
	beto := f.writerToken(t, f.beto)
	for _, tok := range []string{agent, beto} {
		if code, _, _, _ := f.get(wikiPriv+"/deleted", tok); code != 403 && code != 404 {
			t.Errorf("listar sin permiso: %d", code)
		}
		if code, _, _ := f.send("POST", restore, tok, ""); code != 403 && code != 404 {
			t.Errorf("restaurar sin permiso: %d", code)
		}
	}

	code, obj, arr, _ := f.get(wikiPriv+"/deleted", ana)
	if code != 200 || len(arr) != 1 {
		t.Fatalf("listar: %d %v", code, obj)
	}
	// Otra página toma la dirección: la restaurada vuelve con un final en la suya.
	if code, obj, _ := f.send("POST", wikiPriv+"/pages", ana, `{"title":"Plan","body":"otra"}`); code != 201 {
		t.Fatalf("crear otra: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", restore, ana, "")
	if code != 200 || obj["body"] != "texto" || obj["id"] != id || obj["slug"] == slug {
		t.Fatalf("restaurar: %d %v", code, obj)
	}
	if code, obj, arr, _ := f.get(wikiPriv+"/pages/"+obj["slug"].(string)+"/history", ana); code != 200 || len(arr) != 1 {
		t.Fatalf("historia: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", restore, ana, ""); code != 404 {
		t.Errorf("restaurar dos veces: %d %v", code, obj)
	}
}
