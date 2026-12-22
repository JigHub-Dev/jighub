package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestPlantillaDeWebhookPorLaAPI(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	base := "/api/v1/projects/acme/abierto/webhooks"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	hooks := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	preview := `{"body_template":"{\"n\": {{data.number}}}","event":"issue.opened"}`
	if code, _, _ := f.send("POST", base+"/template-preview", rd, preview); code != 403 {
		t.Fatalf("sin project.settings no hay vista previa: %d", code)
	}
	code, obj, _ := f.send("POST", base+"/template-preview", hooks, preview)
	if code != 200 || obj["body"] != `{"n": 7}` || obj["event"] != "issue.opened" {
		t.Fatalf("vista previa: %d %v", code, obj)
	}
	for _, bad := range []string{`{"body_template":"{{nope}}"}`, `{"body_template":""}`, `{"body_template":"{}","event":"no.existe"}`} {
		if code, obj, _ := f.send("POST", base+"/template-preview", hooks, bad); code != 422 {
			t.Fatalf("%s: %d %v", bad, code, obj)
		}
	}
	code, obj, _ = f.send("POST", base, hooks, `{"name":"propio","url":"https://ejemplo.com/x","body_template":"{\"t\":\"{{type}}\"}"}`)
	if code != 201 || obj["body_template"] != `{"t":"{{type}}"}` {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	if code, obj, _ := f.send("PATCH", base+"/"+id, hooks, `{"name":"otro"}`); code != 200 || obj["body_template"] != `{"t":"{{type}}"}` {
		t.Fatalf("cambiar otra cosa la conserva: %d %v", code, obj)
	}
	if code, _, _ := f.send("PATCH", base+"/"+id, hooks, `{"format":"slack"}`); code != 422 {
		t.Fatalf("a chat con plantilla: %d", code)
	}
	if code, obj, _ := f.send("PATCH", base+"/"+id, hooks, `{"format":"slack","body_template":""}`); code != 200 || obj["body_template"] != "" {
		t.Fatalf("a chat quitándola: %d %v", code, obj)
	}
}
