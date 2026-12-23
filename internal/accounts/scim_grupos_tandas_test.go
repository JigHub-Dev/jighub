package accounts_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/candado"
	"jighub/internal/store"
)

// miembros suma n personas a la organización.
func (e *env) miembros(t *testing.T, n int) []uuid.UUID {
	t.Helper()
	ctx := context.Background()
	// De una vez: una a una son dos viajes por persona.
	rows, err := e.pool.Query(ctx, `WITH u AS (INSERT INTO users (handle, display_name)
		SELECT h, h FROM (SELECT 'persona-' || lpad(g::text, 4, '0') h FROM generate_series(0, $1::int - 1) g) x RETURNING id),
		m AS (INSERT INTO org_members (org_id, user_id, role, added_by_admin) SELECT $2, id, $3, true FROM u)
		SELECT id FROM u`, n, e.org.ID, string(authz.RoleReader))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(ids) != n {
		t.Fatalf("miembros: %d %v", len(ids), err)
	}
	// Sin estadísticas, lo recién insertado se consulta con planes que ninguna base en uso haría.
	if _, err := e.pool.Exec(ctx, "ANALYZE users, org_members"); err != nil {
		t.Fatal(err)
	}
	return ids
}

// Un grupo de más de 500 personas entra por tandas, cada una en su transacción: todas quedan dentro, al crearlo y al cambiarlo.
func TestScimGrupoDeMilesVaPorTandas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	const total = 1101
	ids := e.miembros(t, total)
	inTeam := func(step string, g accounts.ScimGroup, batches int) {
		t.Helper()
		if n := e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", g.ID); n != total || len(g.Members) != total {
			t.Fatalf("%s: en el equipo %d, en la respuesta %d", step, n, len(g.Members))
		}
		if n := e.count(t, "SELECT count(*) FROM audit_events WHERE detail ? 'miembros_añadidos'"); n != batches {
			t.Fatalf("%s: tandas auditadas %d, se esperaban %d", step, n, batches)
		}
	}
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Todos"), SetMembers: &ids})
	if err != nil {
		t.Fatal(err)
	}
	// La primera tanda va en el alta; las otras dos se auditan aparte.
	inTeam("alta", g, 2)
	if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{SetMembers: &[]uuid.UUID{}}); err != nil {
		t.Fatal(err)
	}
	g, err = e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: ids})
	if err != nil {
		t.Fatal(err)
	}
	inTeam("cambio", g, 5)
}

