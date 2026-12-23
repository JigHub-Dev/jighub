package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// Lo que hizo un agente: solo lo de proyectos que quien pide puede leer, lo último primero, y nada de un perfil sin publicar.
func TestAPITrabajoDeUnAgente(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	const path = "/api/v1/users/claude-ana/work"
	for _, x := range []struct {
		priv   bool
		tx     int
		motive string
		ago    int // días
	}{{false, 1, "arregla el saludo", 3}, {false, 2, "documenta la orden", 1}, {true, 1, "qx-secreto", 2}} {
		p := f.pub
		if x.priv {
			p = f.priv
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, $2::bigint, $2::bigint - 1, 'land', 'claude-ana', $3::text, $3::text, 'd', 1, false, now() - make_interval(days => $4))`, p.ID, x.tx, x.motive, x.ago); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) VALUES ($1, '', $2, $3, 'token')`, p.ID, x.tx, f.bot.ID); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, _ := f.send("GET", path, "", ""); code != http.StatusNotFound {
		t.Fatalf("un agente sin perfil público: %d", code)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	motives := func(token string) []string {
		t.Helper()
		code, obj, rows := f.send("GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.(map[string]any)["motive"].(string))
		}
		return out
	}
	if got := motives(""); len(got) != 2 || got[0] != "documenta la orden" || got[1] != "arregla el saludo" {
		t.Fatalf("sin cuenta: %v", got)
	}
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead)
	if got := motives(ana); len(got) != 3 {
		t.Fatalf("quien lee el privado lo ve: %v", got)
	}
}
