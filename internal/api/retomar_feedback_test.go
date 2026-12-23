package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// carpetasJig da una carpeta del bot con borrador y otra de otro agente de la misma persona.
func carpetasJig(owner string) func(op string, args map[string]any) (any, string) {
	return func(op string, args map[string]any) (any, string) {
		if op != "folders" {
			return jigHandler(op, args)
		}
		carpeta := func(name, agent, task string) map[string]any {
			return map[string]any{"folder": name, "state": "busy", "agent": agent, "task": task, "draft_total": 2, "base_tx": 3,
				"paths": []string{"a.go", "b.go"}, "responsible": map[string]any{"kind": "user", "id": "user:" + owner}}
		}
		return map[string]any{"tip": 5, "folders": []any{carpeta("p-01", "claude-ana/sub", "a medias"), carpeta("p-02", "otro", "ajena")}}, ""
	}
}

// Otra sesión dejó una carpeta con cambios: sale la suya, no la de otro agente.
func TestResumeFolders(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, carpetasJig(f.ana.ID.String()))
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	list, _ := obj["folders"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("resume: %d %v", code, obj)
	}
	if x, _ := list[0].(map[string]any); x["folder"] != "p-01" || x["files"] != float64(2) || x["behind"] != float64(2) {
		t.Errorf("carpeta: %v", x)
	}
}

// «Retomar» trae los reparos abiertos y los hilos sin contestar de sus cambios; al contestar, el hilo sale y el reparo queda
// marcado hasta que lo cierre quien lo puso.
func TestResumeFeedback(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	f.seedTrunk(t, f.priv, 3)
	if err := f.q.UpsertChangeAuthorship(context.Background(), store.UpsertChangeAuthorshipParams{ProjectID: f.priv.ID, Tx: 3, AuthorID: &f.bot.ID}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)

	const change = "/api/v1/projects/acme/cerrado/changes/3"
	if code, obj, _ := f.send("POST", change+"/reviews", ana, `{"state":"concern","body":"falta la prueba"}`); code != 201 {
		t.Fatalf("reparo: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", change+"/comments", ana, `{"body":"por que asi"}`); code != 201 {
		t.Fatalf("comentario: %d %v", code, obj)
	}
	feedback := func() map[string]map[string]any {
		t.Helper()
		code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
		if code != 200 {
			t.Fatalf("resume: %d %v", code, obj)
		}
		out := map[string]map[string]any{}
		list, _ := obj["feedback"].([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			kind, _ := m["kind"].(string)
			out[kind] = m
		}
		return out
	}
	got := feedback()
	if got["reparo"]["text"] != "falta la prueba" || got["reparo"]["answered"] == true || got["hilo"]["text"] != "por que asi" || got["hilo"]["tx"] != float64(3) {
		t.Fatalf("antes de contestar: %v", got)
	}
	if code, obj, _ := f.send("POST", change+"/comments", bot, `{"body":"arreglado en @4"}`); code != 201 {
		t.Fatalf("contestar: %d %v", code, obj)
	}
	got = feedback()
	if got["reparo"]["answered"] != true || got["hilo"] != nil {
		t.Errorf("después de contestar: %v", got)
	}
}
