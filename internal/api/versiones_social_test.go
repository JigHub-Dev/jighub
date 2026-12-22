package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIDiscusionYReaccionesDeUnaVersion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub) // abrir la discusión de una versión pide project.settings, de quien mantiene
	ctx := context.Background()
	const base = "/api/v1/projects/acme/abierto/releases"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)
	noSettings := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	readOnly := f.token(t, f.beto, f.beto, authz.ProjectRead)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	sheet := func(token string) map[string]any {
		t.Helper()
		code, obj, _ := f.send("GET", base+"/v1", token, "")
		if code != http.StatusOK {
			t.Fatalf("leer la versión: %d %v", code, obj)
		}
		return obj
	}

	// Un borrador no tiene reacciones ni discusión.
	if code, obj, _ := f.send("POST", base, maint, `{"tag":"v1","notes":"Notas.","tx":4}`); code != http.StatusCreated {
		t.Fatalf("borrador: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/v1/reactions", maint, `{"emoji":"+1"}`); code != http.StatusNotFound {
		t.Fatalf("reaccionar a un borrador: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/v1/discussion", maint, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("discusión de un borrador: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/v1/publish", maint, `{}`); code != http.StatusOK {
		t.Fatalf("publicar: %d %v", code, obj)
	}

	// La abre una persona que mantiene, con un token que pueda cambiar los ajustes, y una sola vez.
	for name, token := range map[string]string{"sin project.settings": noSettings, "otra cuenta": other, "un agente": agent} {
		if code, obj, _ := f.send("POST", base+"/v1/discussion", token, ""); code != http.StatusForbidden {
			t.Fatalf("%s no abre la discusión: %d %v", name, code, obj)
		}
	}
	code, obj, _ := f.send("POST", base+"/v1/discussion", maint, "")
	if code != http.StatusCreated || obj["number"] != float64(1) {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/v1/discussion", maint, ""); code != http.StatusConflict {
		t.Fatalf("una por versión: %d %v", code, obj)
	}
	if d, _ := sheet("")["discussion"].(map[string]any); d["number"] != float64(1) {
		t.Fatalf("la versión dice su discusión: %v", d)
	}

	// Reacciones: las de cualquier conversación, idempotentes.
	if code, obj, _ = f.send("POST", base+"/v1/reactions", readOnly, `{"emoji":"+1"}`); code != http.StatusForbidden {
		t.Fatalf("sin project.comment no se reacciona: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/v1/reactions", agent, `{"emoji":"+1"}`); code != http.StatusOK || obj["changed"] != true {
		t.Fatalf("un agente reacciona: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/v1/reactions", agent, `{"emoji":"+1"}`); code != http.StatusOK || obj["changed"] != false {
		t.Fatalf("repetir no la quita: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/v1/reactions", other, `{"emoji":"+1"}`); code != http.StatusOK {
		t.Fatalf("otra cuenta: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/v1/reactions", other, `{"emoji":"no"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("emoji desconocido: %d %v", code, obj)
	}
	counts, _ := sheet("")["reactions"].([]any)
	if len(counts) != 1 || counts[0].(map[string]any)["count"] != float64(2) {
		t.Fatalf("cuentas al leer: %v", counts)
	}
	if code, obj, _ = f.send("DELETE", base+"/v1/reactions?emoji=%2B1", other, ""); code != http.StatusOK || obj["changed"] != true {
		t.Fatalf("quitar la propia: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", base+"/v1/reactions?emoji=%2B1", other, ""); code != http.StatusOK || obj["changed"] != false {
		t.Fatalf("quitar la que no está: %d %v", code, obj)
	}

	// Oculta: la versión solo la dice a quien modera.
	if err := f.q.HideDiscussion(ctx, store.HideDiscussionParams{ProjectID: f.pub.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	if d := sheet(other)["discussion"]; d != nil {
		t.Fatalf("oculta: %v", d)
	}
	if d := sheet(maint)["discussion"]; d == nil {
		t.Fatal("quien modera la sigue viendo")
	}

	// Apagadas, ni se dice ni se abre.
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET discussions_on = false WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if d := sheet(maint)["discussion"]; d != nil {
		t.Fatalf("apagadas: %v", d)
	}
	if code, obj, _ = f.send("POST", base+"/v1/discussion", maint, ""); code != http.StatusNotFound {
		t.Fatalf("apagadas, no se abre: %d %v", code, obj)
	}
}
