package rls_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

// otroProyecto son las columnas de proyecto, en tablas con org_id, que a propósito no comprueban que sea de esa organización.
var otroProyecto = map[string]string{
	"audit_events.project_id":                "historia: el proyecto pudo traspasarse o borrarse",
	"projects.origin_project_id":             "un derivado puede salir de otra organización",
	"project_reservations.origin_project_id": "como projects.origin_project_id",
	"project_redirects.project_id":           "la dirección vieja apunta adonde se traspasó",
	"deleted_backups.project_id":             "el proyecto ya no existe",
	"conv_refs.target_project_id":            "se cita a otros proyectos y organizaciones",
	"conv_links.target_project_id":           "enlaza con otros proyectos",
	"issues.closed_by_project_id":            "lo cierra un cambio de otro proyecto",
	"issue_land_links.issue_project_id":      "un cambio enlaza issues de otro proyecto",
	"discussion_transfers.to_project_id":     "historia: como issue_transfers",
	"issue_transfers.to_project_id":          "historia: el origen puede traspasarse después",
	"proposals.source_project_id":            "propone desde un derivado",
	"proposal_revisions.source_project_id":   "como proposals.source_project_id",
	"upstream_pulls.origin_project_id":       "trae del origen del derivado",
	"webhook_deliveries.project_id":          "historia de las entregas; el proyecto pudo traspasarse",
	"automation_rules.token_projects":        "alcance del token con que actúa",
	"recurring_issues.token_projects":        "alcance del token con que actúa",
	"proposal_auto_merges.close_projects":    "proyectos cuyos issues puede cerrar al unir",
}

// columnaProyecto es una columna uuid de una tabla con org_id que apunta a projects (por clave foránea o por su nombre).
type columnaProyecto struct {
	Tabla, Columna string
	// Cubierta: es la columna padre de la que se copia org_id, o hay clave foránea (org_id, columna) → projects, o está el
	// disparador a_org_proyecto entero.
	Cubierta bool
}

