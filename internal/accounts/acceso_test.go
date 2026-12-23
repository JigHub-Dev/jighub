package accounts_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Ataque: expulsar a alguien a la vez que esa persona se da acceso, o que otra se lo da. Ninguna de las dos órdenes puede
// dejarle nada.

const (
	carreras = 200
	tandas   = 2
)

// expulsable es v como dueña de la organización, con su agente personal y un equipo.
type expulsable struct {
	*env
	v, bot store.User
	team   store.Team
	tok    *tokens.Service
}

func newExpulsable(t *testing.T) *expulsable {
	t.Helper()
	ctx := context.Background()
	x := &expulsable{env: newEnv(t)}
	x.v = x.outsider
	var err error
	if x.bot, err = x.svc.CreateAgent(ctx, x.caller(x.v), accounts.AgentInput{Handle: "bot-de-v"}); err != nil {
		t.Fatal(err)
	}
	if x.team, err = x.svc.CreateTeam(ctx, x.caller(x.owner), x.org, "equipo", "Equipo", ""); err != nil {
		t.Fatal(err)
	}
	if err := x.q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: x.org.ID, ProjectID: x.proj.ID, TeamID: &x.team.ID, Role: "maintainer", CreatedBy: &x.owner.ID}); err != nil {
		t.Fatal(err)
	}
	x.tok = tokens.New(x.pool, authz.New(x.q))
	return x
}

// entra deja a v otra vez dentro, como dueña.
func (x *expulsable) entra(t *testing.T) {
	t.Helper()
	if err := x.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: x.org.ID, UserID: x.v.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
}

// restos es lo que v (o su agente) conserva en la organización.
func (x *expulsable) restos(t *testing.T) string {
	t.Helper()
	cuentas := []struct{ name, sql string }{
		{"miembro", "SELECT count(*) FROM org_members WHERE org_id = $1 AND user_id = ANY($2)"},
		{"equipo", "SELECT count(*) FROM team_members WHERE org_id = $1 AND user_id = ANY($2)"},
		{"rol", "SELECT count(*) FROM project_roles WHERE org_id = $1 AND user_id = ANY($2)"},
		{"invitación", "SELECT count(*) FROM org_invitations WHERE org_id = $1 AND created_by = ANY($2) AND used_at IS NULL AND revoked_at IS NULL"},
		{"token SCIM", "SELECT count(*) FROM scim_tokens WHERE org_id = $1 AND created_by = ANY($2) AND revoked_at IS NULL"},
		{"token largo", `SELECT count(*) FROM api_tokens k WHERE k.revoked_at IS NULL AND k.user_id = ANY($2)
			AND k.project_ids && (SELECT coalesce(array_agg(id), '{}'::uuid[]) FROM projects WHERE org_id = $1)`},
		{"código de autorización", `SELECT count(*) FROM oauth_codes c WHERE c.used_at IS NULL AND c.user_id = ANY($2)
			AND ($1 = ANY(c.org_ids) OR c.project_ids && (SELECT coalesce(array_agg(id), '{}'::uuid[]) FROM projects WHERE org_id = $1))`},
	}
	// En una sola consulta: se llama tras cada carrera.
	n := make([]int, len(cuentas))
	sql, dest := make([]string, len(cuentas)), make([]any, len(cuentas))
	for i, c := range cuentas {
		sql[i], dest[i] = "("+c.sql+")", &n[i]
	}
	if err := x.pool.QueryRow(context.Background(), "SELECT "+strings.Join(sql, ", "), x.org.ID, []uuid.UUID{x.v.ID, x.bot.ID}).Scan(dest...); err != nil {
		t.Fatal(err)
	}
	out := ""
	for i, c := range cuentas {
		if n[i] != 0 {
			out += fmt.Sprintf(" %s=%d", c.name, n[i])
		}
	}
	return out
}

