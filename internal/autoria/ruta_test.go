package autoria_test

import (
	"context"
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
