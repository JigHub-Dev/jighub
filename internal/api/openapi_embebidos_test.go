package api

import (
	"reflect"
	"slices"
	"testing"
)

// Los campos de una estructura embebida no exportada viajan en el JSON, así que tienen que estar en la especificación.
func TestOpenAPICamposEmbebidos(t *testing.T) {
	b := &builder{comps: map[string]*Schema{}}
	for typ, want := range map[reflect.Type][]string{
		reflect.TypeOf(boardDetailJSON{}):  {"number", "title", "fields"},
		reflect.TypeOf(changeDetailJSON{}): {"tx", "motive", "changed_files"},
		reflect.TypeOf(globalIssueJSON{}):  {"number", "org"},
	} {
		var got []string
		for _, f := range b.fields(typ) {
			got = append(got, f.Name)
		}
		for _, name := range want {
			if !slices.Contains(got, name) {
				t.Errorf("%s no tiene %q: %v", typ.Name(), name, got)
			}
		}
	}
}
