package rls_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

// Estas pruebas necesitan JIGHUB_TEST_DATABASE_URL (sin él se saltan) y el rol jighub_test_app (`make db`). El usuario de
// pruebas no necesita ser superusuario: es el dueño del esquema de la prueba.

// compartidas son las tablas donde un org_id nulo es visible para cualquier contexto (jighub_rls_aplicar, modo 'compartida').
var compartidas = map[string]bool{"api_usage": true, "app_installations": true, "events": true, "notifications": true, "collections": true,
	"sponsor_profiles": true, "sponsor_tiers": true, "sponsorships": true,
	"project_lists": true}

// Toda tabla de la base está clasificada, y las de organización tienen org_id, RLS activada y forzada y una política.
func TestInventarioCompleto(t *testing.T) {
	pool := dbtest.Pool(t)
	if err := rls.VerifySchema(context.Background(), pool, false); err != nil {
		t.Fatal(err)
	}
}

// El rol de la aplicación no puede ser superusuario ni BYPASSRLS; el de pruebas lo es, y la comprobación debe decirlo.
func TestRolDeLaAplicacion(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	ctx := context.Background()
	if err := rls.VerifyRole(ctx, app); err != nil {
		t.Errorf("el rol sin privilegios de la aplicación debe pasar: %v", err)
	}
	var super bool
	if err := admin.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&super); err != nil {
		t.Fatal(err)
	}
	if super {
		if err := rls.VerifyRole(ctx, admin); err == nil {
			t.Error("un superusuario se salta la RLS: VerifyRole debe fallar")
		}
	}
}

// La comprobación de arranque mira la política en las conexiones de verdad: un pool sin el gancho de Install no pasa.
func TestPoliticaActivaAlArrancar(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	if err := rls.VerifyActive(context.Background(), app); err != nil {
		t.Errorf("el pool del modo cloud debe pasar: %v", err)
	}
	if err := rls.VerifyActive(context.Background(), admin); err == nil {
		t.Error("un pool sin el gancho de organización no tiene la RLS encendida: VerifyActive debe fallar")
	}
}

