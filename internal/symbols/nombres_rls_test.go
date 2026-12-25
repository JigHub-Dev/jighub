package symbols_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

// Con seguridad por filas, las consultas por nombre buscan el nombre en el índice: si no, cada una recorrería todas las
// definiciones del proyecto.
func TestNombresPorIndiceConRLS(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	var org, project uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ('indices', 'Equipo') RETURNING id`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', 'p') RETURNING id`, org).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO symbol_def (project_id, path, tx, ord, name, name_lower, kind, lang, line, col)
		SELECT $1, 'a.go', 1, i, 'Nombre' || i, 'nombre' || i, 'func', 'go', i, 1 FROM generate_series(1, 20000) i`, project); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE symbol_def`); err != nil {
		t.Fatal(err)
	}
	queries, err := os.ReadFile("../store/queries/simbolos.sql")
	if err != nil {
		t.Fatal(err)
	}
	app := dbtest.CloudPool(t, pool)
	in := rls.WithOrg(ctx, org)
	params := strings.NewReplacer("@project_id", "$1", "@tx", "$2", "@names", "$3", "@name", "$3", "@lim", "10")
	query := func(name string) string {
		q := string(queries)[strings.Index(string(queries), "-- name: "+name+" "):]
		return params.Replace(q[:strings.Index(q, ";\n")])
	}
	for name, c := range map[string]struct {
		sql  string
		args []any
	}{
		"SymbolDefsByName": {query("SymbolDefsByName"), []any{project, int64(1), "Nombre7"}},
		"SymbolKnownNames": {query("SymbolKnownNames"), []any{project, int64(1), []string{"Nombre7", "Nombre9", "nada"}}},
		// la forma de usos.named: varios nombres a la vez
		"usos.named": {`SELECT d.name FROM symbol_def d WHERE d.project_id = $1
			AND d.name_lower = ANY(ARRAY(SELECT lower(n) FROM unnest($2::text[]) n)) AND d.name = ANY($2::text[])`,
			[]any{project, []string{"Nombre7", "nada"}}},
	} {
		rows, err := app.Query(in, "EXPLAIN "+c.sql, c.args...)
		if err != nil {
			t.Fatal(name, err)
		}
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(name, err)
		}
		if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "Index Cond:") && strings.Contains(l, "name_lower") }) {
			t.Errorf("%s no busca el nombre en el índice:\n%s", name, strings.Join(plan, "\n"))
		}
	}
}
