package boards

import (
	"testing"

	"github.com/google/uuid"
)

func TestArrivalIn(t *testing.T) {
	field, done, todo, project := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	item := func(state string, option uuid.UUID, draft bool) Item {
		return Item{ID: uuid.New(), ProjectID: project, State: state, Draft: draft, Values: map[uuid.UUID]Value{field: {OptionID: option}}}
	}
	moving, there, closed, draft := item("open", todo, false), item("open", done, false), item("closed", todo, false), item("open", todo, true)
	items := []Item{moving, there, closed, draft}
	if a, ok := arrivalIn(items, moving.ID, field, done); !ok || a.Project != project || a.Option != done {
		t.Errorf("llega: %+v %v", a, ok)
	}
	for name, id := range map[string]uuid.UUID{"ya estaba": there.ID, "cerrado": closed.ID, "borrador": draft.ID, "no se ve": uuid.New()} {
		if _, ok := arrivalIn(items, id, field, done); ok {
			t.Errorf("%s no debería cerrar", name)
		}
	}
}

func TestCloseNotice(t *testing.T) {
	o := BulkOutcome{Done: 1, Failed: []BulkFailure{{Ref: "web#3", Why: "sin permiso"}}}
	if got := o.CloseNotice(); got != "Cerré el issue. web#3 sigue abierto: sin permiso." {
		t.Error(got)
	}
}
