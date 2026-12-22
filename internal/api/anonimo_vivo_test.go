package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Tres personas en un proyecto público: sin token, con cuenta sin ser miembro y miembro. Las dos primeras ven lo mismo: cuántos
// agentes trabajan y el estado, ni carpetas (decisión 7) ni aprobaciones de zona ni el evento de que hay una pendiente
// (COMUNIDAD §7), igual que la web. El miembro las ve.
func TestSwarmAndApprovalsAPIForThreeViewers(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.pub, 3)
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	for _, kind := range []string{"land", "aprobacion"} {
		if _, err := f.q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &f.pub.ID, Kind: kind, Title: "evento " + kind, Data: []byte("{}"), DedupeKey: "anon:" + kind}); err != nil {
			t.Fatal(err)
		}
	}
	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	quien := []struct {
		nombre  string
		token   string
		miembro bool
		sinAcc  int // estado de approvals si no es miembro
	}{
		{"anónimo", "", false, 401},
		{"con cuenta sin ser miembro", f.token(t, nora, nora, authz.ProjectRead), false, 403},
		{"miembro", f.token(t, f.beto, f.beto, authz.ProjectRead), true, 200},
	}
	for _, q := range quien {
		code, obj, _ := f.send("GET", base+"/swarm", q.token, "")
		if code != 200 || obj["agents_working"].(float64) != 1 || obj["status"] == nil {
			t.Fatalf("%s: el recuento y el estado son públicos: %d %v", q.nombre, code, obj)
		}
		if n := len(obj["folders"].([]any)); (n > 0) != q.miembro {
			t.Errorf("%s: carpetas del enjambre = %d", q.nombre, n)
		}
		code, _, arr := f.send("GET", base+"/approvals", q.token, "")
		if code != q.sinAcc || (q.miembro && len(arr) != 1) || (!q.miembro && arr != nil) {
			t.Errorf("%s: approvals: %d %v", q.nombre, code, arr)
		}
		code, obj, _ = f.send("GET", base+"/events", q.token, "")
		if code != 200 {
			t.Fatalf("%s: events: %d", q.nombre, code)
		}
		var aprobaciones int
		for _, x := range obj["data"].([]any) {
			if x.(map[string]any)["title"] == "evento aprobacion" {
				aprobaciones++
			}
		}
		if (aprobaciones > 0) != q.miembro {
			t.Errorf("%s: eventos de aprobación = %d", q.nombre, aprobaciones)
		}
	}
}
