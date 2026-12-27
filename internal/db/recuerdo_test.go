package db

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"testing"

	"jighub/migrations"
)

func TestOnceRecuerdaHastaQueAlgoCambia(t *testing.T) {
	asked := 0
	ask := func() (int, error) { asked++; return asked, nil }
	ctx := Remember(context.Background())
	for _, want := range []int{1, 1} {
		if got, _ := Once(ctx, "x", 1, ask); got != want {
			t.Fatalf("Once = %d, quería %d", got, want)
		}
	}
	memoria(ctx).olvidar()
	if got, _ := Once(ctx, "x", 1, ask); got != 2 {
		t.Fatalf("tras escribir hay que volver a preguntar, contestó %d", got)
	}
	if got, _ := Once(Forgetful(ctx), "x", 1, ask); got != 3 {
		t.Fatalf("sin recuerdo se pregunta siempre, contestó %d", got)
	}
	if got, _ := Once(Remember(context.Background()), "x", 1, ask); got != 4 {
		t.Fatalf("otra petición no hereda nada, contestó %d", got)
	}
}

func TestCambia(t *testing.T) {
	for sql, want := range map[string]bool{
		"-- name: A :one\nSELECT 1":                      false,
		"(SELECT 1) UNION ALL (SELECT 2)":                false,
		"SELECT set_config('jighub.org_id', $1, false)":  false,
		"SELECT u.updated_at, u.delete_at FROM users u":  false,
		"-- name: B :exec\nUPDATE users SET handle = $1": true,
		"WITH d AS (DELETE FROM sessions) SELECT 1":      true,
		"SELECT pg_advisory_xact_lock($1)":               true,
		"SELECT jighub_traspasar_proyecto($1, $2)":       true,
		"SELECT id FROM users WHERE id = $1 FOR UPDATE":  true,
		"commit": true,
	} {
		if cambia(sql) != want {
			t.Errorf("cambia(%q) = %v", sql, !want)
		}
	}
}

// Lo guardado de cambia tiene tope aunque lleguen sentencias armadas al vuelo, y pasado el tope sigue contestando bien.
func TestCambiaNoGuardaSinTope(t *testing.T) {
	for i := range cambianTope + 50 {
		if cambia(fmt.Sprintf("SELECT %d", i)) || !cambia(fmt.Sprintf("DELETE FROM t WHERE i = %d", i)) {
			t.Fatalf("sentencia %d mal contestada", i)
		}
	}
	n := 0
	cambian.Range(func(any, any) bool { n++; return true })
	if n > cambianTope {
		t.Errorf("guardadas %d, el tope es %d", n, cambianTope)
	}
}

// Una función nueva que escriba y se llame desde un SELECT dejaría respuestas viejas dentro de su petición.
func TestFuncionesQueEscriben(t *testing.T) {
	create := regexp.MustCompile(`(?is)CREATE (?:OR REPLACE )?FUNCTION\s+(\w+)\s*\(`)
	quoted := regexp.MustCompile(`(?s)\$(\w*)\$`)
	writes := regexp.MustCompile(`(?i)\b(INSERT\s+INTO|DELETE\s+FROM|UPDATE\s+\w+(\s+(AS\s+)?\w+)?\s+SET)\b`)
	trigger := regexp.MustCompile(`(?i)RETURNS\s+trigger`)
	files, _ := fs.Glob(migrations.FS, "*.sql")
	for _, f := range files {
		b, _ := fs.ReadFile(migrations.FS, f)
		s := string(b)
		for _, m := range create.FindAllStringSubmatchIndex(s, -1) {
			rest := s[m[1]:]
			open := quoted.FindStringIndex(rest)
			if open == nil {
				continue
			}
			tag, body := rest[open[0]:open[1]], rest[open[1]:]
			end := regexp.MustCompile(regexp.QuoteMeta(tag)).FindStringIndex(body)
			name := s[m[2]:m[3]]
			if end == nil || trigger.MatchString(rest[:open[0]]) || !writes.MatchString(body[:end[0]]) {
				continue
			}
			if !slices.Contains(funcionesQueEscriben, name) {
				t.Errorf("%s: %s escribe: ponla en funcionesQueEscriben (recuerdo.go)", f, name)
			}
		}
	}
}
