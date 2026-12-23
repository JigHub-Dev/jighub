package deps

import (
	"context"
	"slices"
	"testing"
)

// La revisión de un cambio: lo nuevo, lo quitado y lo que cambia de versión; lo que no se puede leer se dice.
func TestRevisionDeDependencias(t *testing.T) {
	before := "module example.com/app\n\nrequire (\n\texample.com/cambia v1.0.0\n\texample.com/quitado v1.0.0\n\texample.com/igual v1.0.0\n)\n"
	after := "module example.com/app\n\nrequire (\n\texample.com/cambia v1.1.0\n\texample.com/igual v1.0.0\n\texample.com/nuevo v0.3.0\n)\n"
	res, err := (&Service{}).Review(context.Background(), []ReviewSide{
		{Path: "go.mod", Before: []byte(before), After: []byte(after)},
		{Path: "web/package-lock.json", After: []byte("{roto")},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Files, []string{"go.mod"}) || !slices.Equal(res.Unread, []string{"web/package-lock.json"}) {
		t.Fatalf("archivos %v, sin leer %v", res.Files, res.Unread)
	}
	got := map[string][2]int{}
	for _, b := range res.Changes {
		got[b.Name] = [2]int{len(b.From), len(b.To)}
		if len(b.Added)+len(b.Fixed) != 0 {
			t.Errorf("sin pedir fallos salieron en %s", b.Name)
		}
	}
	want := map[string][2]int{"example.com/cambia": {1, 1}, "example.com/quitado": {1, 0}, "example.com/nuevo": {0, 1}}
	if len(got) != len(want) {
		t.Fatalf("cambios: %v", got)
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: %v, quería %v", name, got[name], w)
		}
	}
}
