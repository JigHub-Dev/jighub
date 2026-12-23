package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las listas de seguidores y seguidos: lo que se sigue sale; lo oculto, lo bloqueado con quien mira y las organizaciones que
// no se ven, no.
func TestAPISeguidoresYSeguidos(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	caro, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "caro", DisplayName: "Caro"})
	if err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserCommunity)
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserCommunity)
	deCaro := f.token(t, caro, caro, authz.UserRead, authz.UserCommunity)

	for _, x := range [][2]string{{"/api/v1/users/beto/follow", ana}, {"/api/v1/users/beto/follow", deCaro}, {"/api/v1/users/caro/follow", ana}, {"/api/v1/orgs/acme/follow", ana}} {
		if code, obj, _ := f.send("PUT", x[0], x[1], ""); code != http.StatusOK {
			t.Fatalf("seguir %s: %d %v", x[0], code, obj)
		}
	}
	names := func(path, token string) string {
		t.Helper()
		code, obj, rows := f.send("GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		var out []string
		for _, r := range rows {
			m := r.(map[string]any)
			out = append(out, m["kind"].(string)+":"+m["handle"].(string))
		}
		return strings.Join(out, " ")
	}
	if got := names("/api/v1/users/beto/followers", ""); got != "person:caro person:ana" {
		t.Fatalf("seguidores de beto: %q", got)
	}
	if got := names("/api/v1/users/ana/following", ana); got != "person:caro person:beto org:acme" {
		t.Fatalf("seguidos de ana: %q", got)
	}

	// Un perfil oculto no sale en la lista de nadie ni enseña las suyas.
	if _, err := f.pool.Exec(ctx, `UPDATE users SET profile_hidden = true WHERE id = $1`, caro.ID); err != nil {
		t.Fatal(err)
	}
	if got := names("/api/v1/users/beto/followers", ""); got != "person:ana" {
		t.Fatalf("con caro oculta: %q", got)
	}
	if code, _, _ := f.send("GET", "/api/v1/users/caro/followers", beto, ""); code != http.StatusNotFound {
		t.Fatalf("las listas de una oculta: %d", code)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET profile_hidden = false WHERE id = $1`, caro.ID); err != nil {
		t.Fatal(err)
	}

	// Con un bloqueo de por medio con quien mira, no sale.
	if _, err := f.pool.Exec(ctx, `INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)`, caro.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}
	if got := names("/api/v1/users/ana/following", beto); got != "person:beto org:acme" {
		t.Fatalf("caro bloqueó a beto: %q", got)
	}

	// Una organización que pasa a privada deja de salir para quien no es de ella.
	if _, err := f.pool.Exec(ctx, `UPDATE organizations SET private = true WHERE id = $1`, f.org.ID); err != nil {
		t.Fatal(err)
	}
	if got := names("/api/v1/users/ana/following", ""); strings.Contains(got, "org:") {
		t.Fatalf("la organización privada se ve sin cuenta: %q", got)
	}
}
