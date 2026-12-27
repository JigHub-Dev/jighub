package autoria_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/autoria"
	"jighub/internal/dbtest"

	"github.com/google/uuid"
)

// Sin cambios no hay a quién preguntar, y la consulta vale contra el esquema.
func TestPathAuthorsVacio(t *testing.T) {
	pool := dbtest.Pool(t)
	got, err := autoria.PathAuthors(context.Background(), pool, uuid.New(), "src", 10)
	if err != nil || len(got) != 0 {
		t.Errorf("%v %v", got, err)
	}
}

// Quien trabajó en el archivo con su nombre anterior cuenta, y su enlace apunta a aquel nombre.
func TestMergeAuthorsSumaLosNombresAnteriores(t *testing.T) {
	now := []autoria.PathAuthor{{Agent: "luis", Changes: 2, LastTx: 9}}
	got := autoria.MergeAuthors(now, []autoria.PathAuthor{{Agent: "ana", Changes: 3, LastTx: 4}, {Agent: "luis", Changes: 2, LastTx: 3}}, "viejo.go")
	want := []autoria.PathAuthor{{Agent: "luis", Changes: 4, LastTx: 9}, {Agent: "ana", Changes: 3, LastTx: 4, Path: "viejo.go"}}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
}
