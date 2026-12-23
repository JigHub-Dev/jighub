package api

import (
	"slices"
	"testing"

	"jighub/internal/issues"
)

// Una plantilla que no vale dice cuáles hay.
func TestElNoDeUnaPlantillaDiceCualesHay(t *testing.T) {
	d := templateField(issues.Catalog{Templates: []issues.Template{{Slug: "fallo"}, {Slug: "idea"}}})
	if d.Field != "template" || !slices.Equal(d.Allowed, []string{"fallo", "idea"}) {
		t.Errorf("%+v", d)
	}
}

// El «no» de un campo dice su id, la etiqueta que se ve en la web y, si se elige, las opciones.
func TestElNoDeUnCampoDiceCualEsYQueAdmite(t *testing.T) {
	tpl := issues.Template{Fields: []issues.Field{
		{Type: issues.FieldTextarea, ID: "que-paso", Label: "Qué pasó", Required: true},
		{Type: issues.FieldDropdown, ID: "gravedad", Label: "Gravedad", Options: []string{"Poca", "Mucha"}},
	}}
	got := fieldProblems(tpl, []string{"gravedad", "que-paso"}, map[string]string{"gravedad": "Elige una.", "que-paso": "Este campo es obligatorio."})
	want := "`fields.gravedad` («Gravedad»): Elige una. Opciones: Poca | Mucha. `fields.que-paso` («Qué pasó»): Este campo es obligatorio."
	if got != want {
		t.Errorf("%q", got)
	}
}
