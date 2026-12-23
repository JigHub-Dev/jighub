package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las alertas de atasco y sus umbrales son de los miembros: por la API, en el vistazo y con jh.
func TestAlertasDeAtasco(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	ctx := context.Background()
	org, err := f.q.GetOrgBySlug(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "cerrado"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.StallAlertOpen(ctx, store.StallAlertOpenParams{ProjectID: p.ID, Kind: "no_land", Title: "No entra nada desde hace 3 h",
		Detail: "Mira la cola.", Path: "/cola", SinceAt: pgtype.Timestamptz{Time: time.Now().Add(-3 * time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead) // jh pide user.read para entrar
	code, obj, _ := f.send("GET", priv+"/swarm/alerts", ana, "")
	if code != 200 {
		t.Fatalf("miembro: %d %v", code, obj)
	}
	list := obj["alerts"].([]any)
	th := obj["thresholds"].(map[string]any)
	if len(list) != 1 || list[0].(map[string]any)["url"] != "https://hub.example.com/acme/cerrado/cola" || th["no_land_minutes"].(float64) != 120 || th["defaults"] != true {
		t.Errorf("alertas: %v", obj)
	}
	_, swarm, _ := f.send("GET", priv+"/swarm", ana, "")
	found := false
	for _, x := range swarm["stuck"].([]any) {
		found = found || x.(map[string]any)["kind"] == "alert"
	}
	if !found {
		t.Errorf("la alerta no sale en el vistazo: %v", swarm["stuck"])
	}

	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	fuera := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	for _, c := range []struct {
		name, path, token string
		want              int
	}{{"privado sin acceso", priv, fuera, 404}, {"público sin ser miembro", pub, fuera, 403}, {"sin token", pub, "", 401}} {
		if code, _, _ := f.send("GET", c.path+"/swarm/alerts", c.token, ""); code != c.want {
			t.Errorf("%s: %d, quería %d", c.name, code, c.want)
		}
	}

	codigo, out := jhDe(t, f.servidor(t), ana)("enjambre", "alertas", "acme/cerrado")
	if codigo != 0 || !strings.Contains(out, "No entra nada desde hace 3 h") {
		t.Errorf("jh enjambre alertas: %d %s", codigo, out)
	}
}
