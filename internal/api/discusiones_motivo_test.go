package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIDiscusionesMotivoDeCierre(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	const base = "/api/v1/projects/acme/abierto/discussions"
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	for _, title := range []string{"La original", "La copia"} {
		if code, obj, _ := f.send("POST", base, agent, `{"category":"general","title":"`+title+`","body":"texto"}`); code != http.StatusCreated {
			t.Fatalf("abrir: %d %v", code, obj)
		}
	}

	for _, body := range []string{
		`{"state":"cerrada","state_reason":"otro"}`,
		`{"state":"cerrada","state_reason":"duplicate"}`,
		`{"state":"cerrada","state_reason":"duplicate","duplicate_of":2}`,
		`{"state":"cerrada","state_reason":"duplicate","duplicate_of":99}`,
		`{"state":"cerrada","state_reason":"resolved","duplicate_of":1}`,
		`{"state":"abierta","state_reason":"resolved"}`,
	} {
		if code, obj, _ := f.send("PATCH", base+"/2", agent, body); code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}

	code, obj, _ := f.send("PATCH", base+"/2", agent, `{"state":"cerrada","state_reason":"duplicate","duplicate_of":1}`)
	if code != http.StatusOK || obj["state_reason"] != "duplicate" || obj["duplicate_of"] != float64(1) {
		t.Fatalf("cerrar como duplicada: %d %v", code, obj)
	}
	if _, _, rows := f.send("GET", base+"?state_reason=duplicate", "", ""); len(rows) != 1 {
		t.Fatalf("filtro: %v", rows)
	}
	if _, _, rows := f.send("GET", base+"?state_reason=outdated", "", ""); len(rows) != 0 {
		t.Fatalf("filtro sin nada: %v", rows)
	}

	// Con la original oculta, su número no sale para quien no modera.
	if err := f.q.HideDiscussion(t.Context(), store.HideDiscussionParams{ProjectID: f.pub.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("GET", base+"/2", "", "")
	if code != http.StatusOK || obj["state_reason"] != "duplicate" || obj["duplicate_of"] != nil {
		t.Fatalf("la oculta se delata: %d %v", code, obj)
	}

	code, obj, _ = f.send("PATCH", base+"/2", agent, `{"state":"abierta"}`)
	if code != http.StatusOK || obj["state_reason"] != nil {
		t.Fatalf("reabrir quita el motivo: %d %v", code, obj)
	}
}