// Si una tanda del alta falla, el grupo no queda: el proveedor no tiene su id, y repetir el alta tiene que poder.
func TestScimAltaDeGrupoAMediasSeDeshace(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.scimCorriente(t)
	ids := e.miembros(t, 501)
	// La de id más alto cae en la segunda tanda (van por id): guardarla falla.
	last := slices.MaxFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	exec := func(query string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION rompe_tanda() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'tanda rota'; END $$`)
	exec(fmt.Sprintf(`CREATE TRIGGER rompe_tanda BEFORE INSERT ON team_members FOR EACH ROW WHEN (NEW.user_id = '%s') EXECUTE FUNCTION rompe_tanda()`, last))
	in := accounts.ScimGroupInput{DisplayName: ptr("Todos"), SetMembers: &ids}
	if _, err := e.svc.ScimCreateGroup(ctx, p, in); err == nil {
		t.Fatal("con una tanda rota el alta no puede salir bien")
	}
	if n := e.count(t, "SELECT count(*) FROM teams WHERE org_id = $1", e.org.ID); n != 0 {
		t.Fatalf("queda el grupo a medias: %d", n)
	}
	exec("DROP TRIGGER rompe_tanda ON team_members")
	g, err := e.svc.ScimCreateGroup(ctx, p, in)
	if err != nil || len(g.Members) != 501 {
		t.Fatalf("al repetir: %d %v", len(g.Members), err)
	}
}

// Mientras un cambio de grupo está en curso, las altas y cambios de la organización esperan su turno sin llegar a la base.
func TestScimCambiosDeGrupoVanDeUnoEnUno(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := e.scimCorriente(t)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
	if err != nil {
		t.Fatal(err)
	}
	// El alta en el grupo se queda justo antes de guardar al miembro.
	hold, pid := e.retiene(t, "LOCK TABLE team_members IN SHARE MODE")
	added, created := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.reader.ID}})
		added <- err
	}()
	adding := e.bloqueada(t, pid, "sumar al grupo")
	go func() {
		_, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Otro")})
		created <- err
	}()
	time.Sleep(500 * time.Millisecond)
	if n := e.count(t, "SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))", adding); n != 0 || len(created) != 0 {
		t.Fatalf("el alta no esperó su turno: %d en la base, %d terminada", n, len(created))
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-added; err != nil {
		t.Errorf("sumar al grupo: %v", err)
	}
	if err := <-created; err != nil {
		t.Errorf("crear el otro grupo: %v", err)
	}
}

// turnoAjeno toma el turno de grupos de la organización como lo haría otro proceso.
func (e *env) turnoAjeno(t *testing.T, ctx context.Context) *candado.Cerrojo {
	t.Helper()
	// Esperar y no Intentar: PostgreSQL tarda un instante en soltar el turno del cambio anterior, que cierra su conexión.
	held, err := candado.Esperar(ctx, e.pool, "jighub:scim-grupos:"+e.org.ID.String())
	if err != nil || held == nil {
		t.Fatalf("tomando el turno: %v %v", held, err)
	}
	t.Cleanup(func() { held.Soltar(context.Background()) })
	return held
}

// esperaTurno vuelve cuando un cambio ya hizo lo que no espera el turno y está esperándolo.
func (e *env) esperaTurno(t *testing.T) {
	t.Helper()
	for limit := time.Now().Add(15 * time.Second); !accounts.ScimInTurn(e.org.ID); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal("el cambio no llegó al turno")
		}
	}
}

// Una baja no espera al cambio que va delante, y vale aunque ese la deshaga y el proveedor se canse de esperar.
func TestScimBajaDeGrupoNoEsperaElTurno(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := e.scimCorriente(t)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma"), SetMembers: &[]uuid.UUID{e.reader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	held := e.turnoAjeno(t, ctx)
	inTeam := func() int {
		return e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2", g.ID, e.reader.ID)
	}
	request, hangUp := context.WithCancel(ctx)
	defer hangUp()
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.ScimUpdateGroup(request, p, g.ID, accounts.ScimGroupInput{Remove: []uuid.UUID{e.reader.ID}})
		done <- err
	}()
	e.esperaTurno(t)
	if inTeam() != 0 {
		t.Fatal("la baja esperó el turno")
	}
	// El que iba delante la vuelve a meter, y el proveedor deja de esperar.
	if err := e.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: g.ID, OrgID: e.org.ID, UserID: e.reader.ID}); err != nil {
		t.Fatal(err)
	}
	hangUp()
	held.Soltar(ctx)
	if err := <-done; err != nil {
		t.Errorf("la baja: %v", err)
	}
	if inTeam() != 0 {
		t.Fatal("el cambio que iba delante deshizo la baja")
	}
}

// Borrar un grupo no espera el turno, y el cambio que esperaba no lo revive.
func TestScimBorrarGrupoNoEsperaElTurno(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := e.scimCorriente(t)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
	if err != nil {
		t.Fatal(err)
	}
	held := e.turnoAjeno(t, ctx)
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.reader.ID}})
		done <- err
	}()
	e.esperaTurno(t)
	if err := e.svc.ScimDeleteGroup(ctx, p, g.ID); err != nil {
		t.Fatalf("borrar con el turno ocupado: %v", err)
	}
	held.Soltar(ctx)
	if err := <-done; accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("el cambio que esperaba: %v", err)
	}
	if n := e.count(t, "SELECT count(*) FROM teams WHERE org_id = $1", e.org.ID) + e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1", g.ID); n != 0 {
		t.Fatalf("queda algo del grupo borrado: %d", n)
	}
}

// Un alta ya empezada se termina aunque el proveedor deje de esperar.
func TestScimAltaDeGrupoSigueSinElProveedor(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := e.scimCorriente(t)
	ids := e.miembros(t, 501)
	last := slices.MaxFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	// La segunda tanda se queda al guardarla: su fila apunta a una cuenta que otro tiene tomada.
	hold, pid := e.retiene(t, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", last)
	request, hangUp := context.WithCancel(ctx)
	defer hangUp()
	var g accounts.ScimGroup
	done := make(chan error, 1)
	go func() {
		var err error
		g, err = e.svc.ScimCreateGroup(request, p, accounts.ScimGroupInput{DisplayName: ptr("Todos"), SetMembers: &ids})
		done <- err
	}()
	e.bloqueada(t, pid, "la segunda tanda")
	hangUp()
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || len(g.Members) != 501 {
		t.Fatalf("el alta: %d %v", len(g.Members), err)
	}
}
