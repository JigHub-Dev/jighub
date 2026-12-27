package tokens_test

// Ataques a «jh jig»: lo que un agente canjea no vale más de lo que puede, y lo firmado se corta al bloquear la cuenta, al parar
// o cerrar el agente y al revocar una credencial. Quitar un permiso suelto se comprueba en el canje siguiente: jig solo corta la
// cuenta entera.

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/cortejigd"
	"jighub/internal/dbtest"
	"jighub/internal/parada"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type corteVisto struct {
	sub   string
	antes int64
}

// jigdFalso apunta los cortes que se le piden y sabe fallar.
type jigdFalso struct {
	mu         sync.Mutex
	caido      error // nada contesta
	falloCorte error // contesta a la sonda y falla el corte de verdad
	sinOrden   error // no conoce token_revoke
	cortes     []corteVisto
}

func (j *jigdFalso) Call(_ context.Context, op string, args map[string]any, _ any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.caido != nil {
		return j.caido
	}
	if op != "token_revoke" {
		return nil
	}
	if j.sinOrden != nil {
		return j.sinOrden
	}
	sub, _ := args["sub"].(string)
	antes, _ := args["before"].(int64)
	if sub == "jighub-sonda" {
		return nil
	}
	if j.falloCorte != nil {
		return j.falloCorte
	}
	j.cortes = append(j.cortes, corteVisto{sub, antes})
	return nil
}

func (j *jigdFalso) pon(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
}

// cortado dice si jigd rechazaría ese token: algún corte de su cuenta es posterior a su iat.
func (j *jigdFalso) cortado(c tokens.Claims) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, x := range j.cortes {
		if x.sub == c.Sub && c.Iat < x.antes {
			return true
		}
	}
	return false
}

func (j *jigdFalso) nombrado(sub string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, x := range j.cortes {
		if x.sub == sub {
			return true
		}
	}
	return false
}

type ataqueJig struct {
	*xenv
	jigd   *jigdFalso
	cortes *cortejigd.Cortes
}

