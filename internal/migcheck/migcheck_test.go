package migcheck

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"jighub/migrations"
)

func TestReglas(t *testing.T) {
	const historia = "-- +goose Up\nCREATE TABLE events (id bigint, kind text);\nCREATE TABLE cosas (id bigint, a text);\nCREATE UNIQUE INDEX cosas_a_idx ON cosas (a);\n"
	casos := []struct {
		nombre, sql   string
		corte, avisos int
	}{
		{"tabla nueva con todo", "CREATE TABLE n (id uuid PRIMARY KEY, x text NOT NULL);\nCREATE UNIQUE INDEX n_x ON n (x);\nALTER TABLE n ADD CONSTRAINT c CHECK (x <> ''), ENABLE ROW LEVEL SECURITY;\nSELECT jighub_rls_aplicar('n', NULL, NULL, 'estricta');", 0, 0},
		{"columnas que admiten la versión anterior", "ALTER TABLE cosas ADD COLUMN b text, ADD c int NOT NULL DEFAULT 0, ADD COLUMN IF NOT EXISTS d timestamptz DEFAULT now();", 0, 0},
		{"borrar columna", "ALTER TABLE cosas DROP COLUMN IF EXISTS a;", 1, 0},
		{"borrar tablas", "DROP TABLE IF EXISTS cosas, events CASCADE;", 2, 0},
		{"renombrar", "ALTER TABLE cosas RENAME COLUMN a TO b;\nALTER TABLE cosas RENAME TO otras;", 2, 0},
		{"tipo y nulos", "ALTER TABLE cosas ALTER COLUMN a TYPE varchar(3), ALTER a SET NOT NULL, ALTER COLUMN a DROP DEFAULT;", 3, 0},
		{"clave ajena en columna nueva", "ALTER TABLE cosas ADD COLUMN b uuid REFERENCES users (id);", 0, 1},
		{"clave ajena en columna nueva de tabla grande", "ALTER TABLE events ADD COLUMN b uuid REFERENCES users (id) ON DELETE SET NULL;", 1, 0},
		{"org_id en tabla existente", "ALTER TABLE cosas ADD COLUMN org_id uuid;", 1, 0},
		{"not null sin default", "ALTER TABLE cosas ADD COLUMN z text NOT NULL;", 1, 0},
		{"restricciones", "ALTER TABLE cosas ADD CONSTRAINT c CHECK (a IN ('x', 'y'));\nALTER TABLE cosas ADD UNIQUE (a);", 2, 0},
		{"índice en tabla grande", "CREATE INDEX events_kind ON events (kind);", 1, 0},
		{"índice concurrente", "-- +goose NO TRANSACTION\nCREATE INDEX CONCURRENTLY IF NOT EXISTS events_kind ON public.events (kind);", 0, 0},
		{"índice en tabla pequeña", "CREATE INDEX ON cosas (a);", 0, 1},
		{"índice único", "CREATE UNIQUE INDEX CONCURRENTLY x ON cosas (a, id);", 1, 0},
		{"quitar índice único", "DROP INDEX cosas_a_idx;", 1, 0},
		{"rls en tabla existente", "SELECT jighub_rls_aplicar('cosas', NULL, NULL, 'estricta');", 1, 0},
		{"bloque DO", "DO $$\nBEGIN\n  EXECUTE format('ALTER TABLE %I DROP COLUMN a', 'cosas');\nEND $$;", 1, 0},
		{"función recreada", "DROP FUNCTION f(uuid);\nCREATE OR REPLACE FUNCTION f(a uuid) RETURNS int LANGUAGE sql AS $f$ SELECT 1; $f$;", 0, 0},
		{"texto que no es SQL", "/* DROP TABLE cosas; */\nCOMMENT ON TABLE cosas IS 'DROP TABLE cosas; ALTER';", 0, 0},
		{"marcada compatible", "-- jighub:compatible: nadie la lee\nALTER TABLE cosas DROP COLUMN a;", 0, 0},
		{"marcada corte", "-- jighub:corte: cambia el significado de a\nUPDATE cosas SET a = lower(a);", 1, 0},
		{"la marca solo vale para su sentencia", "-- jighub:compatible: nadie la lee\nALTER TABLE cosas DROP COLUMN a;\nDROP TABLE events;", 1, 0},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			fsys := fstest.MapFS{
				"1_base.sql":  {Data: []byte(historia)},
				"2_nueva.sql": {Data: []byte("-- +goose Up\n" + c.sql + "\n-- +goose Down\nDROP TABLE cosas;\n")},
			}
			r, err := NuevoRevisor(fsys)
			if err != nil {
				t.Fatal(err)
			}
			hs, err := r.Revisar("2_nueva.sql")
			if err != nil {
				t.Fatal(err)
			}
			var corte, avisos int
			for _, h := range hs {
				switch {
				case h.Corte():
					corte++
				case !h.Rompe:
					avisos++
				}
			}
			if corte != c.corte || avisos != c.avisos {
				t.Fatalf("corte=%d avisos=%d, se esperaba %d y %d: %v", corte, avisos, c.corte, c.avisos, hs)
			}
		})
	}
}

