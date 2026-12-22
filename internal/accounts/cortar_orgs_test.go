package accounts_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/oauthsrv"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Ataque: el dueño de una organización suma a alguien y lo saca para dejarlo sin lo que tiene en otra.

// dosOrgs es v en acme (proyecto a) y en otra (proyecto b).
type dosOrgs struct {
	*env
	otra    store.Organization
	a, b    store.Project
	v       store.User
	az      *authz.Authorizer
	tok     *tokens.Service
	app     store.OauthApp
	expires pgtype.Timestamptz
}

func newDosOrgs(t *testing.T) *dosOrgs {
	t.Helper()
	ctx := context.Background()
	e := newEnv(t)
	d := &dosOrgs{env: e, v: e.outsider, a: e.proj, az: authz.New(e.q), expires: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}
	d.otra = e.otraOrg(t)
	var err error
	if d.b, err = e.svc.CreateProject(ctx, e.alta(e.admin), d.otra, "api", "API", "", "api", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	d.sumar(t, e.org)
	d.sumar(t, d.otra)
	d.tok = tokens.New(e.pool, d.az)
	d.tok.OAuth = oauthsrv.New(e.pool, d.az, "https://hub.example.com")
	if d.app, err = e.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jh_app_dos", Name: "Tablero", OwnerUserID: &e.admin.ID,
		RedirectUris: []string{"https://app.ejemplo.test/v"}, Scopes: []string{"project.read"}, CreatedBy: &e.admin.ID}); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *dosOrgs) sumar(t *testing.T, org store.Organization) {
	t.Helper()
	ctx := context.Background()
	if err := d.svc.AddMember(ctx, d.caller(d.admin), org, d.v.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	p := d.a
	if org.ID != p.OrgID {
		p = d.b
	}
	if err := d.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &d.v.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
}

func (d *dosOrgs) sacar(t *testing.T, org store.Organization) {
	t.Helper()
	if err := d.svc.RemoveMember(context.Background(), d.caller(d.admin), org, d.v.ID); err != nil {
		t.Fatal(err)
	}
}

// pat guarda un token de la cuenta; sin proyectos, vale en todo lo de ella.
func (d *dosOrgs) pat(t *testing.T, owner store.User, name string, projects ...store.Project) string {
	t.Helper()
	var ids []uuid.UUID
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	prefix := tokens.PrefixPerson
	if owner.Kind == "agent" {
		prefix = tokens.PrefixAgent
	}
	raw := prefix + name
	if _, err := d.q.CreateToken(context.Background(), store.CreateTokenParams{UserID: owner.ID, Name: name, Prefix: prefix, TokenHash: secret.Hash(raw),
		Permissions: []string{"project.read"}, ProjectIds: ids, CreatedBy: &d.v.ID, ExpiresAt: d.expires}); err != nil {
		t.Fatal(err)
	}
	return raw
}

// oauth autoriza la aplicación con ese alcance y devuelve la autorización y su token de acceso.
func (d *dosOrgs) oauth(t *testing.T, name string, orgs []store.Organization, projects []store.Project) (uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	in := store.CreateOAuthGrantParams{AppID: d.app.ID, UserID: d.v.ID, Scopes: []string{"project.read"}}
	for _, o := range orgs {
		in.OrgIds = append(in.OrgIds, o.ID)
	}
	for _, p := range projects {
		in.ProjectIds = append(in.ProjectIds, p.ID)
	}
	g, err := d.q.CreateOAuthGrant(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	raw := oauthsrv.PrefixAccess + name
	if _, err := d.q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: g.ID, Kind: "access", TokenHash: secret.Hash(raw), Scopes: in.Scopes,
		ExpiresAt: d.expires}); err != nil {
		t.Fatal(err)
	}
	return g.ID, raw
}

// reach dice en qué proyectos puede leer el token hoy; «muerto» si ni siquiera autentica.
func (d *dosOrgs) reach(t *testing.T, raw string) string {
	t.Helper()
	ctx := context.Background()
	p, err := d.tok.Authenticate(ctx, raw, "198.51.100.4")
	if err != nil {
		return "muerto"
	}
	var in []string
	for _, pr := range []store.Project{d.a, d.b} {
		if d.az.Can(ctx, p.Actor, authz.ProjectRead, authz.ProjectRes(pr)) {
			in = append(in, pr.Slug)
		}
	}
	return strings.Join(in, "+")
}