// nuevoAtaqueJig: el agente de Ana, con rol en los dos proyectos, y el registro de lo firmado puesto.
func nuevoAtaqueJig(t *testing.T) *ataqueJig {
	t.Helper()
	x := newXEnv(t)
	j := &jigdFalso{}
	a := &ataqueJig{xenv: x, jigd: j, cortes: &cortejigd.Cortes{DB: x.pool, JigD: j}}
	x.ex.Emitidos = a.cortes
	x.ex.Frenos = []tokens.Freno{parada.Freno(x.q)}
	for _, p := range []store.Project{x.pub, x.priv} {
		if err := x.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: p.ID, UserID: &x.agent.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	a.pasar(t)
	j.pon(func() { j.cortes = nil })
	return a
}

func (a *ataqueJig) sql(t *testing.T, q string, args ...any) {
	t.Helper()
	tag, err := a.pool.Exec(rls.Maintenance(context.Background(), "prueba"), q, args...)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() == 0 {
		t.Fatalf("no tocó ninguna fila: %s", q)
	}
}

func (a *ataqueJig) cuenta(t *testing.T, q string, args ...any) (n int) {
	t.Helper()
	if err := a.pool.QueryRow(rls.Maintenance(context.Background(), "prueba"), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (a *ataqueJig) pasar(t *testing.T) {
	t.Helper()
	if err := a.cortes.Pasar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (a *ataqueJig) delAgente(t *testing.T, perms ...authz.Action) string {
	t.Helper()
	if len(perms) == 0 {
		perms = []authz.Action{authz.ProjectRead, authz.ProjectLand}
	}
	return a.pat(t, a.agent, a.person, perms)
}

func (a *ataqueJig) canje(t *testing.T, raw string) (tokens.ExchangeResponse, tokens.Claims) {
	t.Helper()
	resp, oe := a.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	return resp, a.verify(t, resp.AccessToken)
}

func (a *ataqueJig) pide(raw, alcance string) (tokens.ExchangeResponse, *tokens.OAuthError) {
	return a.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = alcance })
}

func (a *ataqueJig) niega(t *testing.T, raw, alcance, codigo string) {
	t.Helper()
	resp, oe := a.pide(raw, alcance)
	if oe == nil || oe.Code != codigo {
		t.Errorf("%q: se esperaba %s y salió %q %v", alcance, codigo, resp.Scope, oe)
	} else if resp.AccessToken != "" {
		t.Errorf("%q: la negativa trae un token", alcance)
	}
}

func TestAgenteBloqueadoNoCanjeaYSeLeCortaLoFirmado(t *testing.T) {
	ctx := context.Background()
	casos := []struct {
		nombre  string
		bloquea func(t *testing.T, a *ataqueJig)
		codigo  string // del canje siguiente; "": solo se mira el corte; "-": que no traiga ningún proyecto
	}{
		{"en pausa", func(t *testing.T, a *ataqueJig) {
			if err := a.acc.PauseAgent(ctx, a.caller(a.person), a.agent, "prueba"); err != nil {
				t.Fatal(err)
			}
		}, "invalid_grant"},
		{"desactivado", func(t *testing.T, a *ataqueJig) {
			if err := a.acc.SetAgentDisabled(ctx, a.caller(a.person), a.agent, true); err != nil {
				t.Fatal(err)
			}
		}, "invalid_grant"},
		{"en cuarentena, por SQL", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `UPDATE users SET quarantined_at = now() WHERE id = $1`, a.agent.ID)
		}, "invalid_grant"},
		{"suspendido", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `INSERT INTO account_suspensions (user_id, reason, hidden) VALUES ($1, 'prueba', '{}')`, a.agent.ID)
		}, ""},
		{"responsable desactivado", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, a.person.ID)
		}, "invalid_grant"},
		{"responsable en cuarentena", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `UPDATE users SET quarantined_at = now() WHERE id = $1`, a.person.ID)
		}, "-"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := nuevoAtaqueJig(t)
			raw := a.delAgente(t)
			_, antes := a.canje(t, raw)
			c.bloquea(t, a)
			a.pasar(t)
			if !a.jigd.cortado(antes) {
				t.Fatalf("lo firmado sigue valiendo: %v", a.jigd.cortes)
			}
			switch c.codigo {
			case "":
			case "-":
				if resp, oe := a.exchange(raw, nil); oe == nil && strings.Contains(resp.Scope, "project:") {
					t.Fatalf("sigue con proyectos: %q", resp.Scope)
				}
			default:
				a.niega(t, raw, "", c.codigo)
			}
		})
	}
}

func TestAgenteParadoNoEntraYSeLeCorta(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	_, antes := a.canje(t, raw)
	if _, err := a.acc.HaltAgent(context.Background(), a.caller(a.person), a.agent, "prueba"); err != nil {
		t.Fatal(err)
	}
	a.pasar(t)
	if !a.jigd.cortado(antes) {
		t.Fatalf("lo firmado sigue valiendo: %v", a.jigd.cortes)
	}
	a.niega(t, raw, "project:cerrado:land", "invalid_scope")
	if resp, oe := a.exchange(raw, nil); oe == nil && strings.Contains(resp.Scope, ":land") {
		t.Fatalf("parado y con land: %q", resp.Scope)
	}
}

// registroConTrampa hace algo cuando el alcance ya está calculado y falta apuntar lo firmado.
type registroConTrampa struct {
	tokens.Registro
	antes func()
}

func (r registroConTrampa) Anotar(ctx context.Context, foto, sub, jti, alcances string, vence time.Time) ([]string, error) {
	r.antes()
	return r.Registro.Anotar(ctx, foto, sub, jti, alcances, vence)
}

// El corte se manda antes de que el token salga siquiera: su iat es anterior a mirar nada, así que también lo alcanza.
func TestPausaConElCanjeAMediasDejaElTokenCortado(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	a.ex.Emitidos = registroConTrampa{Registro: a.cortes, antes: func() {
		if err := a.acc.PauseAgent(context.Background(), a.caller(a.person), a.agent, "prueba"); err != nil {
			t.Fatal(err)
		}
		a.pasar(t)
	}}
	_, c := a.canje(t, raw)
	if !a.jigd.cortado(c) {
		t.Fatalf("salió un token que el corte no alcanza: iat %d, %v", c.Iat, a.jigd.cortes)
	}
}

