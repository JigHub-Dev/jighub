package md

import "testing"

func TestApartadosDelTexto(t *testing.T) {
	src := "# Guía\n\nintro\n\n## Instalar ##\n\n```sh\n# no es un apartado\n```\n\n### En Linux\nx\n\n## Operación\ny\n\n## Instalar\nz\n"
	all := SourceSections(src)
	if len(all) != 5 {
		t.Fatalf("%+v", all)
	}
	if got := src[all[1].Start:all[1].End]; got != "## Instalar ##\n\n```sh\n# no es un apartado\n```\n\n### En Linux\nx\n\n" {
		t.Errorf("%q", got)
	}
	if got := FindSection(all, "#operacion"); len(got) != 1 || got[0].Title != "Operación" {
		t.Errorf("por ancla y sin tildes: %+v", got)
	}
	if got := FindSection(all, "Instalar"); len(got) != 2 {
		t.Errorf("dos iguales: %+v", got)
	}
	if got := FindSection(all, "instalar-1"); len(got) != 1 || got[0].Start != all[4].Start {
		t.Errorf("el segundo: %+v", got)
	}
	if got := FindSection(all, "nada"); got != nil {
		t.Errorf("%+v", got)
	}
}
