package tokens_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type env struct {
	pool   *pgxpool.Pool
	q      *store.Queries
	az     *authz.Authorizer
	acc    *accounts.Service
	tok    *tokens.Service
	org    store.Organization
	pub    store.Project
	priv   store.Project
	person store.User
	other  store.User
	agent  store.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	az := authz.New(q)
	e := &env{pool: pool, q: q, az: az, acc: accounts.New(pool, az), tok: tokens.New(pool, az)}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.person, e.other = mk("ana"), mk("beto")
	var err error
	if e.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{e.person, e.other} {
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	if e.pub, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "abierto", Name: "Abierto", JigdProject: "abierto", Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	if e.priv, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &e.person.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if e.agent, err = e.acc.CreateAgent(ctx, e.caller(e.person), accounts.AgentInput{Handle: "claude-ana"}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.5"}
}

func kind(t *testing.T, err error, k accounts.Kind, what string) {
	t.Helper()
	if accounts.KindOf(err) != k {
		t.Errorf("%s: error %v (clase %d), se esperaba %d", what, err, accounts.KindOf(err), k)
	}
}

func TestCrearAutenticarYRevocar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	raw, tok, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.person, Name: "CI", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, tokens.PrefixPerson) || len(raw) != len(tokens.PrefixPerson)+40 {
		t.Fatalf("formato del token: %q", raw)
	}
	if strings.Contains(string(tok.TokenHash), raw) || len(tok.TokenHash) != 32 {
		t.Fatal("solo se guarda el hash")
	}
	if d := time.Until(tok.ExpiresAt.Time); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("vencimiento por defecto de 30 días: %v", d)
	}
	pr, err := e.tok.Authenticate(ctx, raw, "198.51.100.4")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Actor.ID != e.person.ID || pr.Actor.Token == nil || !pr.Actor.Token.Permissions[authz.ProjectLand] {
		t.Fatalf("principal: %+v", pr.Actor)
	}
	// El token puede lo que su titular y su alcance: Ana es contribuidora en el privado y lectora-base en el interno.
	if !e.az.Can(ctx, pr.Actor, authz.ProjectLand, authz.ProjectRes(e.priv)) {
		t.Error("entra cambios en el privado")
	}
	if e.az.Can(ctx, pr.Actor, authz.ProjectApprove, authz.ProjectRes(e.priv)) {
		t.Error("no aprueba: no lo declaró")
	}
	// Último uso.
	list, err := e.tok.List(ctx, e.caller(e.person), e.person)
	if err != nil || len(list) != 1 || !list[0].LastUsedAt.Valid {
		t.Fatalf("el uso queda anotado: %v %v", list, err)
	}
	// Mal formados o inventados: no válido sin más detalle.
	for _, bad := range []string{"", "jh_pat_", "jh_pat_" + strings.Repeat("a", 40), "otra_cosa", raw + "x", strings.ToUpper(raw)} {
		if _, err := e.tok.Authenticate(ctx, bad, ""); err != tokens.ErrInvalidToken {
			t.Errorf("%q debería ser inválido: %v", bad, err)
		}
	}
	// Revocar.
	kind(t, e.tok.Revoke(ctx, e.caller(e.other), tok.ID), accounts.KindNotFound, "otro no revoca")
	if err := e.tok.Revoke(ctx, e.caller(e.person), tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tok.Authenticate(ctx, raw, ""); err != tokens.ErrInvalidToken {
		t.Fatal("un token revocado no entra")
	}
	kind(t, e.tok.Revoke(ctx, e.caller(e.person), tok.ID), accounts.KindNotFound, "doble revocación")
}

func TestValidaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.caller(e.person)
	base := tokens.CreateInput{Owner: e.person, Name: "x", Permissions: []authz.Action{authz.ProjectRead}}
	mut := func(f func(*tokens.CreateInput)) tokens.CreateInput { in := base; f(&in); return in }
	cases := []struct {
		name string
		in   tokens.CreateInput
		k    accounts.Kind
	}{
		{"sin nombre", mut(func(i *tokens.CreateInput) { i.Name = " " }), accounts.KindInvalid},
		{"sin permisos", mut(func(i *tokens.CreateInput) { i.Permissions = nil }), accounts.KindInvalid},
		{"permiso de administración", mut(func(i *tokens.CreateInput) { i.Permissions = []authz.Action{authz.ProjectAccess} }), accounts.KindInvalid},
		{"permiso de tokens", mut(func(i *tokens.CreateInput) { i.Permissions = []authz.Action{authz.TokenManage} }), accounts.KindInvalid},
		{"más de 90 días", mut(func(i *tokens.CreateInput) { i.TTL = 91 * 24 * time.Hour }), accounts.KindInvalid},
		{"menos de una hora", mut(func(i *tokens.CreateInput) { i.TTL = time.Minute }), accounts.KindInvalid},
		{"proyecto al que no accede", mut(func(i *tokens.CreateInput) { i.ProjectIDs = []uuid.UUID{uuid.New()} }), accounts.KindInvalid},
		{"cuenta ajena", mut(func(i *tokens.CreateInput) { i.Owner = e.other }), accounts.KindForbidden},
	}
	for _, tc := range cases {
		_, _, err := e.tok.Create(ctx, c, tc.in)
		kind(t, err, tc.k, tc.name)
	}
	// Un proyecto privado al que Beto no accede no se puede poner en su token.
	_, _, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: e.other, Name: "x", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{e.priv.ID}})
	kind(t, err, accounts.KindInvalid, "proyecto ajeno")
}

func TestAlcancePorProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	raw, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.person, Name: "solo-cerrado", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{e.priv.ID}})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.tok.Authenticate(ctx, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	vis, err := e.az.VisibleProjects(ctx, pr.Actor)
	if err != nil || len(vis) != 1 || vis[0].ID != e.priv.ID {
		t.Fatalf("el token ve solo su proyecto: %v %v", vis, err)
	}
}

func TestRotarConGracia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.caller(e.person)
	raw, old, err := e.tok.Create(ctx, c, tokens.CreateInput{Owner: e.person, Name: "rotar", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment}})
	if err != nil {
		t.Fatal(err)
	}
	raw2, fresh, err := e.tok.Rotate(ctx, c, old.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if raw2 == raw || fresh.RotatedFrom == nil || *fresh.RotatedFrom != old.ID || len(fresh.Permissions) != 2 {
		t.Fatalf("el nuevo hereda alcance y enlaza al viejo: %+v", fresh)
	}
	// Durante la gracia el viejo sigue valiendo, pero vence pronto.
	if _, err := e.tok.Authenticate(ctx, raw, ""); err != nil {
		t.Fatalf("el viejo vale durante la gracia: %v", err)
	}
	cur, _ := e.q.GetToken(ctx, old.ID)
	if time.Until(cur.ExpiresAt.Time) > 61*time.Minute {
		t.Fatalf("el viejo vence en la gracia: %v", time.Until(cur.ExpiresAt.Time))
	}
	if _, err := e.tok.Authenticate(ctx, raw2, ""); err != nil {
		t.Fatal(err)
	}
}

// Rotar conserva la duración del token: ni uno corto pasa a durar 30 días ni se alarga rotando varias veces.
func TestRotarConservaLaDuracion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.caller(e.person)
	for _, ttl := range []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, tokens.MaxTTL} {
		_, first, err := e.tok.Create(ctx, c, tokens.CreateInput{Owner: e.person, Name: "rotar", Permissions: []authz.Action{authz.ProjectRead}, TTL: ttl})
		if err != nil {
			t.Fatal(err)
		}
		life := func(tk store.ApiToken) time.Duration { return tk.ExpiresAt.Time.Sub(tk.CreatedAt.Time) }
		check := func(what string, tk store.ApiToken) {
			t.Helper()
			// El margen es solo por la distancia entre el reloj de la base (created_at) y el del servicio.
			if d := life(tk) - ttl; d < -time.Minute || d > 10*time.Second {
				t.Fatalf("%s de un token de %v: dura %v", what, ttl, life(tk))
			}
		}
		cur := first
		for range 3 {
			if _, cur, err = e.tok.Rotate(ctx, c, cur.ID, time.Hour); err != nil {
				t.Fatal(err)
			}
			check("el rotado", cur)
		}
		// El ya reemplazado vence en la gracia: rotarlo otra vez no le devuelve ni le suma vida.
		_, again, err := e.tok.Rotate(ctx, c, first.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if life(again) > ttl+10*time.Second {
			t.Fatalf("rotar el reemplazado alarga: %v > %v", life(again), ttl)
		}
	}
}

