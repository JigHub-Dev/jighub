package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

func TestAPIDiscusionesSeguirYSilenciar(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Subscribable: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})
	f.withCommunity()
	ctx := context.Background()
	const base = "/api/v1/projects/acme/abierto/discussions"
	author := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)

	if code, obj, _ := f.send("POST", base, author, `{"category":"general","title":"Una duda","body":"Pregunto."}`); code != http.StatusCreated {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/1", author, ""); code != 200 || obj["subscription"] != "subscribed" {
		t.Fatalf("quien abre la sigue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/1", reader, ""); code != 200 || obj["subscription"] != nil {
		t.Fatalf("beto no la sigue: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", base+"/1/subscription", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("PUT", base+"/1/subscription", reader, ""); code != 200 || obj["state"] != "subscribed" {
		t.Fatalf("seguir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base+"/1/subscription", reader, `{"state":"muted"}`); code != 200 || obj["state"] != "muted" {
		t.Fatalf("silenciar: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", base+"/1/subscription", reader, `{"state":"casi"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("estado desconocido: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/1/subscription", reader, ""); code != http.StatusNoContent {
		t.Fatalf("quitar: %d", code)
	}
	// Lo que no se ve no se sigue: un proyecto privado, una que no existe y una oculta.
	for _, path := range []string{"/api/v1/projects/acme/cerrado/discussions/1/subscription", base + "/9/subscription"} {
		if code, _, _ := f.send("PUT", path, reader, ""); code != http.StatusNotFound {
			t.Errorf("%s: %d", path, code)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = true WHERE project_id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("PUT", base+"/1/subscription", reader, ""); code != http.StatusNotFound {
		t.Errorf("una oculta no se sigue: %d", code)
	}
}
