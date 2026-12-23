package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
)

func init() {
	escrituras["POST /api/v1/user/token/rotate"] = struct{ api, web string }{"", "la persona, desde sus ajustes de tokens; el propio token, sin permiso"}
}

func TestElTokenCambiaSuSecretoSinGanarNada(t *testing.T) {
	m := withAccounts(t)
	token := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	bot, ana := m.bot.ID, m.ana.ID
	type fila struct {
		created, expires time.Time
		by               string
		perms            []string
	}
	vivas := func() (out []fila) {
		rows, err := m.pool.Query(context.Background(),
			`SELECT created_at, expires_at, coalesce(created_by::text, ''), permissions FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL`, bot)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var f fila
			if err := rows.Scan(&f.created, &f.expires, &f.by, &f.perms); err != nil {
				t.Fatal(err)
			}
			out = append(out, f)
		}
		return out
	}
	antes := vivas()
	if len(antes) != 1 || antes[0].by != ana.String() {
		t.Fatalf("antes: %+v", antes)
	}

	code, obj, _ := m.send("POST", "/api/v1/user/token/rotate", token, "")
	nuevo, _ := obj["token"].(string)
	if code != http.StatusOK || !strings.HasPrefix(nuevo, "jh_agt_") || nuevo == token {
		t.Fatalf("rotar: %d %v", code, obj["error"])
	}
	despues := vivas()
	if len(despues) != 1 || !despues[0].expires.Equal(antes[0].expires) || !despues[0].created.Equal(antes[0].created) ||
		despues[0].by != antes[0].by || strings.Join(despues[0].perms, ",") != strings.Join(antes[0].perms, ",") {
		t.Fatalf("la credencial cambió: %+v → %+v", antes, despues)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", token, ""); code != http.StatusUnauthorized {
		t.Errorf("el secreto viejo sigue valiendo: %d", code)
	}
	if code, _, _ := m.send("POST", "/api/v1/user/token/rotate", token, ""); code != http.StatusUnauthorized {
		t.Errorf("el secreto viejo rota: %d", code)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", nuevo, ""); code != http.StatusOK {
		t.Errorf("el secreto nuevo no entra: %d", code)
	}
}