func TestTokenRevocadoVencidoRotadoOBorradoSeCorta(t *testing.T) {
	ctx := context.Background()
	casos := map[string]func(t *testing.T, a *ataqueJig, raw string){
		"revocado": func(t *testing.T, a *ataqueJig, _ string) {
			list, err := a.tok.List(ctx, a.caller(a.person), a.agent)
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			if err := a.tok.Revoke(ctx, a.caller(a.person), list[0].ID); err != nil {
				t.Fatal(err)
			}
		},
		"rotado por su dueño": func(t *testing.T, a *ataqueJig, raw string) {
			pr, err := a.tok.Authenticate(ctx, raw, "198.51.100.8")
			if err != nil {
				t.Fatal(err)
			}
			nuevo, _, err := a.tok.RotateOwn(ctx, accounts.Caller{Actor: pr.Actor, IP: "198.51.100.8"})
			if err != nil {
				t.Fatal(err)
			}
			if _, oe := a.exchange(nuevo, nil); oe != nil {
				t.Fatalf("el nuevo no canjea: %v", oe)
			}
		},
		"vencido ya": func(t *testing.T, a *ataqueJig, _ string) {
			a.sql(t, `UPDATE api_tokens SET expires_at = now() WHERE user_id = $1`, a.agent.ID)
		},
		"borrado por SQL": func(t *testing.T, a *ataqueJig, _ string) {
			a.sql(t, `DELETE FROM api_tokens WHERE user_id = $1`, a.agent.ID)
		},
	}
	for nombre, quita := range casos {
		t.Run(nombre, func(t *testing.T) {
			a := nuevoAtaqueJig(t)
			raw := a.delAgente(t)
			_, antes := a.canje(t, raw)
			quita(t, a, raw)
			a.niega(t, raw, "", "invalid_grant")
			a.pasar(t)
			if !a.jigd.cortado(antes) {
				t.Fatalf("lo firmado sigue valiendo: %v", a.jigd.cortes)
			}
		})
	}
}

func TestRevocacionDeshechaNoCorta(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	a.canje(t, raw)
	ctx := rls.Maintenance(context.Background(), "prueba")
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if tag, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`, a.agent.ID); err != nil || tag.RowsAffected() != 1 {
		t.Fatal(tag, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	a.pasar(t)
	if a.jigd.nombrado(a.agent.Handle) {
		t.Fatalf("se cortó por un cambio que no entró: %v", a.jigd.cortes)
	}
	a.canje(t, raw)
}

func TestConJigdCaidoElPermisoSeQuitaIgualYElCorteEspera(t *testing.T) {
	ctx := context.Background()
	for _, nombre := range []string{"nada contesta", "solo falla el corte"} {
		t.Run(nombre, func(t *testing.T) {
			a := nuevoAtaqueJig(t)
			raw := a.delAgente(t)
			_, antes := a.canje(t, raw)
			caida := errors.New("conexión rechazada")
			a.jigd.pon(func() {
				if nombre == "nada contesta" {
					a.jigd.caido = caida
				} else {
					a.jigd.falloCorte = caida
				}
			})
			a.sql(t, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`, a.agent.ID)
			a.niega(t, raw, "", "invalid_grant")
			if err := a.cortes.Pasar(ctx); err == nil {
				t.Fatal("con jigd caído la pasada no puede darse por hecha")
			}
			if a.cuenta(t, `SELECT count(*) FROM jigd_cortes WHERE hecho IS NULL`) == 0 {
				t.Fatal("el corte no quedó en cola")
			}
			a.jigd.pon(func() { a.jigd.caido, a.jigd.falloCorte = nil, nil })
			// Otro proceso, sin el «no» recordado.
			if err := (&cortejigd.Cortes{DB: a.pool, JigD: a.jigd}).Pasar(ctx); err != nil {
				t.Fatal(err)
			}
			if !a.jigd.cortado(antes) {
				t.Fatalf("al volver no se cortó: %v", a.jigd.cortes)
			}
		})
	}
}