// Lo que v intenta darse mientras la sacan. Cada uno puede salir bien (llegó antes y la expulsión lo quita) o negarse.
func (x *expulsable) paraSi() []struct {
	name string
	do   func(ctx context.Context, i int) error
} {
	return []struct {
		name string
		do   func(ctx context.Context, i int) error
	}{
		{"rol de proyecto a sí misma", func(ctx context.Context, _ int) error {
			return x.svc.SetProjectUserRole(ctx, x.caller(x.v), x.proj, x.v.Handle, authz.RoleMaintainer)
		}},
		{"rol de proyecto a su agente", func(ctx context.Context, _ int) error {
			return x.svc.SetProjectUserRole(ctx, x.caller(x.v), x.proj, x.bot.Handle, authz.RoleContributor)
		}},
		{"meterse en un equipo", func(ctx context.Context, _ int) error {
			return x.svc.AddTeamMember(ctx, x.caller(x.v), x.org, x.team.ID, x.v.Handle)
		}},
		{"invitación", func(ctx context.Context, _ int) error {
			_, _, err := x.svc.CreateInvitation(ctx, x.caller(x.v), x.org, authz.RoleMaintainer, "")
			return err
		}},
		{"token SCIM", func(ctx context.Context, i int) error {
			_, _, err := x.svc.CreateScimToken(ctx, x.caller(x.v), x.org, "s"+strconv.Itoa(i), 0, "")
			return err
		}},
		{"token largo de un proyecto", func(ctx context.Context, i int) error {
			_, _, err := x.tok.Create(ctx, x.caller(x.v), tokens.CreateInput{Owner: x.v, Name: "t" + strconv.Itoa(i), Permissions: []authz.Action{authz.ProjectRead},
				ProjectIDs: []uuid.UUID{x.proj.ID}})
			return err
		}},
	}
}

func TestExpulsarMientrasSeDaAccesoNoDejaNada(t *testing.T) {
	ctx := context.Background()
	// Cada caso reparte sus carreras en tandas a la vez, cada una con su base: las mismas carreras en menos rato.
	for k, c := range (&expulsable{}).paraSi() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for n := range tandas {
				t.Run("tanda "+strconv.Itoa(n+1), func(t *testing.T) {
					t.Parallel()
					x := newExpulsable(t)
					c := x.paraSi()[k]
					won := 0
					for i := range carreras / tandas {
						x.entra(t)
						var wg sync.WaitGroup
						var out, in error
						start := make(chan struct{})
						wg.Add(2)
						go func() {
							defer wg.Done()
							<-start
							out = x.svc.RemoveMember(ctx, x.caller(x.owner), x.org, x.v.ID)
						}()
						go func() {
							defer wg.Done()
							<-start
							in = c.do(ctx, i)
						}()
						close(start)
						wg.Wait()
						if out != nil {
							t.Fatalf("carrera %d: la expulsión falló: %v", i, out)
						}
						if in == nil {
							won++
						} else if accounts.KindOf(in) == 0 {
							t.Fatalf("carrera %d: error interno al dar: %v", i, in)
						}
						if left := x.restos(t); left != "" {
							t.Fatalf("carrera %d (dar: %v): quedó%s", i, in, left)
						}
					}
					t.Logf("dar llegó antes en %d de %d", won, carreras/tandas)
				})
			}
		})
	}
}

