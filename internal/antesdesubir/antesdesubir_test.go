package antesdesubir

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/releases"
)

type falso struct {
	files []jigd.FileDiff
	text  map[uint64]map[string]string
	err   error
}

func (f falso) DiffRange(context.Context, string, uint64, uint64, string, bool) (jigd.Diff, error) {
	return jigd.Diff{Files: f.files}, f.err
}

func (f falso) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	s, ok := f.text[tx][path]
	if !ok {
		return nil, jigd.CatInfo{}, errors.New("no está")
	}
	return []byte(s), jigd.CatInfo{}, nil
}

func TestLook(t *testing.T) {
	jig := falso{
		files: []jigd.FileDiff{
			{Path: "db/migrations/002_quita.sql", Op: "add"},
			{Path: "db/migrations/001_tabla.sql", Op: "modify"},
			{Path: ".env.example", Op: "modify"},
			{Path: "Dockerfile", Op: "modify"},
			{Path: "internal/x/testdata/migrations/9.sql", Op: "add"},
			{Path: "internal/migrate/migrate.go", Op: "modify"},
		},
		text: map[uint64]map[string]string{
			5: {".env.example": "VIEJA=1\nSIGUE=x\n"},
			9: {".env.example": "SIGUE=y\nSMTP_HOST=secreto\n# OPCIONAL=1\n", "db/migrations/002_quita.sql": "ALTER TABLE users DROP COLUMN name;\n"},
		},
	}
	tasks := []releases.TaskGroup{{Items: []releases.Item{
		{Tx: 7, Motive: "api nueva", Labels: []string{"Incompatible"}},
		{Tx: 8, Motive: "feat(api)!: otra forma"},
		{Tx: 9, Motive: "arregla lo que rompe el menú"},
	}}}
	n := Look(context.Background(), jig, "p", 5, 9, tasks)
	if n.Partial || len(n.Migrations) != 2 || n.Migrations[0].Change != "cambiada" || n.Migrations[1].Change != "nueva" || len(n.Migrations[1].Warnings) != 1 {
		t.Fatalf("migraciones: %+v", n)
	}
	if len(n.Settings) != 1 || !slices.Equal(n.Settings[0].Added, []string{"OPCIONAL", "SMTP_HOST"}) || !slices.Equal(n.Settings[0].Removed, []string{"VIEJA"}) {
		t.Fatalf("ajustes: %+v", n.Settings)
	}
	if !slices.Equal(n.RunFiles, []string{"Dockerfile"}) || len(n.Breaking) != 2 {
		t.Fatalf("lo demás: %+v", n)
	}
	if md := n.Markdown(false); !strings.Contains(md, "users.name") || strings.Contains(md, "secreto") {
		t.Fatal(md)
	}
}

func TestLookSinPoderMirar(t *testing.T) {
	if n := Look(context.Background(), falso{err: errors.New("caído")}, "p", 1, 2, nil); !n.Partial || n.Markdown(false) == "" {
		t.Fatalf("%+v", n)
	}
	if n := Look(context.Background(), falso{}, "p", 0, 2, nil); !n.Empty() || n.Partial || n.Markdown(false) != "" {
		t.Fatalf("%+v", n)
	}
}
