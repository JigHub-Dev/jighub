package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/community"
	"jighub/internal/store"
)

// El perfil de otra cuenta enseña lo que destacó y puedes leer: lo privado no sale a quien no lo lee.
func TestAPIDestacadosDeOtraCuenta(t *testing.T) {
	f := withAccounts(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	for _, p := range []store.Project{f.pub, f.priv} {
		f.exec(t, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, f.ana.ID, p.ID)
	}
	for _, route := range []string{"/api/v1/users/ana/starred", "/api/v1/users/ana/lists", "/api/v1/orgs/acme/lists"} {
		code, obj, _ := f.send("GET", route, "", "")
		if code != 200 {
			t.Fatalf("%s: %d %v", route, code, obj)
		}
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "acme/"+f.priv.Slug) {
			t.Errorf("%s enseña un proyecto privado: %s", route, b)
		}
		if strings.HasSuffix(route, "starred") && !strings.Contains(string(b), "acme/"+f.pub.Slug) {
			t.Errorf("falta el público: %s", b)
		}
	}
}