// juntas lanza las dos cosas con el cerrojo de la organización tomado por la prueba, y lo suelta cuando las dos ya comprobaron
// lo suyo y esperan (o terminaron): es el peor cruce, sin depender de la suerte.
func (x *expulsable) juntas(t *testing.T, first, second func() error) (error, error) {
	t.Helper()
	ctx := context.Background()
	hold, err := x.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(ctx)
	if _, err := hold.Exec(ctx, "SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE", x.org.ID); err != nil {
		t.Fatal(err)
	}
	var errs [2]error
	var done [2]chan struct{}
	for i, f := range []func() error{first, second} {
		done[i] = make(chan struct{})
		go func() {
			defer close(done[i])
			errs[i] = f()
		}()
		// Esperar a que esta quede detrás del cerrojo antes de lanzar la otra: así el orden de la cola es el de lanzamiento.
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Microsecond) {
			var waiting int
			if _, err := hold.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
				t.Fatal(err)
			}
			// Solo las que esperan la organización de esta prueba: la base es de todas y otras también toman este cerrojo.
			if err := hold.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity a WHERE a.datname = current_database() AND a.wait_event_type = 'Lock'
				AND a.query LIKE '-- name: LockOrgsForAccess %'
				AND EXISTS (SELECT FROM pg_locks l WHERE l.pid = a.pid AND l.locktype = 'tuple' AND l.relation = 'organizations'::regclass)`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			finished := false
			select {
			case <-done[i]:
				finished = true
			default:
			}
			if waiting > i || finished {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("la operación %d ni esperó el cerrojo ni terminó", i)
			}
		}
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	<-done[0]
	<-done[1]
	return errs[0], errs[1]
}

// Lo que otra dueña le da a v.
func (x *expulsable) paraOtra() []struct {
	name string
	do   func() error
} {
	ctx := context.Background()
	other := func() accounts.Caller { return x.caller(x.owner) }
	return []struct {
		name string
		do   func() error
	}{
		{"rol de proyecto", func() error { return x.svc.SetProjectUserRole(ctx, other(), x.proj, x.v.Handle, authz.RoleMaintainer) }},
		{"rol de proyecto a su agente", func() error {
			return x.svc.SetProjectUserRole(ctx, other(), x.proj, x.bot.Handle, authz.RoleContributor)
		}},
		{"equipo", func() error { return x.svc.AddTeamMember(ctx, other(), x.org, x.team.ID, x.v.Handle) }},
		{"rol en la organización", func() error { return x.svc.SetMemberRole(ctx, other(), x.org, x.v.ID, authz.RoleMaintainer) }},
	}
}

// Otra dueña le da algo a v mientras la sacan: las dos comprobaron que v era miembro antes de que la expulsión estuviera.
func TestExpulsarMientrasOtraLeDaAccesoNoDejaNada(t *testing.T) {
	ctx := context.Background()
	for k, c := range (&expulsable{}).paraOtra() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for n := range tandas {
				t.Run("tanda "+strconv.Itoa(n+1), func(t *testing.T) {
					t.Parallel()
					x := newExpulsable(t)
					c := x.paraOtra()[k]
					for i := range carreras / tandas {
						x.entra(t)
						expel := func() error { return x.svc.RemoveMember(ctx, x.caller(x.owner), x.org, x.v.ID) }
						var out, in error
						if i%2 == 0 { // la expulsión toma antes el cerrojo
							out, in = x.juntas(t, expel, c.do)
							if in == nil {
								t.Fatalf("carrera %d: se le dio acceso después de sacarla", i)
							}
						} else {
							in, out = x.juntas(t, c.do, expel)
							if in != nil {
								t.Fatalf("carrera %d: dar llegó antes y falló: %v", i, in)
							}
						}
						if out != nil {
							t.Fatalf("carrera %d: la expulsión falló: %v", i, out)
						}
						if left := x.restos(t); left != "" {
							t.Fatalf("carrera %d (dar: %v): quedó%s", i, in, left)
						}
					}
				})
			}
		})
	}
}

// Quien actúa se comprueba otra vez con el cerrojo: la sacaron entre la comprobación y el alta.
func TestQuienSacanMientrasActuaNoSumaANadie(t *testing.T) {
	x := newExpulsable(t)
	ctx := context.Background()
	alt := x.newUser(t, "la-otra-cuenta")
	for name, do := range map[string]func() error{
		"sumar su otra cuenta": func() error { return x.svc.AddMember(ctx, x.caller(x.v), x.org, alt.Handle, authz.RoleMaintainer) },
		"agente de la organización": func() error {
			_, err := x.svc.CreateAgent(ctx, x.caller(x.v), accounts.AgentInput{Handle: "bot-de-casa", Org: &x.org})
			return err
		},
		"proyecto": func() error {
			return x.svc.SetProjectUserRole(ctx, x.caller(x.v), x.proj, alt.Handle, authz.RoleMaintainer)
		},
	} {
		t.Run(name, func(t *testing.T) {
			x.entra(t)
			out, in := x.juntas(t, func() error { return x.svc.RemoveMember(ctx, x.caller(x.owner), x.org, x.v.ID) }, do)
			if out != nil {
				t.Fatal(out)
			}
			if accounts.KindOf(in) != accounts.KindForbidden {
				t.Errorf("quien ya no está pudo actuar: %v", in)
			}
		})
	}
	if n := x.count(t, "SELECT count(*) FROM org_members WHERE org_id = $1 AND user_id = $2", x.org.ID, alt.ID); n != 0 {
		t.Error("su otra cuenta quedó dentro")
	}
	if n := x.count(t, "SELECT count(*) FROM project_roles WHERE user_id = $1", alt.ID); n != 0 {
		t.Error("su otra cuenta quedó con un rol")
	}
}

// Cada cosa que alguien puede darse, o que puede dar su credencial, con la expulsión ya por delante en la cola del cerrojo: la
// comprobación de antes dijo que sí, la de dentro tiene que decir que no. Las carreras libres casi nunca pisan esta ventana.
func TestLoQueLlegaDetrasDeLaExpulsionSeNiega(t *testing.T) {
	x := newExpulsable(t)
	ctx := context.Background()
	var scimRaw string
	var long store.ApiToken
	const redirect = "https://app.ejemplo.test/v"
	app, err := x.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jh_app_tarde", Name: "Tablero", OwnerUserID: &x.admin.ID,
		RedirectUris: []string{redirect}, Scopes: []string{"project.read"}, CreatedBy: &x.admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	consent := oauthsrv.New(x.pool, authz.New(x.q), "https://hub.example.com")
	cases := []struct {
		name    string
		prepare func() error
		do      func() error
	}{
		{"invitación", nil, func() error {
			_, _, err := x.svc.CreateInvitation(ctx, x.caller(x.v), x.org, authz.RoleMaintainer, "")
			return err
		}},
		{"token SCIM", nil, func() error {
			_, _, err := x.svc.CreateScimToken(ctx, x.caller(x.v), x.org, "tarde", 0, "")
			return err
		}},
		{"token largo", nil, func() error {
			_, _, err := x.tok.Create(ctx, x.caller(x.v), tokens.CreateInput{Owner: x.v, Name: "tarde", Permissions: []authz.Action{authz.ProjectRead},
				ProjectIDs: []uuid.UUID{x.proj.ID}})
			return err
		}},
		{"consentir una aplicación", nil, func() error {
			req, failed := consent.ParseAuthRequest(ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect,
				Scope: "project.read", State: "estado-1", CodeChallenge: strings.Repeat("a", 43), CodeChallengeMethod: "S256"})
			if failed != nil {
				t.Errorf("ParseAuthRequest: %v", failed)
				return nil
			}
			_, err := consent.Approve(ctx, x.caller(x.v), *req, oauthsrv.Selection{ProjectIDs: []uuid.UUID{x.proj.ID}})
			return err
		}},
		{"rotar un token largo", func() (err error) {
			_, long, err = x.tok.Create(ctx, x.caller(x.v), tokens.CreateInput{Owner: x.v, Name: "viejo", Permissions: []authz.Action{authz.ProjectRead},
				ProjectIDs: []uuid.UUID{x.proj.ID}})
			return err
		}, func() error {
			_, _, err := x.tok.Rotate(ctx, x.caller(x.v), long.ID, 0)
			return err
		}},
		{"SCIM con el token que ella creó", func() (err error) {
			scimRaw, _, err = x.svc.CreateScimToken(ctx, x.caller(x.v), x.org, "suyo", 0, authz.RoleMaintainer)
			return err
		}, func() error {
			p, err := x.svc.ScimAuthenticate(ctx, x.org.Slug, scimRaw, "203.0.113.9")
			if err != nil {
				return err
			}
			_, err = x.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("colado")})
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x.entra(t)
			if c.prepare != nil {
				if err := c.prepare(); err != nil {
					t.Fatal(err)
				}
			}
			out, in := x.juntas(t, func() error { return x.svc.RemoveMember(ctx, x.caller(x.owner), x.org, x.v.ID) }, c.do)
			if out != nil {
				t.Fatal(out)
			}
			if in == nil {
				t.Error("llegó detrás de la expulsión y se concedió")
			}
			if left := x.restos(t); left != "" {
				t.Errorf("quedó%s (dar: %v)", left, in)
			}
		})
	}
}

// Con el cerrojo tomado, dar y quitar no piden una segunda conexión.
func TestDarYQuitarAccesoConUnaSolaConexion(t *testing.T) {
	x := newExpulsable(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pc := x.pool.Config()
	pc.MaxConns, pc.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	az := authz.New(store.New(db.Joined{Pool: one}))
	svc, tok := accounts.New(one, az), tokens.New(one, az)
	step := func(what string, err error) {
		t.Helper()
		if err != nil || one.Stat().CanceledAcquireCount() > 0 {
			t.Fatalf("%s: %v (esperas vencidas: %d)", what, err, one.Stat().CanceledAcquireCount())
		}
	}
	x.entra(t)
	me := x.caller(x.owner)
	step("rol de proyecto", svc.SetProjectUserRole(ctx, me, x.proj, x.v.Handle, authz.RoleMaintainer))
	step("equipo", svc.AddTeamMember(ctx, me, x.org, x.team.ID, x.v.Handle))
	_, _, err = svc.CreateInvitation(ctx, me, x.org, authz.RoleContributor, "")
	step("invitación", err)
	_, _, err = svc.CreateScimToken(ctx, me, x.org, "uno", 0, "")
	step("token SCIM", err)
	_, _, err = tok.Create(ctx, x.caller(x.v), tokens.CreateInput{Owner: x.v, Name: "u", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{x.proj.ID}})
	step("token largo", err)
	step("cambio de rol", svc.SetMemberRole(ctx, me, x.org, x.v.ID, authz.RoleMaintainer))
	step("expulsión", svc.RemoveMember(ctx, me, x.org, x.v.ID))
	step("sumar", svc.AddMember(ctx, me, x.org, x.v.Handle, authz.RoleContributor))
}
