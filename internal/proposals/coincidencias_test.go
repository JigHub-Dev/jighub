package proposals_test

import (
	"slices"
	"testing"

	"jighub/internal/proposals"
)

// Dos abiertas que tocan el mismo archivo se nombran la una a la otra; `ruta:` las encuentra por archivo o por carpeta.
func TestCoincidenciasYBuscarPorRuta(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	open := func(title, path string) proposals.Proposal {
		t.Helper()
		pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: title, Files: []proposals.FileInput{{Path: path, Content: []byte("// " + title + "\n")}}})
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	one, two, other := open("uno", "lib/util.go"), open("dos", "lib/util.go"), open("tres", "main.go")

	got, more, err := svc.Overlaps(ctx, one)
	if err != nil || more || len(got) != 1 || got[0].Number != two.Number || !slices.Equal(got[0].Files, []string{"lib/util.go"}) {
		t.Fatalf("coincidencias de la primera: %+v %v %v", got, more, err)
	}
	if got, _, err := svc.Overlaps(ctx, other); err != nil || len(got) != 0 {
		t.Fatalf("la que toca otra cosa no coincide: %+v %v", got, err)
	}

	found := func(q string) []int {
		t.Helper()
		res, err := svc.Search(ctx, p, proposals.ParseQuery(q))
		if err != nil {
			t.Fatal(err)
		}
		var ns []int
		for _, x := range res.Items {
			ns = append(ns, x.Number)
		}
		slices.Sort(ns)
		return ns
	}
	for q, want := range map[string][]int{
		"ruta:lib/util.go":  {one.Number, two.Number},
		"ruta:lib/":         {one.Number, two.Number},
		"path:main.go":      {other.Number},
		"ruta:li":           nil,
		"ruta:no/existe.go": nil,
	} {
		if got := found(q); !slices.Equal(got, want) {
			t.Errorf("%q: %v, se esperaba %v", q, got, want)
		}
	}

	if err := svc.Close(ctx, p, ana, two.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	if got, _, err := svc.Overlaps(ctx, one); err != nil || len(got) != 0 {
		t.Fatalf("la cerrada ya no coincide: %+v %v", got, err)
	}
}
