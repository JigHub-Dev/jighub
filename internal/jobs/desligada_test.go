package jobs

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

type oneRow struct {
	store.Querier
	row store.Project
}

func (o oneRow) GetProjectByID(context.Context, uuid.UUID) (store.Project, error) { return o.row, nil }

// Para los trabajos que leen de jig, una fila en duda o desligada no existe.
func TestLosTrabajosNoVenFilasEnDudaNiDesligadas(t *testing.T) {
	doubt, old := int64(5), "web"
	for name, c := range map[string]struct {
		row  store.Project
		seen bool
	}{
		"normal":    {store.Project{JigdProject: "web"}, true},
		"en duda":   {store.Project{JigdProject: "web", JigdDoubtMs: &doubt}, false},
		"desligada": {store.Project{JigdProject: "reemplazado-x", JigdUnlinkedName: &old}, false},
	} {
		_, err := settled{oneRow{row: c.row}}.GetProjectByID(context.Background(), uuid.Nil)
		if c.seen != (err == nil) || !c.seen && !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
