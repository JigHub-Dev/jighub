package deps

import "testing"

func TestJoinDeclaradoYBloqueado(t *testing.T) {
	yes, no := true, false
	pkgs := []Package{
		{Ecosystem: "npm", Name: "a", Version: "1.0.0", Path: "package-lock.json", Direct: &no},
		{Ecosystem: "npm", Name: "a", Version: "2.0.0", Path: "package-lock.json", Direct: &yes},
		{Ecosystem: "npm", Name: "a", Version: "3.0.0", Path: "otro/package-lock.json"},
	}
	got := Join(pkgs, []Declared{
		{Ecosystem: "npm", Name: "a", Declaration: Declaration{Manifest: "web/package.json", Spec: "^2"}},
		{Ecosystem: "npm", Name: "a", Declaration: Declaration{Manifest: "otro/package.json", Spec: "^3"}},
		{Ecosystem: "npm", Name: "solo", Declaration: Declaration{Manifest: "web/package.json", Spec: "^1", Dev: true}},
	})
	if len(got) != 4 {
		t.Fatalf("%+v", got)
	}
	by := map[string]Listed{}
	for _, l := range got {
		by[l.Name+"@"+l.Version] = l
	}
	// La del bloqueo de arriba que consta directa; la de su propia carpeta; y la que no está en ningún bloqueo.
	if len(by["a@1.0.0"].Declared) != 0 || len(by["a@2.0.0"].Declared) != 1 || by["a@3.0.0"].Declared[0].Spec != "^3" {
		t.Errorf("%+v", got)
	}
	solo := by["solo@"]
	if solo.Path != "web/package.json" || !Yes(solo.Dev) || !solo.DeclaredIn("web/package.json") {
		t.Errorf("solo declarado: %+v", solo)
	}
}
