package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestCloseAccess(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	a, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	account := func(handle string) uuid.UUID {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.NewSession(ctx, u.ID, auth.Client{}); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
			VALUES ($1, 't', 'p', sha256($2), '{project.read}', now() + interval '1 day')`, u.ID, []byte(handle)); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	quedan := func(user uuid.UUID) (s, k int) {
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sessions WHERE user_id = $1),
			(SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL)`, user).Scan(&s, &k); err != nil {
			t.Fatal(err)
		}
		return s, k
	}
	ana, beto := account("ana"), account("beto")
	if c, err := a.CloseAccess(ctx, ana, false); err != nil || c != (auth.Closed{Sessions: 1}) {
		t.Fatalf("solo sesiones: %+v %v", c, err)
	}
	if s, k := quedan(ana); s != 0 || k != 1 {
		t.Errorf("ana sin --con-tokens: %d sesiones, %d tokens", s, k)
	}
	if s, k := quedan(beto); s != 1 || k != 1 {
		t.Errorf("la otra cuenta se tocó: %d sesiones, %d tokens", s, k)
	}
	if c, err := a.CloseAccess(ctx, uuid.Nil, true); err != nil || c.Sessions != 1 || c.Tokens != 2 {
		t.Fatalf("todas, con tokens: %+v %v", c, err)
	}
	if s, k := quedan(beto); s != 0 || k != 0 {
		t.Errorf("beto tras --todas: %d sesiones, %d tokens", s, k)
	}
}

func TestSecureAccount(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	a, err := auth.New(pool, q, base, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := func(sql string, args ...any) (out uuid.UUID) {
		if err := pool.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo-x", Name: "Equipo X"})
	if err != nil {
		t.Fatal(err)
	}
	person := func(handle string) uuid.UUID {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	agent := func(handle string, user, org *uuid.UUID) uuid.UUID {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: user, ResponsibleOrgID: org})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	ana, beto := person("ana"), person("beto")
	suyo, ajeno := agent("bot-de-ana", &ana, nil), agent("bot-de-org", nil, &org.ID)
	token := func(user uuid.UUID) uuid.UUID {
		return id(`INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at)
			VALUES ($1, 't', 'p', sha256(convert_to(gen_random_uuid()::text, 'UTF8')), '{project.read}', now() + interval '1 day') RETURNING id`, user)
	}
	grant := func(user uuid.UUID, approver *uuid.UUID, jkt string) uuid.UUID {
		return id(`INSERT INTO oauth_grants (app_id, user_id, scopes, jkt, approved_by)
			SELECT id, $1, '{project.read}', $3, $2 FROM oauth_apps WHERE client_id = 'jig' RETURNING id`, user, approver, jkt)
	}
	runner := func(owner uuid.UUID, name string) uuid.UUID {
		return id(`INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) VALUES ($1, $2, $3, $3, '{}') RETURNING id`, org.ID, owner, name)
	}
	propio := map[string]uuid.UUID{
		"api_tokens de ana": token(ana), "api_tokens de su agente": token(suyo),
	}
	ajenos := map[string]uuid.UUID{"api_tokens del agente de la organización": token(ajeno), "api_tokens de beto": token(beto)}
	grants := map[string]uuid.UUID{
		"su máquina": grant(ana, &ana, "k1"), "la que aprobó para el agente de la organización": grant(ajeno, &ana, "k2"), "su aplicación": grant(ana, nil, ""),
	}
	otrasGrants := map[string]uuid.UUID{"la máquina de beto": grant(beto, &beto, "k3"), "la que aprobó beto": grant(ajeno, &beto, "k4")}
	runnerAna, runnerBeto := runner(ana, "de-ana"), runner(beto, "de-beto")
	session := func(user uuid.UUID) string {
		tok, err := a.NewSession(ctx, user, auth.Client{})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	current, other, deBeto := session(ana), session(ana), session(beto)

	revoked := func(table string, row uuid.UUID) (out bool) {
		if err := pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM `+table+` WHERE id = $1`, row).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := auth.Owned{Tokens: 2, Machines: 2, Runners: 1, Apps: 1}
	if got, err := a.Revocable(ctx, ana); err != nil || got != want {
		t.Fatalf("revocable: %+v %v", got, err)
	}

	// Desmarcado: solo las demás sesiones.
	out, err := a.SecureAccount(ctx, ana, auth.Securing{Current: current})
	if err != nil || out.Sessions != 1 || out.Total() != 0 {
		t.Fatalf("sin revocar: %+v %v", out, err)
	}
	if _, err := a.UserFor(ctx, other); err == nil {
		t.Error("la otra sesión sigue viva")
	}
	if got, err := a.Revocable(ctx, ana); err != nil || got != want {
		t.Fatalf("desmarcado no revoca: %+v %v", got, err)
	}

	// Quitar la única forma de entrar falla y no corta nada.
	if err := q.AddCredential(ctx, store.AddCredentialParams{CredentialID: []byte("unica"), UserID: beto, Name: "k", Credential: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SecureAccount(ctx, beto, auth.Securing{Revoke: true, Passkey: []byte("unica")}); !errors.Is(err, auth.ErrLastSignInMethod) {
		t.Fatalf("única passkey: %v", err)
	}
	if revoked("api_tokens", ajenos["api_tokens de beto"]) {
		t.Fatal("un fallo no revoca nada")
	}
	if _, err := a.UserFor(ctx, deBeto); err != nil {
		t.Fatal("un fallo no cierra sesiones")
	}

	// Marcado.
	out, err = a.SecureAccount(ctx, ana, auth.Securing{Current: current, Revoke: true})
	if err != nil || out.Owned != want || len(out.Gone) != 1 || out.Gone[0] != runnerAna {
		t.Fatalf("revocando: %+v %v", out, err)
	}
	for que, row := range propio {
		if !revoked("api_tokens", row) {
			t.Errorf("%s sigue vivo", que)
		}
	}
	for que, row := range grants {
		if !revoked("oauth_grants", row) {
			t.Errorf("%s sigue viva", que)
		}
	}
	for que, row := range ajenos {
		if revoked("api_tokens", row) {
			t.Errorf("se revocó %s", que)
		}
	}
	for que, row := range otrasGrants {
		if revoked("oauth_grants", row) {
			t.Errorf("se revocó %s", que)
		}
	}
	if !revoked("runners", runnerAna) || revoked("runners", runnerBeto) {
		t.Error("solo se revoca el ejecutor de ana")
	}
	for _, tok := range []string{current, deBeto} {
		if _, err := a.UserFor(ctx, tok); err != nil {
			t.Error("la sesión actual y la de otra persona siguen")
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'auth.access.closed' AND actor_id = $1`, ana).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
}
