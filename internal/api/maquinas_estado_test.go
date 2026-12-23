package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las máquinas las ven los miembros, sin claves ni direcciones; la de quien no administra el proyecto consta como que no
// puede correrlo.
func TestMachinesMembersOnly(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigHandler) // la ruta se registra con las de jig
	ctx := context.Background()
	for _, m := range []struct {
		name  string
		owner store.User
	}{{"de-ana", f.ana}, {"de-beto", f.beto}} {
		r, err := f.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: f.org.ID, OwnerUserID: m.owner.ID, Name: m.name,
			Jkt: "jkt-secreto-" + m.name, PublicJwk: json.RawMessage(`{}`), MachineOs: "linux"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.AddRunnerProject(ctx, store.AddRunnerProjectParams{RunnerID: r.ID, ProjectID: f.priv.ID, AddedBy: &m.owner.ID}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.TouchRunner(ctx, store.TouchRunnerParams{ID: r.ID, LastSeenIp: "203.0.113.9"}); err != nil {
			t.Fatal(err)
		}
	}
	const priv, pub = "/api/v1/projects/acme/cerrado/machines", "/api/v1/projects/acme/abierto/machines"
	code, obj, _ := f.send("GET", priv, f.token(t, f.ana, f.ana, authz.ProjectRead), "")
	if code != 200 || obj["live"] != false {
		t.Fatalf("miembro: %d %v", code, obj)
	}
	raw := fmt.Sprint(obj)
	for _, secret := range []string{"jkt-secreto", "203.0.113.9"} {
		if strings.Contains(raw, secret) {
			t.Errorf("salió %q: %s", secret, raw)
		}
	}
	list, _ := obj["machines"].([]any)
	if len(list) != 2 {
		t.Fatalf("máquinas: %v", obj)
	}
	for _, x := range list {
		m := x.(map[string]any)
		if m["online"] != true || m["can_run"] != (m["name"] == "de-ana") {
			t.Errorf("máquina: %v", m)
		}
	}
	if code, _, _ := f.send("GET", priv, f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("sin acceso: %d", code)
	}
	eva, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", pub, f.token(t, eva, eva, authz.ProjectRead), ""); code != 404 {
		t.Errorf("público sin ser miembro: %d", code)
	}
	if code, _, _ := f.send("GET", pub, "", ""); code != 401 {
		t.Errorf("sin cuenta: %d", code)
	}
}