func (d *dosOrgs) want(t *testing.T, when string, want map[string]string) {
	t.Helper()
	for raw, w := range want {
		if got := d.reach(t, raw); got != w {
			t.Errorf("%s: %s llega a %q, quería %q", when, raw, got, w)
		}
	}
	// Una lista vacía significa «todo»: nada vivo puede haber quedado con sus listas vaciadas.
	for _, q := range []string{
		"SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND cardinality(project_ids) = 0",
		"SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL AND (cardinality(org_ids) = 0 OR cardinality(project_ids) = 0)",
	} {
		if n := d.count(t, q); n != 0 {
			t.Errorf("%s: %d filas vivas con una lista vacía (%s)", when, n, q)
		}
	}
}

func TestSacarRecortaLosTokensSinTocarLaOtraOrganizacion(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	both, onlyA, onlyB, all := d.pat(t, d.v, "ambos", d.a, d.b), d.pat(t, d.v, "solo-a", d.a), d.pat(t, d.v, "solo-b", d.b), d.pat(t, d.v, "todo")
	d.want(t, "antes", map[string]string{both: "web+api", onlyA: "web", onlyB: "api", all: "web+api"})

	d.sacar(t, d.org)
	d.want(t, "tras sacarla de acme", map[string]string{both: "api", onlyA: "muerto", onlyB: "api", all: "api"})
	row, err := d.q.GetTokenByHash(ctx, secret.Hash(both))
	if err != nil || !slices.Equal(row.ProjectIds, []uuid.UUID{d.b.ID}) {
		t.Errorf("el token de dos organizaciones debía quedar solo con el de la otra: %v %v", row.ProjectIds, err)
	}

	d.sumar(t, d.org)
	d.want(t, "tras volver a sumarla", map[string]string{both: "api", onlyA: "muerto", onlyB: "api", all: "web+api"})

	// Ataque: sacarla después de la otra deja la lista sin nada; tiene que morir, no pasar a valer en todo.
	d.sacar(t, d.otra)
	d.want(t, "tras sacarla también de la otra", map[string]string{both: "muerto", onlyA: "muerto", onlyB: "muerto", all: "web"})
}

func TestSacarRecortaLasAutorizacionesSinTocarLaOtraOrganizacion(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	A, B := []store.Organization{d.org}, []store.Organization{d.otra}
	cases := []struct {
		name            string
		orgs            []store.Organization
		projects        []store.Project
		before, after   string
		orgIDs, project []uuid.UUID // lo que queda guardado
	}{
		{"dos-orgs", []store.Organization{d.org, d.otra}, nil, "web+api", "api", []uuid.UUID{d.otra.ID}, nil},
		{"dos-proyectos", nil, []store.Project{d.a, d.b}, "web+api", "api", nil, []uuid.UUID{d.b.ID}},
		{"org-a-y-proyecto-b", A, []store.Project{d.b}, "web+api", "api", nil, []uuid.UUID{d.b.ID}},
		{"org-b-y-proyecto-a", B, []store.Project{d.a}, "web+api", "api", []uuid.UUID{d.otra.ID}, nil},
		{"solo-a", A, []store.Project{d.a}, "web", "muerto", nil, nil},
		{"todo", nil, nil, "web+api", "api", nil, nil},
	}
	ids, raws := map[string]uuid.UUID{}, map[string]string{}
	before, after := map[string]string{}, map[string]string{}
	for _, c := range cases {
		ids[c.name], raws[c.name] = d.oauth(t, c.name, c.orgs, c.projects)
		before[raws[c.name]], after[raws[c.name]] = c.before, c.after
	}
	d.want(t, "antes", before)

	d.sacar(t, d.org)
	d.want(t, "tras sacarla de acme", after)
	for _, c := range cases {
		g, err := d.q.GetOAuthGrant(ctx, ids[c.name])
		if err != nil {
			t.Fatal(err)
		}
		if c.after == "muerto" {
			if !g.RevokedAt.Valid {
				t.Errorf("%s: debía quedar revocada", c.name)
			}
			continue
		}
		if g.RevokedAt.Valid || !slices.Equal(g.OrgIds, c.orgIDs) || !slices.Equal(g.ProjectIds, c.project) {
			t.Errorf("%s: revocada=%v orgs=%v proyectos=%v", c.name, g.RevokedAt.Valid, g.OrgIds, g.ProjectIds)
		}
	}

	d.sumar(t, d.org)
	after[raws["todo"]] = "web+api" // nunca nombró nada: vale según lo que la cuenta pueda hoy
	d.want(t, "tras volver a sumarla", after)

	d.sacar(t, d.otra)
	d.want(t, "tras sacarla de la otra", map[string]string{raws["dos-orgs"]: "muerto", raws["dos-proyectos"]: "muerto",
		raws["org-a-y-proyecto-b"]: "muerto", raws["org-b-y-proyecto-a"]: "muerto", raws["solo-a"]: "muerto", raws["todo"]: "web"})
}