func TestTokensDeAgente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	kind2 := func(err error, k accounts.Kind, what string) { kind(t, err, k, what) }
	// Solo el responsable crea tokens del agente; un token no puede crear tokens.
	_, _, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: e.agent, Name: "x", Permissions: []authz.Action{authz.ProjectRead}})
	kind2(err, accounts.KindForbidden, "otra persona")
	_, _, err = e.tok.Create(ctx, e.caller(e.agent), tokens.CreateInput{Owner: e.agent, Name: "x", Permissions: []authz.Action{authz.ProjectRead}})
	kind2(err, accounts.KindForbidden, "el propio agente")
	raw, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.agent, Name: "claude", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, tokens.PrefixAgent) {
		t.Fatalf("prefijo de agente: %q", raw)
	}
	pr, err := e.tok.Authenticate(ctx, raw, "")
	if err != nil || pr.Actor.Kind != "agent" {
		t.Fatalf("el principal es el agente: %+v %v", pr.Actor, err)
	}
	// Con el token del agente no se crean tokens ni agentes (acciones de personas).
	_, _, err = e.tok.Create(ctx, accounts.Caller{Actor: pr.Actor}, tokens.CreateInput{Owner: e.agent, Name: "otro", Permissions: []authz.Action{authz.ProjectRead}})
	kind2(err, accounts.KindForbidden, "token que crea tokens")
	// Desactivar al agente revoca sus tokens.
	if err := e.acc.SetAgentDisabled(ctx, e.caller(e.person), e.agent, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tok.Authenticate(ctx, raw, ""); err != tokens.ErrInvalidToken {
		t.Fatalf("agente desactivado: %v", err)
	}
}

func TestCuentaDesactivadaNoAutentica(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	raw, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.person, Name: "x", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: e.person.ID, DisabledAt: nowTS()}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tok.Authenticate(ctx, raw, ""); err != tokens.ErrInvalidToken {
		t.Fatalf("cuenta desactivada: %v", err)
	}
}

func nowTS() pgtype.Timestamptz { return pgtype.Timestamptz{Time: time.Now(), Valid: true} }

// Ataque: Ana guarda el jh_agt_ de su agente y la desactivan; el token no autentica (ni, por tanto, se cambia por un JWT).
func TestTokenOlvidadoDeAgenteNoAutentica(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &e.agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	raw, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.agent, Name: "olvidado", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.tok.Authenticate(ctx, raw, "203.0.113.9"); err != nil {
		t.Fatalf("antes debe valer: %v", err)
	}
	// Solo la marca de desactivada: nada se revoca. La comprobación central basta.
	if err := e.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: e.person.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tok.Authenticate(ctx, raw, "203.0.113.9"); !errors.Is(err, tokens.ErrInvalidToken) {
		t.Fatalf("el token del agente de una cuenta desactivada autentica: %v", err)
	}
}

// Si el token viejo no se puede acortar, la rotación no deja nada: ni token nuevo ni su línea de auditoría.
func TestRotarEsTodoONada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.caller(e.person)
	_, old, err := e.tok.Create(ctx, c, tokens.CreateInput{Owner: e.person, Name: "rotar", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE FUNCTION no_acortar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`,
		`CREATE TRIGGER no_acortar BEFORE UPDATE OF expires_at ON api_tokens FOR EACH ROW EXECUTE FUNCTION no_acortar()`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if raw, _, err := e.tok.Rotate(ctx, c, old.ID, time.Hour); err == nil || raw != "" {
		t.Fatalf("la rotación debía fallar entera: %q %v", raw, err)
	}
	var tokensLeft, lines int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM api_tokens), (SELECT count(*) FROM audit_events WHERE action = $1)`,
		audit.TokenRotated).Scan(&tokensLeft, &lines); err != nil {
		t.Fatal(err)
	}
	if tokensLeft != 1 || lines != 0 {
		t.Fatalf("quedaron %d tokens y %d líneas de rotación", tokensLeft, lines)
	}
}
