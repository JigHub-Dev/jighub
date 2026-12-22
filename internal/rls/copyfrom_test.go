package rls_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/rls"
	"jighub/migrations"
)

// PostgreSQL contesta «COPY FROM not supported with row-level security» a cualquier COPY sobre una tabla con RLS, también si el
// rol es su dueño y la política deja pasar la fila. Con un superusuario no falla (se salta la RLS), así que las pruebas que usan
// base no lo ven: hay que mirar el SQL. No necesita base.

var (
	reAplicar = regexp.MustCompile(`jighub_rls_aplicar\('(\w+)'`)
	reAlter   = regexp.MustCompile(`ALTER TABLE (\w+) ENABLE ROW LEVEL SECURITY`)
	reForeach = regexp.MustCompile(`FOREACH \w+ IN ARRAY ARRAY\[([^\]]*)\]`)
	reName    = regexp.MustCompile(`(?m)^-- name: (\w+) (:\w+)`)
	reInsert  = regexp.MustCompile(`(?i)\bINSERT\s+INTO\s+(?:public\.)?"?(\w+)"?`)
)

// rlsTables son las tablas con RLS según las migraciones (las tres formas en que se activa) y según rls.Scoped.
func rlsTables(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, table := range rls.Scoped {
		out[table] = true
	}
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("sin migraciones que leer: %v", err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(migrations.FS, f)
		if err != nil {
			t.Fatal(err)
		}
		sql := string(b)
		for _, re := range []*regexp.Regexp{reAplicar, reAlter} {
			for _, m := range re.FindAllStringSubmatch(sql, -1) {
				out[m[1]] = true
			}
		}
		if strings.Contains(sql, "ENABLE ROW LEVEL SECURITY") {
			for _, m := range reForeach.FindAllStringSubmatch(sql, -1) {
				for _, name := range strings.Split(m[1], ",") {
					out[strings.Trim(strings.TrimSpace(name), "'")] = true
				}
			}
		}
	}
	return out
}

// copyOnRLS devuelve las consultas `:copyfrom` de un archivo que escriben en una tabla con RLS (o en una que no se reconoce).
func copyOnRLS(sql string, tables map[string]bool) []string {
	var bad []string
	heads := reName.FindAllStringSubmatchIndex(sql, -1)
	for i, h := range heads {
		if sql[h[4]:h[5]] != ":copyfrom" {
			continue
		}
		end := len(sql)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := sql[h[2]:h[3]]
		m := reInsert.FindStringSubmatch(sql[h[1]:end])
		switch {
		case m == nil:
			bad = append(bad, name+" (no se reconoce la tabla)")
		case tables[strings.ToLower(m[1])]:
			bad = append(bad, name+" (tabla "+m[1]+")")
		}
	}
	return bad
}

func TestNoCopyFromOnRLSTables(t *testing.T) {
	tables := rlsTables(t)
	for _, want := range []string{"path_touch", "trunk_index", "blame_cache", "org_members", "scim_tokens", "invoices", "sso_connections"} {
		if !tables[want] {
			t.Fatalf("la lectura de las migraciones no ve que %s tiene RLS", want)
		}
	}
	// El detector detecta: el fallo que hubo (CopyPathTouches sobre path_touch).
	old := "-- name: CopyPathTouches :copyfrom\nINSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, $3, $4, $5);\n"
	if got := copyOnRLS(old, tables); len(got) != 1 {
		t.Fatalf("el detector no ve un :copyfrom sobre path_touch: %v", got)
	}
	dir := filepath.Join("..", "store", "queries")
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("sin consultas que leer en %s: %v", dir, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bad := copyOnRLS(string(b), tables); len(bad) > 0 {
			t.Errorf("%s: :copyfrom sobre una tabla con RLS, PostgreSQL lo rechaza siempre: %s. Usa INSERT ... SELECT (p. ej. jsonb_to_recordset, como InsertPathTouches)", filepath.Base(f), strings.Join(bad, ", "))
		}
	}
}
