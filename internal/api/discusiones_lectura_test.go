package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIDiscusionesSeLeenAbrenYResponden(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	const base = "/api/v1/projects/acme/abierto/discussions"
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	readOnly := f.token(t, f.beto, f.beto, authz.ProjectRead)

	if code, obj, _ := f.send("POST", base, readOnly, `{"category":"general","title":"Hola","body":"texto"}`); code != http.StatusForbidden {
		t.Fatalf("sin project.comment no se abre: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, agent, `{"category":"general","title":"Sin texto","body":"  "}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("sin texto no se abre: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base, agent, `{"category":"general","title":"¿Soportar Windows?","body":"Pregunto."}`)
	if code != http.StatusCreated || obj["number"] != float64(1) {
		t.Fatalf("un agente abre una discusión: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/1/comments", agent, `{"body":"Yo digo que sí."}`); code != http.StatusCreated {
		t.Fatalf("responder: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", base+"/1", "", "")
	if code != http.StatusOK || obj["body"] != "Pregunto." || obj["comments"] != float64(1) {
		t.Fatalf("un anónimo la lee en un proyecto público: %d %v", code, obj)
	}

	// Cerrar y reabrir: quien la abrió sí, otra cuenta no; la que cerró quien mantiene no la reabre quien la abrió.
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ = f.send("PATCH", base+"/1", other, `{"state":"cerrada"}`); code != http.StatusForbidden {
		t.Fatalf("otra cuenta no la cierra: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", agent, `{"state":"cerrada"}`); code != http.StatusOK || obj["state"] != "cerrada" {
		t.Fatalf("quien la abrió la cierra: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", agent, `{"state":"abierta"}`); code != http.StatusOK || obj["state"] != "abierta" {
		t.Fatalf("y la reabre: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/1", agent, `{"answer_comment_id":"no-es"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("en general no hay respuesta marcada: %d %v", code, obj)
	}

	// Oculta: para quien no mantiene no existe, ni en la lista.
	d, _, err := svc.DiscussionByNumber(ctx, f.pub.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.HideDiscussion(ctx, store.HideDiscussionParams{ProjectID: f.pub.ID, Number: d.Number}); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ = f.send("GET", base+"/1", readOnly, ""); code != http.StatusNotFound {
		t.Fatalf("oculta: %d %v", code, obj)
	}
	if _, _, rows := f.send("GET", base, readOnly, ""); len(rows) != 0 {
		t.Fatalf("la oculta no se lista: %v", rows)
	}
	if code, obj, _ = f.send("POST", base+"/1/comments", agent, `{"body":"otra"}`); code != http.StatusNotFound {
		t.Fatalf("no se responde a la oculta: %d %v", code, obj)
	}

	// Apagadas, no existen.
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET discussions_on = false WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ = f.send("GET", base, readOnly, ""); code != http.StatusNotFound {
		t.Fatalf("apagadas: %d", code)
	}
}
