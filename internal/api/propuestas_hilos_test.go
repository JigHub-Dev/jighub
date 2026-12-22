package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// Resolver un hilo: con project.comment y en su propuesta; un agente, solo el que abrió él.
func TestResolverUnHiloDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto/proposals"

	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	for _, title := range []string{"Una", "Dos"} {
		if code, o, _ := f.send("POST", base, owner, `{"title":"`+title+`","files":[{"path":"docs/`+title+`.md","content":"a\n"}]}`); code != 201 {
			t.Fatalf("proponer: %d %v", code, o)
		}
	}
	thread := func(tok, body string) string {
		code, o, _ := f.send("POST", base+"/1/comments", tok, `{"body":"`+body+`","path":"docs/Una.md","side":"new","line":1}`)
		if code != 201 {
			t.Fatalf("abrir hilo: %d %v", code, o)
		}
		return o["id"].(string)
	}
	ofPerson, ofBot := thread(writer, "falta algo"), thread(bot, "mira esto")
	one := func(id string) string { return base + "/1/comments/" + id + "/resolved" }
	resolved := func(id string) bool {
		_, _, arr, _ := f.get(base+"/1/comments", owner)
		for _, x := range arr {
			if h, _ := x.(map[string]any); h["id"] == id {
				r, _ := h["resolved"].(bool)
				return r
			}
		}
		t.Fatalf("no sale el hilo %s: %v", id, arr)
		return false
	}

	if code, o, _ := f.send("PUT", one(ofPerson), "", ""); code != 401 {
		t.Fatalf("sin token: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofPerson), reader, ""); code != 403 {
		t.Fatalf("sin project.comment: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofPerson), bot, ""); code != 403 || errCode(o) != "forbidden" || resolved(ofPerson) {
		t.Fatalf("un agente cierra lo que señaló una persona: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", base+"/2/comments/"+ofPerson+"/resolved", owner, ""); code != 404 {
		t.Fatalf("en otra propuesta: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one("00000000-0000-0000-0000-000000000000"), owner, ""); code != 404 {
		t.Fatalf("no existe: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", one(ofBot), bot, ""); code != 204 || !resolved(ofBot) {
		t.Fatalf("el agente cierra el suyo: %d %v", code, o)
	}
	if _, o, _ := f.send("PUT", one(ofPerson), bot, ""); !strings.Contains(fmt.Sprint(o), "hecho en @N") {
		t.Fatalf("el error no dice qué hacer: %v", o)
	}
	// Una persona, como en la web: cierra y reabre.
	if code, o, _ := f.send("PUT", one(ofPerson), owner, ""); code != 204 || !resolved(ofPerson) {
		t.Fatalf("resolver: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one(ofPerson), bot, ""); code != 403 || !resolved(ofPerson) {
		t.Fatalf("un agente reabre el de una persona: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", one(ofPerson), owner, ""); code != 204 || resolved(ofPerson) {
		t.Fatalf("reabrir: %d %v", code, o)
	}
}
