package lenguajes

import "testing"

func TestAtributosDeLinguist(t *testing.T) {
	a := LeerAtributos([]byte("# x\n* text=auto\nexterno/** linguist-vendored\n*.gen.go linguist-generated=true\n*.h linguist-language=c++\n" +
		"*.md linguist-detectable\nexterno/mio.go -linguist-vendored\n*.tpl linguist-language=noexiste\ndocs/ linguist-documentation\n"))
	for ruta, want := range map[string]string{
		"externo/x.go": "", "a/b.gen.go": "", "a/b.h": "C++", "README.md": "Markdown", "externo/mio.go": "Go", "main.go": "Go",
		"vendor/x.h": "",
	} {
		got, cuenta := a.Clasificar(ruta, ruta, 10)
		if got != want || cuenta != (want != "") {
			t.Errorf("%s: %q %v", ruta, got, cuenta)
		}
	}
	if len(a.Avisos) != 2 || a.Avisos[0].Linea != 8 || a.Avisos[1].Linea != 9 {
		t.Fatalf("%+v", a.Avisos)
	}
	if got, ok := (Atributos{}).Clasificar("main.go", "main.go", 3); got != "Go" || !ok {
		t.Fatal(got, ok)
	}
}
