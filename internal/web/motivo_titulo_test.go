package web

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

type titlesStore struct {
	store.Querier
	rows  []store.ListProposalTitlesRow
	calls int
}

func (f *titlesStore) ListProposalTitles(context.Context, store.ListProposalTitlesParams) ([]store.ListProposalTitlesRow, error) {
	f.calls++
	return f.rows, nil
}

// Las marcas sin título preguntan si el proyecto es copia de otro: aquí no lo es.
func (f *titlesStore) GetProjectByID(context.Context, uuid.UUID) (store.Project, error) {
	return store.Project{}, nil
}

func TestTitleMotives(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	q := &titlesStore{rows: []store.ListProposalTitlesRow{
		{ProjectID: a, Number: 2, Title: "Saludo", Token: "0123456789ab"},
		{ProjectID: a, Number: 3, Title: "Ajena"}, // la #3 existe aquí, pero la marca del motivo no es suya
		{ProjectID: b, Number: 2, Title: "Otra", Token: "ba9876543210"},
	}}
	s := &Server{q: q}

	const merged = "Unir [jh-0123456789ab] (propuesta #2 de @ana, unida por @beto)"
	cases := []struct{ in, want string }{
		{merged, "Saludo · de la propuesta #2"},
		{merged + " (injerto de propuesta/2-r1@4)", "Saludo · de la propuesta #2"},
		{"reparado tras la reversión @7: " + merged, "Saludo · reparado tras la reversión @7: " + merged},
		{"Copia de prueba [jh-0123456789ab] (propuesta #2, versión 1)", "Saludo · Copia de prueba [jh-0123456789ab] (propuesta #2, versión 1)"},
		{"Propuesta #2", "Propuesta #2: Saludo"},
		// Los anteriores ya llevan el título escrito.
		{"Saludo [jh-0123456789ab] (propuesta #2 de @ana)", "Saludo [jh-0123456789ab] (propuesta #2 de @ana)"},
		{"arregla lo de la propuesta #2", "arregla lo de la propuesta #2"},
		// En los listados sale la primera línea útil, sin avales ni correos.
		{"jig 300\n\nCo-Authored-By: Claude <noreply@ejemplo.test>", "jig 300"},
		// Sin una marca de este proyecto que ate el cambio a esa propuesta no hay título: un derivado trae los motivos de su
		// original y un motivo de unión se puede escribir a mano.
		{"Unir [jh-0123456789ab] (propuesta #3 de @ana)", "Unir [jh-0123456789ab] (propuesta #3 de @ana)"},
		{"Unir [jh-ffffffffffff] (propuesta #2 de @ana)", "Unir [jh-ffffffffffff] (propuesta #2 de @ana)"},
		{"Unir [jh-ba9876543210] (propuesta #2 de @ana)", "Unir [jh-ba9876543210] (propuesta #2 de @ana)"},
	}
	texts := make([]string, len(cases))
	motives := make([]*string, len(cases))
	for i, c := range cases {
		texts[i], motives[i] = c.in, &texts[i]
	}
	s.titleMotives(context.Background(), a, motives...)
	for i, c := range cases {
		if texts[i] != c.want {
			t.Errorf("%q: %q, se esperaba %q", c.in, texts[i], c.want)
		}
	}
	if q.calls != 1 {
		t.Errorf("consultas: %d, se esperaba una para toda la lista", q.calls)
	}

	plain := "sin propuesta"
	s.titleMotives(context.Background(), a, &plain)
	if q.calls != 1 {
		t.Errorf("sin propuesta a la vista no se consulta: %d", q.calls)
	}
}
