package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// D36 por la API: sin triaje, quien abrió un issue no reabre lo que cerró otra persona, ni reabre o reescribe uno bloqueado.
func TestIssueAuthorLimitsAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	url := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	author := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	patch := func(token, body string, want int, code string) {
		t.Helper()
		if got, obj, _ := f.send("PATCH", url+"/1", token, body); got != want || errCode(obj) != code {
			t.Fatalf("PATCH %s: %d %v", body, got, obj)
		}
	}
	if code, obj, _ := f.send("POST", url, author, `{"title":"Original","body":"texto"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}

	patch(author, `{"state":"closed"}`, 200, "")
	patch(author, `{"state":"open"}`, 200, "")
	patch(author, `{"state":"open"}`, 200, "") // ya abierto: no hace nada

	patch(maint, `{"state":"closed"}`, 200, "")
	patch(author, `{"state":"open"}`, 403, "forbidden")
	patch(author, `{"title":"Corregido"}`, 403, "forbidden") // lo cerró quien mantiene: ya no lo reescribe
	patch(author, `{"body":"otro"}`, 403, "forbidden")
	patch(author, `{"title":"Otro","state":"open"}`, 403, "forbidden")

	// Lo que cerró un cambio: el autor lo reabre solo diciendo qué sigue fallando.
	if _, err := f.pool.Exec(context.Background(), "UPDATE issues SET closed_by_tx = 5 WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	patch(author, `{"state":"open"}`, 400, "invalid_request")
	patch(author, `{"state":"open","comment":"  "}`, 400, "invalid_request")
	patch(author, `{"comment":"suelto"}`, 400, "invalid_request")
	patch(author, `{"state":"open","comment":"aún falla"}`, 200, "")
	if _, obj, _ := f.send("GET", url+"/1", maint, ""); obj["state"] != "open" || !strings.Contains(fmt.Sprint(obj["thread"]), "aún falla") {
		t.Fatalf("reabierto con el comentario: %v", obj)
	}
	patch(maint, `{"state":"closed"}`, 200, "")

	patch(maint, `{"locked":true}`, 200, "")
	patch(author, `{"title":"Otro"}`, 403, "locked")
	patch(author, `{"body":"otro"}`, 403, "locked")
	patch(author, `{"state":"open"}`, 403, "locked")
	_, obj, _ := f.send("GET", url+"/1", maint, "")
	if obj["state"] != "closed" || obj["title"] != "Original" || obj["body"] != "texto" {
		t.Fatalf("no cambió nada: %v", obj)
	}

	patch(maint, `{"title":"De ana","state":"open"}`, 200, "")
}