// El contexto de una petición nunca pasa a la siguiente, aunque compartan conexión.
func TestElContextoNoSeFiltraEntrePeticiones(t *testing.T) {
	admin := dbtest.Pool(t)
	cfg := admin.Config()
	rls.Install(cfg)
	cfg.MaxConns = 1 // una sola conexión: todas las peticiones la comparten
	one, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	a, b := uuid.New(), uuid.New()
	read := func(ctx context.Context) (rlsOn, org, orgs, bypass string) {
		t.Helper()
		err := one.QueryRow(ctx, `SELECT current_setting('jighub.rls', true), current_setting('jighub.org_id', true),
			current_setting('jighub.org_ids', true), current_setting('jighub.bypass', true)`).Scan(&rlsOn, &org, &orgs, &bypass)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	steps := []struct {
		name              string
		ctx               context.Context
		org, orgs, bypass string
	}{
		{"organización A", rls.WithOrg(context.Background(), a), a.String(), "", "off"},
		{"sin contexto después de A", context.Background(), "", "", "off"},
		{"mantenimiento", rls.Maintenance(context.Background(), "prueba"), "", "", "on"},
		{"sin contexto después de mantenimiento", context.Background(), "", "", "off"},
		{"A y B", rls.WithOrgs(context.Background(), a, b), "", strings.Join(sorted(a, b), ","), "off"},
		{"organización B", rls.WithOrg(context.Background(), b), b.String(), "", "off"},
		{"sin contexto al final", context.Background(), "", "", "off"},
	}
	for _, s := range steps {
		on, org, orgs, bypass := read(s.ctx)
		if on != "on" || org != s.org || orgs != s.orgs || bypass != s.bypass {
			t.Errorf("%s: rls=%q org=%q orgs=%q bypass=%q; quiero on %q %q %q", s.name, on, org, orgs, bypass, s.org, s.orgs, s.bypass)
		}
	}
}

// Con pocas conexiones y muchas peticiones a la vez, cada una ve su propia organización y solo esa.
func TestContextoConcurrente(t *testing.T) {
	admin := dbtest.Pool(t)
	cfg := admin.Config()
	rls.Install(cfg)
	cfg.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	orgs := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for i := 0; i < 400; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := context.Background()
			want := ""
			switch i % 5 {
			case 0, 1, 2, 3:
				ctx = rls.WithOrg(ctx, orgs[i%5])
				want = orgs[i%5].String()
			}
			var got string
			if err := pool.QueryRow(ctx, "SELECT current_setting('jighub.org_id', true)").Scan(&got); err != nil {
				errs <- err
				return
			}
			if got != want {
				errs <- fmt.Errorf("petición %d: la conexión traía %q, quería %q", i, got, want)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// El recorrido principal: dos organizaciones con una fila (la A) y dos filas (la B) en cada tabla de organización, y un
// contexto tras otro por el pool del modo cloud (rol sin privilegios). Ninguna tabla debe filtrar nada.
func TestAislamientoPorOrganizacionEnTodasLasTablas(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	orgA, orgB := uuid.New(), uuid.New()
	prepararEsquema(t, admin)
	nulables := map[string]bool{}
	for _, table := range rls.Scoped {
		nulable, err := sembrar(ctx, admin, table, orgA, orgB)
		if err != nil {
			t.Fatalf("sembrando %s: %v", table, err)
		}
		nulables[table] = nulable
	}
	app := dbtest.CloudPool(t, admin)
	both := rls.WithOrgs(ctx, orgA, orgB)
	for _, table := range rls.Scoped {
		nulo := 0
		if nulables[table] {
			nulo = 1
		}
		visible := 0
		if compartidas[table] {
			visible = nulo
		}
		want := []struct {
			name string
			ctx  context.Context
			n    int
		}{
			{"sin contexto", ctx, visible},
			{"organización A", rls.WithOrg(ctx, orgA), 1 + visible},
			{"organización B", rls.WithOrg(ctx, orgB), 2 + visible},
			{"A y B", both, 3 + visible},
			{"mantenimiento", rls.Maintenance(ctx, "prueba"), 3 + nulo},
			{"otra organización", rls.WithOrg(ctx, uuid.New()), visible},
		}
		for _, w := range want {
			var n int
			if err := app.QueryRow(w.ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				t.Errorf("%s con %s: %v", table, w.name, err)
				continue
			}
			if n != w.n {
				t.Errorf("%s con %s: %d filas, quiero %d", table, w.name, n, w.n)
			}
		}
	}
}

// Con la RLS puesta, escribir una fila de otra organización falla por la política (42501), en toda tabla.
func TestNoSePuedeEscribirEnOtraOrganizacion(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	orgA, orgB := uuid.New(), uuid.New()
	prepararEsquema(t, admin)
	app := dbtest.CloudPool(t, admin)
	for _, table := range rls.Scoped {
		cols, vals, err := filaDe(ctx, admin, table, orgB)
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		_, err = app.Exec(rls.WithOrg(ctx, orgA), fmt.Sprintf("INSERT INTO %s (%s) SELECT %s", table, cols, vals))
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			t.Errorf("%s: escribir en la organización B desde la A debía fallar por la política (42501), dio %v", table, err)
		}
	}
}

// ---- siembra genérica ----

// prepararEsquema quita del esquema de prueba los CHECK, las claves foráneas y las unicidades (la siembra genérica no sabe
// qué valores aceptan, no arma la cadena de padres y mete dos filas de una organización en tablas de una por organización),
// apaga los triggers propios, entre ellos el que copia org_id del padre: así cada
// INSERT llega a la política con el org_id que se le da. No usa session_replication_role porque exige superusuario. Se toca
// la tabla padre, nunca las particiones. El esquema es solo de esta prueba y se borra al terminar.
func prepararEsquema(t *testing.T, admin *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	const tablas = `c.relnamespace = current_schema()::regnamespace AND c.relkind IN ('r', 'p') AND NOT c.relispartition`
	for _, q := range []string{
		`SELECT format('ALTER TABLE %I DROP CONSTRAINT %I', c.relname, k.conname)
			FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid WHERE k.contype IN ('c', 'f', 'p', 'u', 'x') AND ` + tablas + `
			ORDER BY k.contype <> 'f'`, // las foráneas primero: dependen de las unicidades
		`SELECT format('DROP INDEX %I', i.relname)
			FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid JOIN pg_class c ON c.oid = x.indrelid
			WHERE x.indisunique AND NOT EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conindid = i.oid) AND ` + tablas,
		`SELECT format('ALTER TABLE %I DISABLE TRIGGER USER', c.relname) FROM pg_class c WHERE ` + tablas,
	} {
		rows, err := admin.Query(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		stmts, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range stmts {
			if _, err := admin.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
	}
}

type columna struct {
	name, udt string
	notNull   bool
	hasDef    bool
	generated bool
}

func columnasDe(ctx context.Context, db *pgxpool.Pool, table string) ([]columna, error) {
	rows, err := db.Query(ctx, `SELECT column_name::text, udt_name::text, is_nullable = 'NO', column_default IS NOT NULL,
			is_generated = 'ALWAYS' OR is_identity = 'YES'
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []columna
	for rows.Next() {
		var c columna
		if err := rows.Scan(&c.name, &c.udt, &c.notNull, &c.hasDef, &c.generated); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// muestra es una expresión SQL con un valor válido para el tipo (aleatorio donde puede haber claves únicas).
func muestra(ctx context.Context, db *pgxpool.Pool, udt string) (string, error) {
	switch udt {
	case "uuid":
		return "gen_random_uuid()", nil
	case "text", "varchar", "bpchar", "name", "citext":
		return "gen_random_uuid()::text", nil
	case "int2":
		return "(random() * 30000)::int2", nil
	case "int4":
		return "(random() * 1000000000)::int4", nil
	case "int8":
		return "(random() * 1000000000000)::int8", nil
	case "bool":
		return "false", nil
	case "timestamptz", "timestamp":
		return "now()", nil
	case "date":
		return "current_date", nil
	case "time", "timetz":
		return "'00:00'", nil
	case "interval":
		return "'1 second'::interval", nil
	case "jsonb", "json":
		return "'{}'", nil
	case "bytea":
		return `'\x00'::bytea`, nil
	case "numeric", "float4", "float8":
		return "1", nil
	case "inet":
		return "'127.0.0.1'::inet", nil
	case "tsvector":
		return "''::tsvector", nil
	}
	if strings.HasPrefix(udt, "_") {
		return "'{}'", nil
	}
	var label string
	if err := db.QueryRow(ctx, `SELECT e.enumlabel::text FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid WHERE t.typname = $1 ORDER BY e.enumsortorder LIMIT 1`, udt).Scan(&label); err == nil {
		return "'" + label + "'::" + udt, nil
	}
	return "", fmt.Errorf("tipo %q sin valor de muestra: añádelo a muestra() en internal/rls/aislamiento_test.go", udt)
}

// filaDe devuelve las columnas y los valores de una fila válida de la tabla, con esa organización en org_id.
func filaDe(ctx context.Context, db *pgxpool.Pool, table string, org uuid.UUID) (cols, vals string, err error) {
	cs, err := columnasDe(ctx, db, table)
	if err != nil {
		return "", "", err
	}
	var cl, vl []string
	for _, c := range cs {
		switch {
		case c.name == "org_id":
			cl, vl = append(cl, c.name), append(vl, "'"+org.String()+"'::uuid")
		case c.generated || c.hasDef || !c.notNull:
			// lo rellena la base, o puede quedar nulo
		default:
			v, err := muestra(ctx, db, c.udt)
			if err != nil {
				return "", "", fmt.Errorf("%s.%s: %w", table, c.name, err)
			}
			cl, vl = append(cl, c.name), append(vl, v)
		}
	}
	return strings.Join(cl, ", "), strings.Join(vl, ", "), nil
}

// sembrar mete 1 fila de la organización A, 2 de la B y, si org_id admite nulo, 1 sin organización, sobre el esquema que
// dejó prepararEsquema.
func sembrar(ctx context.Context, db *pgxpool.Pool, table string, a, b uuid.UUID) (nulable bool, err error) {
	cs, err := columnasDe(ctx, db, table)
	if err != nil {
		return false, err
	}
	for _, c := range cs {
		if c.name == "org_id" {
			nulable = !c.notNull
		}
	}
	colsA, valsA, err := filaDe(ctx, db, table, a)
	if err != nil {
		return false, err
	}
	colsB, valsB, err := filaDe(ctx, db, table, b)
	if err != nil {
		return false, err
	}
	ins := func(cols, vals string, n int) error {
		_, err := db.Exec(ctx, fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM generate_series(1, %d)", table, cols, vals, n))
		return err
	}
	if err := ins(colsA, valsA, 1); err != nil {
		return false, err
	}
	if err := ins(colsB, valsB, 2); err != nil {
		return false, err
	}
	if nulable {
		// Misma fila con org_id nulo.
		if err := ins(colsA, strings.Replace(valsA, "'"+a.String()+"'::uuid", "NULL", 1), 1); err != nil {
			return false, err
		}
	}
	return nulable, nil
}

func sorted(ids ...uuid.UUID) []string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = id.String()
	}
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	return s
}

// Contra una base que una versión posterior migró se admiten sus tablas nuevas, salvo las de organización sin proteger. Con la
// base al día sigue fallando con cualquiera.
func TestInventarioConLaBaseAdelantada(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE futura_global (id int)`)
	exec(`CREATE TABLE futura_org (org_id uuid)`)
	exec(`ALTER TABLE futura_org ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY`)
	exec(`CREATE POLICY org ON futura_org USING (jighub_rls_ok(org_id))`)
	if err := rls.VerifySchema(ctx, pool, false); err == nil || !strings.Contains(err.Error(), "futura_global") || !strings.Contains(err.Error(), "futura_org") {
		t.Fatalf("con la base al día, las tablas desconocidas deben fallar: %v", err)
	}
	if err := rls.VerifySchema(ctx, pool, true); err != nil {
		t.Fatalf("con la base adelantada deben admitirse: %v", err)
	}
	exec(`ALTER TABLE futura_org NO FORCE ROW LEVEL SECURITY`)
	if err := rls.VerifySchema(ctx, pool, true); err == nil || !strings.Contains(err.Error(), "futura_org") {
		t.Fatalf("una tabla de organización sin RLS forzada debe fallar: %v", err)
	}
}
