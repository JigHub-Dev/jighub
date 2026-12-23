package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	const base = "/api/v1/projects/{org}/{project}/wiki/suggestions"
	escrituras["POST "+base] = struct{ api, web string }{"project.comment", "quien lee y no puede editar, si el proyecto lo admite; sin bloqueo; límites de interacción; archivado rechaza"}
	escrituras["POST "+base+"/{number}/accept"] = struct{ api, web string }{"project.land", "project.wiki y mantener el proyecto"}
	escrituras["POST "+base+"/{number}/reject"] = struct{ api, web string }{"project.land", "project.wiki y mantener el proyecto"}
	escrituras["DELETE "+base+"/{number}"] = struct{ api, web string }{"project.comment", "una persona: quien la escribió, o quien mantiene si está rechazada"}
}

// Quien no edita la wiki sugiere; la ve quien la escribió y quien mantiene, que la acepta con su autoría.
func TestAPISugerenciasDeWiki(t *testing.T) {
	f := withAccounts(t)
	f.withWiki()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	outsider := func(handle string) string {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return f.token(t, u, u, authz.ProjectRead, authz.ProjectComment)
	}
	fuera, otra := f.token(t, f.out, f.out, authz.ProjectRead, authz.ProjectComment), outsider("otra") // «fuera» ya la crea withAccounts
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)

	code, page, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Manual","body":"Primera."}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, page)
	}
	rev := strconv.Itoa(int(page["rev"].(float64)))
	const list = wikiPub + "/suggestions"
	change := `{"page":"manual","base_rev":` + rev + `,"body":"Primera.\nSegunda.","note":"faltaba"}`
	if code, obj, _ := f.send("POST", list, fuera, change); code != 403 {
		t.Fatalf("apagadas: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", wikiPub+"/settings", agent, `{"suggestions":true}`); code != 403 {
		t.Fatalf("un agente las enciende: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", wikiPub+"/settings", ana, `{"suggestions":true}`); code != 200 || obj["suggestions"] != true {
		t.Fatalf("encender: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", list, ana, change); code != 409 {
		t.Fatalf("quien edita no sugiere: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", list, fuera, change)
	if code != 201 || obj["number"] != float64(1) {
		t.Fatalf("sugerir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", list+"/1", otra, ""); code != 404 {
		t.Fatalf("la ve quien no debe: %d %v", code, obj)
	}
	if code, _, arr := f.send("GET", list, otra, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("lista ajena: %d %v", code, arr)
	}
	code, doc, _ := f.send("GET", list+"/1", ana, "")
	if code != 200 || !strings.Contains(doc["diff"].(string), "+Segunda.") || doc["by"] != "fuera" {
		t.Fatalf("leer: %d %v", code, doc)
	}
	accept := `{"base_rev":` + rev + `}`
	if code, obj, _ := f.send("POST", list+"/1/accept", fuera, accept); code != 403 {
		t.Fatalf("acepta quien no mantiene: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", list+"/1/accept", ana, accept); code != 200 || obj["page"] != "manual" {
		t.Fatalf("aceptar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", wikiPub+"/pages/manual", ana, ""); code != 200 || obj["body"] != "Primera.\nSegunda." || obj["by"] != "fuera" {
		t.Fatalf("la versión nueva: %d %v", code, obj)
	}

	if code, obj, _ := f.send("POST", list, fuera, `{"title":"Preguntas","body":"Texto propuesto."}`); code != 201 {
		t.Fatalf("página nueva: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", list+"/2/reject", ana, `{"reason":""}`); code != 422 {
		t.Fatalf("sin motivo: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", list+"/2/reject", ana, `{"reason":"ya está contado"}`); code != 204 {
		t.Fatalf("rechazar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", list+"/2", agent, ""); code != 403 || errCode(obj) != "people_only" {
		t.Fatalf("un agente borra el texto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", list+"/2", fuera, ""); code != 204 {
		t.Fatalf("borrar el texto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", list+"/2", fuera, ""); code != 200 || obj["body"] != nil || obj["state"] != "rechazada" {
		t.Fatalf("tras borrar: %d %v", code, obj)
	}
}
