package api_test

import (
	"strconv"
	"strings"
	"testing"
)

// Cambiar trozos de una página sin mandarla entera: todo o nada, y el rechazo dice qué hacer.
func TestWikiAPICambiaTrozos(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)

	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Operar","body":"uno\n\ndos\n\ndos"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	page := wikiPub + "/pages/" + obj["slug"].(string)
	patch := func(rev float64, rest string) (int, map[string]any) {
		code, obj, _ := f.send("PATCH", page, ana, `{"page_id":"`+obj["id"].(string)+`","base_rev":`+strconv.Itoa(int(rev))+`,`+rest+`}`)
		return code, obj
	}
	rev := obj["rev"].(float64)

	for _, c := range []struct{ rest, code string }{
		{`"edits":[{"old":"tres","new":"x"}]`, "edit_no_match"},
		{`"edits":[{"old":"dos","new":"x"}]`, "edit_ambiguous"},
		{`"edits":[{"old":"","new":"x"}]`, "invalid"},
		{`"edits":[{"old":"uno","new":"x"}],"body":"y"`, "invalid"},
		{`"edits":[{"old":"uno","new":"x"}],"append":"y"`, "invalid"},
		// El segundo no encaja: el primero tampoco se guarda.
		{`"edits":[{"old":"uno","new":"x"},{"old":"tres","new":"y"}]`, "edit_no_match"},
	} {
		if code, got := patch(rev, c.rest); code != 422 || errCode(got) != c.code {
			t.Errorf("%s: %d %v", c.rest, code, got)
		}
	}
	code, got := patch(rev, `"edits":[{"old":"uno","new":"UNO"},{"old":"dos","new":"DOS","all":true}]`)
	if code != 200 || got["body"] != "UNO\n\nDOS\n\nDOS" || got["title"] != "Operar" {
		t.Fatalf("cambiar trozos: %d %v", code, got)
	}
	if code, got := patch(rev, `"edits":[{"old":"UNO","new":"x"}]`); code != 409 || errCode(got) != "version_changed" {
		t.Fatalf("base vieja: %d %v", code, got)
	}
	code, got = patch(got["rev"].(float64), `"edits":[{"old":"UNO","new":"`+strings.Repeat("a", 300<<10)+`"}]`)
	if code != 422 || errCode(got) != "too_large" {
		t.Fatalf("pasa del tope: %d %v", code, errCode(got))
	}
}

// Un apartado se lee y se cambia solo: el resto de la página no viaja ni se toca.
func TestWikiAPIPorApartados(t *testing.T) {
	f := setup(t)
	f.withWiki()
	ana := f.writerToken(t, f.ana)

	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Operar","body":"## Uno\n\na\n\n## Dos\n\nb"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	page := wikiPub + "/pages/" + obj["slug"].(string)
	code, got, _, _ := f.get(page+"?section=dos", ana)
	if code != 200 || got["body"] != "## Dos\n\nb" || got["section"] != "Dos" {
		t.Fatalf("leer el apartado: %d %v", code, got)
	}
	if code, got, _, _ := f.get(page+"?section=tres", ana); code != 404 || errCode(got) != "section_not_found" {
		t.Fatalf("apartado que no está: %d %v", code, got)
	}
	// Sin encabezado en body, se queda el que había.
	code, got, _ = f.send("PATCH", page, ana, `{"page_id":"`+obj["id"].(string)+`","base_rev":`+strconv.Itoa(int(obj["rev"].(float64)))+`,"section":"Uno","body":"cambiado"}`)
	if code != 200 || got["body"] != "## Uno\n\ncambiado\n\n## Dos\n\nb" {
		t.Fatalf("cambiar el apartado: %d %v", code, got)
	}
}