// Lo que creó una migración pendiente no lo conoce la versión anterior: la siguiente puede cambiarlo.
func TestTablasNuevasDeLaMismaTanda(t *testing.T) {
	fsys := fstest.MapFS{
		"1.sql": {Data: []byte("-- +goose Up\nCREATE TABLE n (a text);\n")},
		"2.sql": {Data: []byte("-- +goose Up\nALTER TABLE n DROP COLUMN a;\n")},
	}
	r, err := NuevoRevisor(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Revisar("1.sql"); err != nil {
		t.Fatal(err)
	}
	if hs, _ := r.Revisar("2.sql"); len(hs) != 0 {
		t.Fatalf("en la misma tanda no rompe: %v", hs)
	}
	r.Olvidar()
	if hs, _ := r.Revisar("2.sql"); len(hs) != 1 {
		t.Fatalf("sola sí rompe: %v", hs)
	}
}

// Toda migración nueva sirve también para la versión anterior, o dice por qué no (docs/ACTUALIZAR.md «Migraciones compatibles»).
// testdata/historicas.txt son las anteriores a esta comprobación: no se añade nada a esa lista.
func TestMigracionesNuevas(t *testing.T) {
	raw, err := os.ReadFile("testdata/historicas.txt")
	if err != nil {
		t.Fatal(err)
	}
	historicas := map[string]bool{}
	for _, n := range strings.Fields(string(raw)) {
		historicas[n] = true
	}
	nombres, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NuevoRevisor(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nombres {
		r.Olvidar()
		hs, err := r.Revisar(n)
		if err != nil {
			t.Fatal(err)
		}
		if historicas[n] {
			continue
		}
		for _, h := range hs {
			// Ya estaba aplicada en producción cuando se empezó a mirar REFERENCES: no se edita.
			if n == "20261231373000_borrado_de_textos.sql" && strings.Contains(h.Detalle, "con REFERENCES") {
				continue
			}
			if h.SinJustificar() {
				t.Errorf("%s\n\tHazla en dos versiones (expandir y contraer), o justifica encima de la sentencia con `-- jighub:compatible: <por qué>` o `-- jighub:corte: <por qué>`.", h)
			}
		}
	}
}

// En un proyecto alojado org_id es una columna como otra: borrarla o cambiarla se avisa; añadirla con valor por omisión, no.
func TestPeligrosConColumnasOrgID(t *testing.T) {
	for _, c := range []struct {
		sql  string
		want int
	}{
		{"ALTER TABLE facturas DROP COLUMN org_id;", 1},
		{"ALTER TABLE facturas ALTER COLUMN org_id TYPE text;", 1},
		{"DROP TABLE org_id_map;", 1},
		{"ALTER TABLE facturas ADD COLUMN org_id uuid NOT NULL;", 1},
		{"ALTER TABLE facturas ADD COLUMN org_id uuid;", 0},
	} {
		if got := Suelto().Peligros("m.sql", c.sql); len(got) != c.want {
			t.Errorf("%s: %v, se esperaban %d avisos", c.sql, got, c.want)
		}
	}
}