func TestSacarDeDosOrganizacionesALaVezNoDejaListasVacias(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	for i := range 8 {
		suf := string(rune('a' + i))
		pat := d.pat(t, d.v, "pat-"+suf, d.a, d.b)
		_, oat := d.oauth(t, "oat-"+suf, []store.Organization{d.org, d.otra}, nil)
		var wg sync.WaitGroup
		for _, org := range []store.Organization{d.org, d.otra} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := d.svc.RemoveMember(ctx, d.caller(d.admin), org, d.v.ID); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		d.want(t, "a la vez", map[string]string{pat: "muerto", oat: "muerto"})
		d.sumar(t, d.org)
		d.sumar(t, d.otra)
		d.want(t, "de vuelta", map[string]string{pat: "muerto", oat: "muerto"})
	}
}

func TestSacarRecortaTambienAgentesMaquinasYCodigos(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mine, err := d.svc.CreateAgent(ctx, d.caller(d.v), accounts.AgentInput{Handle: "bot-mio"})
	must(err)
	for _, pr := range []struct {
		org store.Organization
		p   store.Project
	}{{d.org, d.a}, {d.otra, d.b}} {
		must(d.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: pr.org.ID, ProjectID: pr.p.ID, UserID: &mine.ID, Role: "contributor"}))
	}
	agent := d.pat(t, mine, "del-agente", d.a, d.b)

	jig, err := d.q.GetOAuthAppByClientID(ctx, "jig")
	must(err)
	machine := func(name string, projects ...uuid.UUID) uuid.UUID {
		g, err := d.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: jig.ID, UserID: d.v.ID, Scopes: []string{"project.read"},
			ProjectIds: projects, Jkt: name, ApprovedBy: &d.v.ID, Machine: name})
		must(err)
		return g.ID
	}
	both, onlyA := machine("dos", d.a.ID, d.b.ID), machine("una", d.a.ID)

	code := func(user store.User, name string, orgs, projects []uuid.UUID) []byte {
		h := secret.Hash(name)
		_, err := d.q.CreateOAuthCode(ctx, store.CreateOAuthCodeParams{CodeHash: h, AppID: d.app.ID, UserID: user.ID, Scopes: []string{"project.read"},
			OrgIds: orgs, ProjectIds: projects, RedirectUri: "https://app.ejemplo.test/v", CodeChallenge: "x", ExpiresAt: d.expires})
		must(err)
		return h
	}
	gone := [][]byte{code(d.v, "por-org", []uuid.UUID{d.org.ID, d.otra.ID}, nil), code(d.v, "por-proyecto", nil, []uuid.UUID{d.a.ID})}
	stays := []([]byte){code(d.v, "de-b", []uuid.UUID{d.otra.ID}, nil), code(d.maint, "de-otra-persona", []uuid.UUID{d.org.ID}, nil)}

	theirs := d.pat(t, d.maint, "ajeno", d.a) // el de quien se queda no se toca

	d.sacar(t, d.org)
	d.want(t, "tras sacarla", map[string]string{agent: "api", theirs: "web"})
	g, err := d.q.GetOAuthGrant(ctx, both)
	must(err)
	if g.RevokedAt.Valid || !slices.Equal(g.ProjectIds, []uuid.UUID{d.b.ID}) {
		t.Errorf("la máquina de dos organizaciones: revocada=%v proyectos=%v", g.RevokedAt.Valid, g.ProjectIds)
	}
	g, err = d.q.GetOAuthGrant(ctx, onlyA)
	must(err)
	if !g.RevokedAt.Valid {
		t.Error("la máquina que solo valía allí sigue viva")
	}
	codes := func(h []byte) int {
		var n int
		must(d.pool.QueryRow(ctx, "SELECT count(*) FROM oauth_codes WHERE code_hash = $1", h).Scan(&n))
		return n
	}
	for i, h := range gone {
		if codes(h) != 0 {
			t.Errorf("el código %d que nombra acme sigue canjeable", i)
		}
	}
	for i, h := range stays {
		if codes(h) != 1 {
			t.Errorf("se borró el código %d, que no era de cortar", i)
		}
	}
	d.sumar(t, d.org)
	d.want(t, "tras volver", map[string]string{agent: "api", theirs: "web"})
}

