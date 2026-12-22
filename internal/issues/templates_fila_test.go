package issues_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
)

// Dos filas con el mismo nombre en jigd (un proyecto borrado y otro creado después) no comparten las plantillas guardadas.
func TestTemplateCatalogIsPerProjectRow(t *testing.T) {
	jd := jigdtest.Start(t)
	const dir = ".jighub/ISSUE_TEMPLATE/"
	jd.Create("repetido", map[string]string{dir + "secreta.md": "solo del primero\n"})
	client := jigd.New(jd.Socket)
	load := func(p store.Project) int {
		t.Helper()
		cat, err := issues.LoadCatalog(context.Background(), client, p)
		if err != nil {
			t.Fatal(err)
		}
		return len(cat.Templates)
	}
	first := store.Project{ID: uuid.New(), JigdProject: "repetido"}
	if n := load(first); n != 1 {
		t.Fatalf("primera fila: %d", n)
	}
	jd.Land("repetido", "", "otra plantilla", map[string]string{dir + "nueva.md": "de ahora\n"})
	if n := load(store.Project{ID: uuid.New(), JigdProject: "repetido"}); n != 2 {
		t.Fatalf("la otra fila lee lo suyo: %d", n)
	}
	if n := load(first); n != 1 {
		t.Fatalf("dentro del TTL la primera sigue con lo guardado: %d", n)
	}
}
