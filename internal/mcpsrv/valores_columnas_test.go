package mcpsrv

import (
	"reflect"
	"strings"
	"testing"

	"jighub/internal/boards"
)

// Los parámetros de columnas de un tablero dicen todas las integradas que admiten.
func TestLasColumnasDeTableroSeDicen(t *testing.T) {
	sorts, groups := boards.SortNames(nil), boards.GroupNames(nil)
	for _, p := range []struct {
		in    any
		field string
		keys  []string
	}{{boardItemsInput{}, "Sort", sorts}, {boardViewEditInput{}, "Sort", sorts}, {boardViewEditInput{}, "Group", groups}} {
		f, ok := reflect.TypeOf(p.in).FieldByName(p.field)
		if !ok {
			t.Fatalf("falta %s", p.field)
		}
		desc := f.Tag.Get("jsonschema")
		for _, k := range p.keys {
			if !strings.Contains(desc, k) {
				t.Errorf("%T.%s no dice %q: %s", p.in, p.field, k, desc)
			}
		}
	}
}