// El aviso: lo recibe la persona, una vez, con lo que perdió, y la auditoría de la organización no se entera de lo de fuera.
func TestSacarAvisaALaPersona(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	d.pat(t, d.v, "ci-compartido", d.a, d.b)
	d.pat(t, d.v, "ci-de-acme", d.a)
	d.oauth(t, "oat", []store.Organization{d.org, d.otra}, nil)
	d.sacar(t, d.org)

	hub := notify.New(d.q, notify.OrgDirectory{Q: d.q}, nil)
	if _, err := hub.PublishSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	var title, body string
	if err := d.pool.QueryRow(ctx, `SELECT e.title, e.body FROM events e JOIN audit_events a ON e.dedupe_key = 'seguridad:' || a.id::text
		WHERE a.action = 'account.access.cut' AND a.resource_id = $1 AND a.org_id IS NULL AND a.actor_id IS NULL AND a.ip = ''`,
		d.v.Handle).Scan(&title, &body); err != nil {
		t.Fatalf("sin aviso: %v", err)
	}
	if title != "Perdiste el acceso a una organización" {
		t.Errorf("título %q", title)
	}
	for _, s := range []string{"Tokens revocados: «ci-de-acme».", "Tokens que siguen sin sus proyectos: «ci-compartido».",
		"Autorizaciones que siguen sin esa organización: 1.", "Organización: " + d.org.Slug + ".", "lo público lo sigues viendo"} {
		if !strings.Contains(body, s) {
			t.Errorf("al aviso le falta %q: %s", s, body)
		}
	}
	if n := d.count(t, "SELECT count(*) FROM audit_events WHERE org_id IS NOT NULL AND (detail::text LIKE '%ci-compartido%' OR detail ? 'tokens_recortados')"); n != 0 {
		t.Error("la auditoría de la organización cuenta lo que la persona tiene fuera")
	}
	// Ni siquiera cuántas cosas siguen vivas en otra parte: revocado y recortado cuentan juntos.
	if n := d.count(t, `SELECT count(*) FROM audit_events WHERE org_id = $1 AND detail->>'tokens_cortados' = '2' AND detail->>'autorizaciones_cortadas' = '1'
		AND NOT detail ? 'tokens_revocados'`, d.org.ID); n != 1 {
		t.Errorf("la auditoría de la organización: %d líneas con lo cortado", n)
	}
}

func TestSalirSolaSinNadaGuardadoNoAvisa(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	avisos := func() int { return d.count(t, "SELECT count(*) FROM audit_events WHERE action = 'account.access.cut'") }
	if err := d.svc.RemoveMember(ctx, d.caller(d.v), d.org, d.v.ID); err != nil {
		t.Fatal(err)
	}
	if n := avisos(); n != 0 {
		t.Fatalf("salir sin nada guardado dejó %d avisos", n)
	}
	d.pat(t, d.v, "ci", d.b)
	if err := d.svc.RemoveMember(ctx, d.caller(d.v), d.otra, d.v.ID); err != nil {
		t.Fatal(err)
	}
	if n := avisos(); n != 1 {
		t.Fatalf("salir perdiendo un token: %d avisos", n)
	}
}

// La baja por el directorio (SCIM) recorta igual, avisa una vez y repetirla no avisa otra vez.
func TestScimBajaRecortaYAvisaUnaVez(t *testing.T) {
	d := newDosOrgs(t)
	ctx := context.Background()
	email := "v@acme.test"
	if err := d.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: d.v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	p, _, _ := d.scimPrincipal(t, d.org, d.owner)
	both := d.pat(t, d.v, "ambos", d.a, d.b)
	for range 2 {
		if err := d.svc.ScimDeactivateUser(ctx, p, d.v.ID); err != nil {
			t.Fatal(err)
		}
	}
	d.want(t, "tras la baja", map[string]string{both: "api"})
	if n := d.count(t, "SELECT count(*) FROM audit_events WHERE action = 'account.access.cut'"); n != 1 {
		t.Errorf("%d avisos, quería 1", n)
	}
}

// Sumar a alguien y sacarlo sin que pierda nada no le manda nada: si no, el nombre de una organización ajena llegaba a su
// correo como aviso de seguridad y le gastaba el cupo del día.
func TestSumarYSacarSinPerderNadaNoAvisa(t *testing.T) {
	d := newDosOrgs(t)
	d.sacar(t, d.org)
	d.sumar(t, d.org)
	d.sacar(t, d.org)
	if n := d.count(t, "SELECT count(*) FROM audit_events WHERE action = 'account.access.cut'"); n != 0 {
		t.Errorf("%d avisos sin haber perdido nada", n)
	}
}

// La base no deja una credencial viva con la lista vaciada.
func TestNingunaCredencialVivaConLaListaVacia(t *testing.T) {
	d := newDosOrgs(t)
	d.pat(t, d.v, "ci", d.a)
	d.oauth(t, "oat", []store.Organization{d.org}, nil)
	for _, q := range []string{"UPDATE api_tokens SET project_ids = '{}'", "UPDATE oauth_grants SET org_ids = '{}'", "UPDATE oauth_grants SET project_ids = '{}'"} {
		if _, err := d.pool.Exec(context.Background(), q); err == nil {
			t.Errorf("la base lo admitió: %s", q)
		}
	}
}
