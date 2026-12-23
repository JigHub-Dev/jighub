package issues_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/issues"
)

// Importar un issue con dos etiquetas de un grupo exclusivo las deja las dos, también al volver a importar, y la búsqueda que
// dan renombrar y fusionar lo encuentra.
func TestImportKeepsTwoOfAGroup(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	at := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	in := issues.ImportInput{Source: "gitlab.com/acme/app", SourceNumber: 1, SourceUpdated: at, Title: "Del origen", Author: "gitlab:octo", Open: true, CreatedAt: at, By: "ana",
		Labels: []issues.ImportLabel{{Name: "prio::alta", Color: "2563eb"}, {Name: "prio::baja", Color: "2563eb"}}}
	first, err := e.svc.Import(ctx, e.cp, in)
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		i, err := e.svc.Load(ctx, e.cp, first.Number)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range i.Labels {
			got = append(got, l.Name)
		}
		slices.Sort(got)
		if !slices.Equal(got, []string{"prio::alta", "prio::baja"}) {
			t.Fatalf("%s: %v", when, got)
		}
	}
	check("al importar")
	in.SourceUpdated = at.Add(time.Hour)
	if _, err := e.svc.Import(ctx, e.cp, in); err != nil {
		t.Fatal(err)
	}
	check("al volver a importar")
	res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("etiqueta:prio::alta etiqueta:prio::baja"))
	if err != nil || res.Total != 1 {
		t.Fatalf("búsqueda: %+v %v", res, err)
	}
}
