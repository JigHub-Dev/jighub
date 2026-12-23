package deps

import (
	"fmt"
	"strings"
	"testing"
)

// Cada forma de pedir un paquete entra una vez y hasta el tope: lo repetido no gasta sitio y lo que no cabe se dice.
func TestTopesDeLoDeclaradoEnElMapa(t *testing.T) {
	decl := func(name, spec string) Declared {
		return Declared{Ecosystem: "npm", Name: name, Declaration: Declaration{Manifest: "package.json", Spec: spec}}
	}
	for _, c := range []struct {
		title string
		room  int
		in    []Declared
		kept  int
		fits  bool
	}{
		{"sin sitio", 0, []Declared{decl("a", "1")}, 0, false},
		{"lo repetido no gasta", 2, []Declared{decl("a", "1"), decl("a", "1"), decl("b", "1")}, 2, true},
		{"otra forma de pedirlo sí", 2, []Declared{decl("a", "1"), decl("a", "2"), decl("a", "3")}, 2, false},
		{"repetido con el tope lleno", 1, []Declared{decl("a", "1"), decl("a", "1")}, 1, true},
	} {
		d, fits := declarations{room: c.room}, true
		for _, x := range c.in {
			fits = d.add(x) && fits
		}
		if len(d.list) != c.kept || fits != c.fits {
			t.Errorf("%s: %d apuntadas, cabía %v", c.title, len(d.list), fits)
		}
	}
}

// El nombre que publica un manifiesto es ajeno: uno que la base no admite no puede tirar el mapa de la organización.
func TestNombrePublicadoQueSePuedeBuscar(t *testing.T) {
	for _, c := range []struct {
		name string
		yes  bool
	}{
		{"example.com/lib", true},
		{"", false},
		{"a\x00b", false},
		{"a\xffb", false},
		{strings.Repeat("a", maxName+1), false},
	} {
		if got := publishedName(c.name); got != c.yes {
			t.Errorf("%q: %v", c.name, got)
		}
	}
}

// Las versiones distintas no crecen sin fin: ni las formas de un proyecto ni las filas entre todos.
func TestTopesDeLasVersionesDistintas(t *testing.T) {
	for _, c := range []struct {
		title                    string
		projects, packages, each int
		divergences, uses        int
		more                     bool
	}{
		{"cabe todo", 2, 3, 1, 3, 2, false},
		{"un proyecto lo pide de mil formas", 2, 1, 1000, 1, 2 * maxMapSpecs, true},
		{"demasiados paquetes", 2, MaxMapVersions + 5, 1, MaxMapVersions, 2, true},
		{"demasiadas filas", 100, MaxMapSpecUses/100 + 5, 1, MaxMapSpecUses / 100, 100, true},
	} {
		members := make([]MapMember, c.projects)
		declared := make([][]Declared, c.projects)
		for i := range members {
			members[i].Name = fmt.Sprintf("p%03d", i)
			for p := range c.packages {
				for s := range c.each {
					declared[i] = append(declared[i], Declared{Ecosystem: "npm", Name: fmt.Sprintf("x%04d", p),
						Declaration: Declaration{Manifest: "package.json", Spec: fmt.Sprintf("%d.%d.0", i, s)}})
				}
			}
		}
		got, more := divergences(members, declared)
		if len(got) != c.divergences || more != c.more {
			t.Errorf("%s: %d paquetes, more %v", c.title, len(got), more)
			continue
		}
		if len(got[0].Uses) != c.uses {
			t.Errorf("%s: %d filas en el primero", c.title, len(got[0].Uses))
		}
	}
}

// Las importaciones de un archivo salen una vez y hasta el tope, también las de Go.
func TestTopesDeLasImportacionesDeUnArchivo(t *testing.T) {
	var many strings.Builder
	for i := range maxSpecsPerFile + 50 {
		fmt.Fprintf(&many, "\t_ \"example.com/p%d\"\n", i)
	}
	for _, c := range []struct {
		title, file, src string
		want             int
	}{
		{"Go repetidas", "a.go", "package a\nimport (\n" + strings.Repeat("\t_ \"a.com/x\"\n", 2000) + ")\n", 1},
		{"Go de más", "a.go", "package a\nimport (\n" + many.String() + ")\n", maxSpecsPerFile},
		{"Python en una línea", "a.py", "import " + strings.Repeat("os, ", 5000) + "sys\n", 2},
	} {
		if got := importsOf(c.file, []byte(c.src)); len(got) != c.want {
			t.Errorf("%s: %d", c.title, len(got))
		}
	}
}