func columnasProyecto(t *testing.T, admin *pgxpool.Pool) []columnaProyecto {
	t.Helper()
	// tgtype 23: por fila, antes, al insertar y al cambiar.
	rows, err := admin.Query(context.Background(), `
		SELECT c.relname::text, a.attname::text,
		       EXISTS (SELECT 1 FROM pg_trigger t JOIN pg_proc f ON f.oid = t.tgfoid
		               WHERE t.tgrelid = c.oid AND t.tgname = 'a_org_id'
		                 AND f.prosrc ~ ('FROM\s+projects\s+WHERE\s+id\s*=\s*NEW\.' || a.attname || '\M'))
		    OR EXISTS (SELECT 1 FROM pg_constraint k
		               WHERE k.conrelid = c.oid AND k.contype = 'f' AND k.confrelid = 'projects'::regclass
		                 AND array_length(k.conkey, 1) = 2 AND a.attnum = ANY (k.conkey)
		                 AND (SELECT n.attnum FROM pg_attribute n WHERE n.attrelid = c.oid AND n.attname = 'org_id') = ANY (k.conkey))
		    OR EXISTS (SELECT 1 FROM pg_trigger t
		               WHERE t.tgrelid = c.oid AND t.tgname = 'a_org_proyecto' AND t.tgtype = 23 AND t.tgenabled = 'O'
		                 AND split_part(encode(t.tgargs, 'escape'), '\000', 1) = a.attname
		                 AND (SELECT count(*) FROM unnest(t.tgattr::int2[]) n JOIN pg_attribute x ON x.attrelid = c.oid AND x.attnum = n
		                      WHERE x.attname IN (a.attname, 'org_id')) = 2)
		FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		  AND a.attname <> 'org_id' AND a.atttypid IN ('uuid'::regtype, 'uuid[]'::regtype)
		  AND EXISTS (SELECT 1 FROM pg_attribute o WHERE o.attrelid = c.oid AND o.attname = 'org_id' AND NOT o.attisdropped)
		  AND (a.attname LIKE '%project%' OR EXISTS (SELECT 1 FROM pg_constraint k
		       WHERE k.conrelid = c.oid AND k.contype = 'f' AND k.confrelid = 'projects'::regclass AND a.attnum = ANY (k.conkey)))
		ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[columnaProyecto])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sinComprobarProyecto(t *testing.T, admin *pgxpool.Pool) []string {
	t.Helper()
	var bad []string
	seen := map[string]bool{}
	for _, c := range columnasProyecto(t, admin) {
		name := c.Tabla + "." + c.Columna
		_, apart := otroProyecto[name]
		seen[name] = true
		switch {
		case apart && c.Cubierta:
			bad = append(bad, name+": está comprobada y además en otroProyecto")
		case !apart && !c.Cubierta:
			bad = append(bad, name+": nada comprueba que el proyecto sea de la organización de la fila (jighub_proyecto_propio, o otroProyecto con su porqué)")
		}
	}
	for name := range otroProyecto {
		if !seen[name] {
			bad = append(bad, name+": está en otroProyecto y no existe")
		}
	}
	return bad
}

func TestTodaColumnaDeProyectoEsDeSuOrganizacion(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	for _, p := range sinComprobarProyecto(t, admin) {
		t.Error(p)
	}
	if _, err := admin.Exec(ctx, `CREATE TABLE futura (org_id uuid, project_id uuid, otro uuid REFERENCES projects (id))`); err != nil {
		t.Fatal(err)
	}
	if bad := strings.Join(sinComprobarProyecto(t, admin), "\n"); !strings.Contains(bad, "futura.project_id") || !strings.Contains(bad, "futura.otro") {
		t.Fatalf("una tabla nueva debía salir: %q", bad)
	}
	if _, err := admin.Exec(ctx, `SELECT jighub_proyecto_propio('futura', 'project_id')`); err != nil {
		t.Fatal(err)
	}
	if bad := strings.Join(sinComprobarProyecto(t, admin), "\n"); strings.Contains(bad, "futura.project_id") {
		t.Fatalf("con el disparador debía darse por comprobada: %q", bad)
	}
}

// proyectos es, sobre el esquema sin claves ni CHECK, un proyecto de cada organización y, en cada tabla con a_org_proyecto, una
// fila de la organización a que apunta al suyo.
type proyectos struct {
	admin   *pgxpool.Pool
	a, b    uuid.UUID
	pa, pb  string
	tablas  []string
	columna map[string]string
	lista   map[string]bool
	padre   map[string]hija // proposal_auto_merges copia org_id de otro padre
}

func (p proyectos) valor(table, project string) string {
	if p.lista[table] {
		return "ARRAY['" + project + "'::uuid]"
	}
	return "'" + project + "'::uuid"
}

func sembrarProyectos(t *testing.T) proyectos {
	t.Helper()
	ctx := context.Background()
	p := proyectos{admin: dbtest.Pool(t), a: uuid.New(), b: uuid.New(), columna: map[string]string{}, lista: map[string]bool{}, padre: map[string]hija{}}
	rows, err := p.admin.Query(ctx, `SELECT c.relname::text, a.attname::text, a.atttypid = 'uuid[]'::regtype
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = split_part(encode(t.tgargs, 'escape'), '\000', 1)
		WHERE t.tgname = 'a_org_proyecto' AND c.relnamespace = current_schema()::regnamespace ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var table, column string
	var array bool
	if _, err := pgx.ForEachRow(rows, []any{&table, &column, &array}, func() error {
		p.tablas, p.columna[table], p.lista[table] = append(p.tablas, table), column, array
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(p.tablas) < 15 {
		t.Fatalf("solo %v con a_org_proyecto", p.tablas)
	}
	derived := hijas(t, p.admin)
	prepararEsquema(t, p.admin)
	if p.pa, _, err = insertar(ctx, p.admin, "projects", p.a, "", ""); err != nil {
		t.Fatal(err)
	}
	if p.pb, _, err = insertar(ctx, p.admin, "projects", p.b, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, table := range p.tablas {
		col, val := p.columna[table], p.valor(table, p.pa)
		for _, h := range derived {
			if h.tabla == table {
				p.padre[table] = h
			}
		}
		if h, ok := p.padre[table]; ok {
			id, udt, err := insertar(ctx, p.admin, h.padre, p.a, "", "")
			if err != nil {
				t.Fatalf("padre de %s: %v", table, err)
			}
			if _, _, err := insertar(ctx, p.admin, table, p.a, h.columna, "'"+id+"'::"+udt); err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			if _, err := p.admin.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = %s", table, col, val)); err != nil {
				t.Fatalf("%s: %v", table, err)
			}
		} else if _, _, err := insertar(ctx, p.admin, table, p.a, col, val); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		// Que cuente como viva allí donde solo cuentan las abiertas.
		if table == "storage_holds" {
			if _, err := p.admin.Exec(ctx, "UPDATE storage_holds SET expires_at = now() + interval '1 hour'"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, table := range p.tablas {
		if _, err := p.admin.Exec(ctx, "ALTER TABLE "+table+" ENABLE TRIGGER a_org_proyecto"); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// En cada tabla, ni insertar ni cambiar puede dejar la fila de una organización apuntando al proyecto de otra, ni viendo las dos.
func TestNingunaFilaApuntaAlProyectoDeOtraOrganizacion(t *testing.T) {
	p := sembrarProyectos(t)
	ctx := context.Background()
	app := dbtest.CloudPool(t, p.admin)
	for _, ctx := range []context.Context{rls.WithOrg(ctx, p.a), rls.WithOrgs(ctx, p.a, p.b), rls.Maintenance(ctx, "prueba")} {
		for _, table := range p.tablas {
			col := p.columna[table]
			_, err := app.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = %s", table, col, p.valor(table, p.pb)))
			if codigo(err) != "23503" {
				t.Errorf("%s: cambiar al proyecto de otra organización debía fallar (23503): %v", table, err)
			}
			if _, err := app.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = %s", table, col, p.valor(table, p.pa))); err != nil {
				t.Errorf("%s: dejarlo en el suyo: %v", table, err)
			}
		}
	}
	all := rls.Maintenance(ctx, "prueba")
	for _, table := range p.tablas {
		if _, derived := p.padre[table]; derived {
			continue // su org_id lo pone el padre
		}
		col := p.columna[table]
		if _, err := app.Exec(all, "UPDATE "+table+" SET org_id = $1", p.b); codigo(err) != "23503" {
			t.Errorf("%s: cambiar la organización dejando el proyecto debía fallar (23503): %v", table, err)
		}
		_, err := app.Exec(all, fmt.Sprintf("INSERT INTO %[1]s SELECT * FROM %[1]s", table))
		if err != nil {
			t.Errorf("%s: repetir una fila buena: %v", table, err)
		}
		_, _, err = insertar(all, p.admin, table, p.a, col, p.valor(table, p.pb))
		if codigo(err) != "23503" {
			t.Errorf("%s: insertar con el proyecto de otra organización debía fallar (23503): %v", table, err)
		}
	}
}

// La migración sobre una base con filas ya cruzadas: pasa, las dice (tabla.columna y cuántas) y no las toca.
func TestLaMigracionDiceLosProyectosCruzados(t *testing.T) {
	p := sembrarProyectos(t)
	ctx := context.Background()
	for _, table := range p.tablas {
		for _, q := range []string{
			"ALTER TABLE " + table + " DISABLE TRIGGER a_org_proyecto", // no se quita: la lista sale de ellos
			fmt.Sprintf("UPDATE %s SET %s = %s", table, p.columna[table], p.valor(table, p.pb)),
		} {
			if _, err := p.admin.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	if _, err := p.admin.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = 20261231887300"); err != nil {
		t.Fatal(err)
	}
	// La migración que se repite nombra board_items, que una posterior quita: mientras corre hace falta una tabla en su lugar.
	if _, err := p.admin.Exec(ctx, "CREATE TABLE board_items (org_id uuid, project_id uuid)"); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	if err := db.Migrate(ctx, p.admin); err != nil {
		t.Fatal(err)
	}
	for _, table := range p.tablas {
		col := p.columna[table]
		if want := "tabla=" + table + "." + col + " filas=1"; !strings.Contains(log.String(), want) {
			t.Errorf("el registro no dice %q: %s", want, log.String())
		}
		var still int
		if err := p.admin.QueryRow(ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = %s", table, col, p.valor(table, p.pb))).Scan(&still); err != nil || still != 1 {
			t.Errorf("%s: la fila debía seguir como estaba: %d %v", table, still, err)
		}
	}
}
