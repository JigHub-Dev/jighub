package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

func TestSesionesEnsenaLosTokensPropiosYNoLosAjenos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	token := func(u uuid.UUID, name string) string {
		var id string
		if err := e.pl.QueryRow(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, expires_at)
			VALUES ($1, $2, 'jh_pat_x', $3, '{project.read}', $1, now() + interval '1 day') RETURNING id::text`, u, name, []byte(name)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, theirs := token(ana.ID, "portatil-de-ana"), token(beto.ID, "portatil-de-beto")
	if _, err := e.service.NewSession(ctx, beto.ID, auth.Client{UserAgent: uaSafariIOS, IP: "203.0.113.9"}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/ajustes/sesiones"), 200, "Máquinas, aplicaciones y tokens", "portatil-de-ana")
	if strings.Contains(b, "portatil-de-beto") || strings.Contains(b, "203.0.113.9") {
		t.Fatal("la pantalla enseña lo de otra cuenta")
	}
	revoked := func(id string) bool {
		var yes bool
		if err := e.pl.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM api_tokens WHERE id = $1`, id).Scan(&yes); err != nil {
			t.Fatal(err)
		}
		return yes
	}
	e.cpost(t, "/ajustes/sesiones/aparatos/token/"+theirs+"/cerrar", url.Values{})
	e.cpost(t, "/ajustes/sesiones/aparatos/cerrar-cuenta", url.Values{"cuenta": {"beto"}})
	if revoked(theirs) || len(e.sessionIDs(t, beto.ID)) != 1 {
		t.Fatal("se cerró lo de otra cuenta")
	}
	if w := e.cpost(t, "/ajustes/sesiones/aparatos/token/"+mine+"/cerrar", url.Values{}); w.Code != http.StatusSeeOther || !revoked(mine) {
		t.Fatalf("cerrar lo propio: %d", w.Code)
	}
}