func TestJigdSinTokenRevokeDejaJhJigApagado(t *testing.T) {
	ctx := context.Background()
	var ninguno *cortejigd.Cortes
	if ninguno.Puede(ctx) || (&cortejigd.Cortes{}).Puede(ctx) {
		t.Fatal("sin jigd no se puede encender")
	}
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	a.canje(t, raw)
	a.jigd.pon(func() { a.jigd.sinOrden = errors.New("jig no conoce «token_revoke»") })
	viejo := &cortejigd.Cortes{DB: a.pool, JigD: a.jigd}
	if viejo.Puede(ctx) {
		t.Fatal("se enciende con un jigd que no corta")
	}
	a.sql(t, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`, a.agent.ID)
	a.niega(t, raw, "", "invalid_grant")
	if err := viejo.Pasar(ctx); err == nil {
		t.Fatal("la pasada no puede darse por hecha")
	}
	// Pasados los 10 minutos lo firmado ya venció: el apunte se tira.
	a.sql(t, `UPDATE jigd_cortes SET creado = now() - interval '11 minutes'`)
	if err := viejo.Pasar(ctx); err != nil {
		t.Fatal(err)
	}
	if err := viejo.Limpiar(ctx); err != nil {
		t.Fatal(err)
	}
	if n := a.cuenta(t, `SELECT count(*) FROM jigd_cortes`); n != 0 {
		t.Fatalf("quedan %d apuntes vencidos", n)
	}
}

func TestCorteConfirmadoTardeEntraEnLaPasadaSiguiente(t *testing.T) {
	a := nuevoAtaqueJig(t)
	_, mio := a.canje(t, a.delAgente(t))
	deBeto := a.pat(t, a.other, a.other, []authz.Action{authz.ProjectRead})
	_, beto := a.canje(t, deBeto)
	ctx := rls.Maintenance(context.Background(), "prueba")
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Apunta primero (id menor) y confirma después.
	if _, err := tx.Exec(ctx, `UPDATE users SET paused_at = now() WHERE id = $1`, a.agent.ID); err != nil {
		t.Fatal(err)
	}
	a.sql(t, `INSERT INTO account_suspensions (user_id, reason, hidden) VALUES ($1, 'prueba', '{}')`, a.other.ID)
	a.pasar(t)
	if !a.jigd.cortado(beto) || a.jigd.nombrado(a.agent.Handle) {
		t.Fatalf("primera pasada: %v", a.jigd.cortes)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a.pasar(t)
	if !a.jigd.cortado(mio) {
		t.Fatalf("el confirmado tarde se perdió: %v", a.jigd.cortes)
	}
}

func TestAgenteNoSacaDelCanjeMasQueLeerYEntrar(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose, authz.ProjectComment)
	resp, _ := a.canje(t, raw)
	for _, s := range strings.Fields(resp.Scope) {
		if !strings.HasPrefix(s, "project:") || !strings.HasSuffix(s, ":read") && !strings.HasSuffix(s, ":land") {
			t.Errorf("de más: %q", s)
		}
	}
	for _, s := range []string{"project:cerrado:trunk", "project:cerrado:trunk_close", "project:cerrado:admin", "project:cerrado:approve", "project:cerrado:reject",
		"project:cerrado:create", "project:cerrado:run", "project:cerrado:verify_now", "project:cerrado:jobs", "project:cerrado:note", "all:tokens", "all:admin", "all:create", "all:trunk",
		"all:approve", "all:runners"} {
		a.niega(t, raw, s, "invalid_scope")
		a.niega(t, raw, "project:cerrado:read "+s, "invalid_scope")
	}
}

func TestAgenteSinPermisoEnElProyecto(t *testing.T) {
	a := nuevoAtaqueJig(t)
	soloLee := a.delAgente(t, authz.ProjectRead)
	a.niega(t, soloLee, "project:cerrado:land", "invalid_scope")
	limitado := a.pat(t, a.agent, a.person, []authz.Action{authz.ProjectRead}, a.pub)
	a.niega(t, limitado, "project:cerrado:read", "invalid_scope")

	raw := a.delAgente(t)
	a.sql(t, `DELETE FROM project_roles WHERE user_id = $1 AND project_id = $2`, a.agent.ID, a.priv.ID)
	a.niega(t, raw, "project:cerrado:read", "invalid_scope")
	a.niega(t, raw, "project:cerrado:land", "invalid_scope")
	if resp, _ := a.canje(t, raw); strings.Contains(resp.Scope, "cerrado") {
		t.Fatalf("sin rol y con el proyecto: %q", resp.Scope)
	}
}

func TestElResponsablePierdeElAccesoYElAgenteTambien(t *testing.T) {
	casos := []struct {
		nombre string
		quita  func(t *testing.T, a *ataqueJig)
		fuera  []string
		queda  string
	}{
		{"sin rol en el privado", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `DELETE FROM project_roles WHERE user_id = $1 AND project_id = $2`, a.person.ID, a.priv.ID)
		}, []string{"project:cerrado:read", "project:cerrado:land"}, "project:abierto:read"},
		{"rebajado a lector", func(t *testing.T, a *ataqueJig) {
			a.sql(t, `UPDATE project_roles SET role = 'reader' WHERE user_id = $1 AND project_id = $2`, a.person.ID, a.priv.ID)
		}, []string{"project:cerrado:land"}, "project:cerrado:read"},
		{"fuera de la organización", func(t *testing.T, a *ataqueJig) {
			// Puede que no quede ninguno suyo que borrar: se va con la pertenencia.
			if _, err := a.pool.Exec(rls.Maintenance(context.Background(), "prueba"), `DELETE FROM project_roles WHERE user_id = $1`, a.person.ID); err != nil {
				t.Fatal(err)
			}
			a.sql(t, `DELETE FROM org_members WHERE user_id = $1`, a.person.ID)
		}, []string{"project:cerrado:read", "project:cerrado:land", "project:abierto:read", "project:abierto:land"}, ""},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := nuevoAtaqueJig(t)
			raw := a.delAgente(t)
			a.canje(t, raw)
			c.quita(t, a)
			for _, s := range c.fuera {
				a.niega(t, raw, s, "invalid_scope")
			}
			if c.queda != "" {
				if _, oe := a.pide(raw, c.queda); oe != nil {
					t.Errorf("%s debía quedar: %v", c.queda, oe)
				}
			}
		})
	}
}

func TestProyectoDeOtraOrganizacionOCerrado(t *testing.T) {
	ctx := context.Background()
	t.Run("de otra organización, igual que si no existiera", func(t *testing.T) {
		a := nuevoAtaqueJig(t)
		otra, err := a.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.q.CreateProject(ctx, store.CreateProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"}); err != nil {
			t.Fatal(err)
		}
		raw := a.delAgente(t)
		for _, op := range []string{"read", "land"} {
			_, ajeno := a.pide(raw, "project:ajeno:"+op)
			_, nada := a.pide(raw, "project:inexistente:"+op)
			if ajeno == nil || nada == nil || ajeno.Code != "invalid_scope" || nada.Code != ajeno.Code ||
				strings.ReplaceAll(ajeno.Desc, "ajeno", "X") != strings.ReplaceAll(nada.Desc, "inexistente", "X") {
				t.Errorf("%s: se distingue si existe: %v / %v", op, ajeno, nada)
			}
		}
	})
	casos := []struct {
		nombre, sql string
		fuera       []string
	}{
		{"retirado", `UPDATE projects SET quarantined_at = now() WHERE id = $1`, []string{"project:cerrado:read", "project:cerrado:land"}},
		{"archivado", `UPDATE projects SET archived_at = now() WHERE id = $1`, []string{"project:cerrado:land"}},
		{"borrado", `DELETE FROM projects WHERE id = $1`, []string{"project:cerrado:read", "project:cerrado:land"}},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := nuevoAtaqueJig(t)
			raw := a.delAgente(t)
			a.canje(t, raw)
			a.sql(t, c.sql, a.priv.ID)
			for _, s := range c.fuera {
				a.niega(t, raw, s, "invalid_scope")
			}
			if _, oe := a.pide(raw, "project:abierto:read"); oe != nil {
				t.Errorf("el otro proyecto no se toca: %v", oe)
			}
		})
	}
}

// Alternar la visibilidad o retirar un proyecto propio no le corta nada a quien no lo llevaba, y lo que no quita acceso no apunta.
func TestCerrarUnProyectoNoCortaAQuienNoLoLlevaba(t *testing.T) {
	a := nuevoAtaqueJig(t)
	_, beto := a.canje(t, a.pat(t, a.other, a.other, []authz.Action{authz.ProjectRead, authz.ProjectLand}))
	a.canje(t, a.delAgente(t))
	a.sql(t, `UPDATE projects SET name = 'Otro nombre' WHERE id = $1`, a.priv.ID)
	if n := a.cuenta(t, `SELECT count(*) FROM jigd_cortes WHERE hecho IS NULL`); n != 0 {
		t.Fatalf("cambiar el nombre apuntó %d cortes", n)
	}
	for range 10 {
		a.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, a.priv.ID)
		a.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, a.priv.ID)
		a.pasar(t)
	}
	a.sql(t, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, a.priv.ID)
	a.pasar(t)
	if a.jigd.cortado(beto) {
		t.Fatalf("se cortó a quien no llevaba el proyecto: %v", a.jigd.cortes)
	}
}

func TestCadaCanjeYCadaNegativaQuedanANombreDelAgente(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	_, c := a.canje(t, raw)
	if a.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'token.exchanged' AND actor_id = $1 AND resource_id = $2`, a.agent.ID, c.Jti) != 1 {
		t.Fatal("el canje no quedó con actor y jti")
	}
	if a.cuenta(t, `SELECT count(*) FROM jigd_emitidos WHERE sub = $1 AND jti = $2`, c.Sub, c.Jti) != 1 {
		t.Fatal("lo firmado no quedó apuntado")
	}
	negadas := func() int {
		return a.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'token.rejected' AND actor_id = $1`, a.agent.ID)
	}
	a.niega(t, raw, "all:admin", "invalid_scope")
	if negadas() != 1 {
		t.Fatalf("negativa por alcance: %d", negadas())
	}
	a.sql(t, `UPDATE users SET paused_at = now() WHERE id = $1`, a.agent.ID)
	a.niega(t, raw, "", "invalid_grant")
	if negadas() != 2 {
		t.Fatalf("negativa por pausa: %d", negadas())
	}
}

type registroRoto struct {
	foto, anotar error
}

func (r registroRoto) Foto(context.Context) (string, error) { return "", r.foto }

func (r registroRoto) Anotar(context.Context, string, string, string, string, time.Time) ([]string, error) {
	return nil, r.anotar
}

// Lo que no quedara apuntado no se podría cortar: no se entrega.
func TestSinApunteNoHayToken(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	roto := errors.New("la base no contesta")
	for _, r := range []registroRoto{{foto: roto}, {anotar: roto}} {
		a.ex.Emitidos = r
		a.niega(t, raw, "", "server_error")
	}
	// Quien firma sin haber tomado la foto, tampoco.
	a.ex.Emitidos = a.cortes
	if tok, _, err := a.ex.AccountToken(context.Background(), a.agent, a.person.ID, "jig", aud, "huella", []string{"project:cerrado:read"}); err == nil || tok != "" {
		t.Fatalf("firmó sin foto: %v", err)
	}
}

func TestJigLoginYRunnerQuedanApuntados(t *testing.T) {
	a := nuevoAtaqueJig(t)
	ctx, err := a.ex.Antes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, sesion, err := a.ex.AccountToken(ctx, a.agent, a.person.ID, "jig", aud, "huella", []string{"project:cerrado:read"})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := a.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: a.org.ID, OwnerUserID: a.person.ID, Name: "mini", Jkt: "otra", PublicJwk: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	_, maquina, err := a.ex.RunnerToken(ctx, runner, "jig-runner", aud, []string{"project:cerrado:run"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []tokens.Claims{sesion, maquina} {
		if a.cuenta(t, `SELECT count(*) FROM jigd_emitidos WHERE sub = $1 AND jti = $2 AND 'cerrado' = ANY (proyectos)`, c.Sub, c.Jti) != 1 {
			t.Errorf("%s: sin apuntar", c.Sub)
		}
	}
	a.sql(t, `UPDATE users SET paused_at = now() WHERE id = $1`, a.agent.ID)
	a.pasar(t)
	if !a.jigd.cortado(sesion) {
		t.Fatalf("la sesión de jig sigue valiendo: %v", a.jigd.cortes)
	}
}

func TestTokenRobadoNoSirveDesdeOtraMaquina(t *testing.T) {
	a := nuevoAtaqueJig(t)
	a.ex.RequireDPoP = true
	raw := a.delAgente(t)
	a.niega(t, raw, "", "invalid_dpop_proof")

	mia, suya := newProofKey("Ed25519"), newProofKey("Ed25519")
	prueba := mia.proof()
	con := func(p string) (tokens.ExchangeResponse, *tokens.OAuthError) {
		return a.exchange(raw, func(r *tokens.ExchangeRequest) { r.DPoP = p })
	}
	resp, oe := con(prueba)
	if oe != nil {
		t.Fatal(oe)
	}
	if _, oe := con(prueba); oe == nil || oe.Code != "invalid_dpop_proof" {
		t.Errorf("la prueba repetida valió: %v", oe)
	}
	ajena := newProofKey("Ed25519")
	ajena.htu = "https://otro.example.com/oauth/token"
	if _, oe := con(ajena.proof()); oe == nil || oe.Code != "invalid_dpop_proof" {
		t.Errorf("una prueba para otro servidor valió: %v", oe)
	}
	jwks := a.keys.JWKS(context.Background())
	if _, err := tokens.Verify(resp.AccessToken, jwks, tokens.VerifyOptions{Issuer: issuer, Audience: aud, JKT: suya.jkt()}); err == nil {
		t.Error("el token vale con otra clave")
	}

	// Presentado a jighub con la prueba de cada máquina.
	const htu = issuer + "/api/v1/user"
	suma := sha256.Sum256([]byte(resp.AccessToken))
	ath := b64.EncodeToString(suma[:])
	presenta := func(k *proofKey) error {
		p := newProofKey("Ed25519")
		p.ed, p.jwk, p.htu, p.htm = k.ed, k.jwk, htu, http.MethodGet
		p.mod = func(_, c map[string]any) { c["ath"] = ath }
		_, err := a.ex.MachineAccess(context.Background(), resp.AccessToken, p.proof(), http.MethodGet, htu)
		return err
	}
	if err := presenta(suya); !errors.Is(err, tokens.ErrInvalidToken) {
		t.Errorf("desde otra máquina: %v", err)
	}
	if err := presenta(mia); err != nil {
		t.Errorf("desde la suya: %v", err)
	}
}

func TestCanjeConElTopeSuperadoContesta429(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	a.ex.Allow = func(string) (string, time.Duration, bool) { return "demasiados canjes", 30 * time.Second, false }
	form := url.Values{"grant_type": {tokens.GrantTokenExchange}, "subject_token": {raw}, "audience": {aud}}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.ex.HandleToken(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || strings.Contains(rec.Body.String(), "access_token") {
		t.Fatalf("%d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if a.cuenta(t, `SELECT count(*) FROM jigd_emitidos WHERE sub = $1`, a.agent.Handle) != 0 {
		t.Fatal("se firmó pasado el tope")
	}
}

// El agente de una organización responde ante quien emitió su token, aprobó su sesión o creó su política: bloqueada esa
// cuenta, cae lo firmado. Y borrar o apagar la política es revocar la credencial.
func TestAgenteDeOrganizacionCaeConQuienLoRespalda(t *testing.T) {
	ctx := context.Background()
	preparar := func(t *testing.T) (*ataqueJig, store.User) {
		a := nuevoAtaqueJig(t)
		bot, err := a.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &a.org.ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: a.other.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
		for _, id := range []uuid.UUID{bot.ID, a.other.ID} {
			if err := a.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: a.org.ID, ProjectID: a.priv.ID, UserID: &id, Role: "contributor"}); err != nil {
				t.Fatal(err)
			}
		}
		a.pasar(t)
		a.jigd.pon(func() { a.jigd.cortes = nil })
		return a, bot
	}
	sesionDe := func(t *testing.T, a *ataqueJig, bot store.User) tokens.Claims {
		t.Helper()
		con, err := a.ex.Antes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, c, err := a.ex.AccountToken(con, bot, a.other.ID, "jig", aud, "huella", []string{"project:cerrado:read"})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	desactivar := func(t *testing.T, a *ataqueJig) {
		a.sql(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, a.other.ID)
		a.pasar(t)
	}
	const politica = `INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, 'ci', 'https://ci.example.com', 'jighub', '{"sub":"x"}', $2, ARRAY['project.read'], $3)`

	t.Run("quien emitió su token", func(t *testing.T) {
		a, bot := preparar(t)
		raw := a.pat(t, bot, a.other, []authz.Action{authz.ProjectRead}, a.priv)
		_, c := a.canje(t, raw)
		desactivar(t, a)
		if !a.jigd.cortado(c) {
			t.Fatalf("sigue valiendo: %v", a.jigd.cortes)
		}
		a.niega(t, raw, "", "invalid_grant")
	})
	t.Run("quien aprobó su sesión de jig", func(t *testing.T) {
		a, bot := preparar(t)
		app, err := a.q.GetOAuthAppByClientID(ctx, "jig")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: app.ID, UserID: bot.ID, Scopes: []string{"project.read"},
			Jkt: "huella", ApprovedBy: &a.other.ID, Machine: "portátil"}); err != nil {
			t.Fatal(err)
		}
		c := sesionDe(t, a, bot)
		desactivar(t, a)
		if !a.jigd.cortado(c) {
			t.Fatalf("sigue valiendo: %v", a.jigd.cortes)
		}
	})
	t.Run("quien creó su política de CI", func(t *testing.T) {
		a, bot := preparar(t)
		a.sql(t, politica, a.org.ID, bot.ID, a.other.ID)
		c := sesionDe(t, a, bot)
		desactivar(t, a)
		if !a.jigd.cortado(c) {
			t.Fatalf("sigue valiendo: %v", a.jigd.cortes)
		}
	})
	for nombre, quita := range map[string]string{
		"política de CI borrada": `DELETE FROM trust_policies WHERE agent_id = $1`,
		"política de CI apagada": `UPDATE trust_policies SET enabled = false WHERE agent_id = $1`,
	} {
		t.Run(nombre, func(t *testing.T) {
			a, bot := preparar(t)
			a.sql(t, politica, a.org.ID, bot.ID, a.other.ID)
			c := sesionDe(t, a, bot)
			a.sql(t, quita, bot.ID)
			a.pasar(t)
			if !a.jigd.cortado(c) {
				t.Fatalf("sigue valiendo: %v", a.jigd.cortes)
			}
		})
	}
	t.Run("quien no lo respalda no lo arrastra", func(t *testing.T) {
		a, bot := preparar(t)
		c := sesionDe(t, a, bot)
		a.sql(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, a.person.ID)
		a.pasar(t)
		if a.jigd.cortado(c) {
			t.Fatalf("cayó sin tener que ver: %v", a.jigd.cortes)
		}
	})
}

// Como en la nube: el proyecto se retira con el alcance ya calculado. El apunte lo ve aunque haya seguridad por filas.
func TestProyectoRetiradoAMitadDelCanjeConSeguridadPorFilas(t *testing.T) {
	a := nuevoAtaqueJig(t)
	raw := a.delAgente(t)
	app := dbtest.CloudPool(t, a.pool)
	q := store.New(app)
	az := authz.New(q)
	ex := tokens.NewExchanger(tokens.New(app, az), a.keys, az, q, issuer, []string{aud})
	var una sync.Once
	ex.Emitidos = registroConTrampa{Registro: &cortejigd.Cortes{DB: app, JigD: a.jigd}, antes: func() {
		una.Do(func() { a.sql(t, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, a.priv.ID) })
	}}
	resp, oe := ex.Exchange(rls.Maintenance(context.Background(), "prueba: /oauth/token"), tokens.ExchangeRequest{
		GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: aud, IP: "198.51.100.8"})
	if oe != nil {
		t.Fatal(oe)
	}
	if strings.Contains(resp.Scope, "cerrado") || !strings.Contains(resp.Scope, "project:abierto:read") {
		t.Fatalf("alcance: %q", resp.Scope)
	}
}
