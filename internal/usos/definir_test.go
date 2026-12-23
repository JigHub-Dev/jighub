package usos

import (
	"slices"
	"testing"
)

// External dice qué nombres de un archivo vienen de fuera: ni la biblioteca del lenguaje ni las rutas del propio proyecto.
func TestNombresDeFuera(t *testing.T) {
	for _, c := range []struct {
		file, src string
		want, not []string
	}{
		{"a.go", "package a\n\nimport (\n\t\"fmt\"\n\tr \"example.com/lib/rng\"\n\t\"example.com/lib/yaml.v3\"\n)\n\nfunc f(x T) {\n\tfmt.Println(r.Parse(), yaml.Marshal(x.Campo))\n}\n",
			[]string{"Parse", "Marshal"}, []string{"Println", "Campo", "f"}},
		// El paquete no se llama como su ruta: lo escrito detrás de un nombre sin declarar también vale, menos lo de la estándar.
		{"b.go", "package a\n\nimport (\n\t\"go/ast\"\n\t\"example.com/lib/otro-nombre\"\n)\n\nfunc f() { ast.Walk(nil, nil); paquete.Hacer() }\n",
			[]string{"Hacer"}, []string{"Walk"}},
		{"a.ts", "import def, { parse as p } from '@acme/lib'\nimport * as ns from 'otra'\nimport { local } from './local'\nimport { join } from 'node:path'\np(); ns.decode(); local(); join()\n",
			[]string{"def", "p", "decode"}, []string{"local", "join"}},
		{"a.py", "import os\nimport mylib.text as t\nfrom otra import cosa as c\nfrom .local import mio\nt.parse(os.getcwd())\n",
			[]string{"parse", "c"}, []string{"getcwd", "mio"}},
		{"src/main.rs", "use std::fs::read;\nuse crate::mio::propio;\nuse ml::text::{self, parse};\nfn main() { text::other(); parse(); }\n",
			[]string{"parse", "text", "other"}, []string{"read", "propio", "main"}},
		{"a.sh", "source x\nx.parse\n", nil, []string{"parse"}},
	} {
		got := External(c.file, c.src)
		for _, n := range c.want {
			if !slices.Contains(got, n) {
				t.Errorf("%s: falta %q en %v", c.file, n, got)
			}
		}
		for _, n := range c.not {
			if slices.Contains(got, n) {
				t.Errorf("%s: sobra %q en %v", c.file, n, got)
			}
		}
	}
}

// Una importación con alias cambia el nombre: se pregunta en el origen por el suyo, y la línea de la importación cuenta.
func TestNombreEnElOrigen(t *testing.T) {
	for _, c := range []struct {
		family, src, name, orig string
		line                    int
	}{
		{famJS, "import {\n  parse as p,\n} from '@acme/lib'\np()\n", "p", "parse", 2},
		{famPython, "from mylib.text import (\n    parse as p,\n)\np()\n", "p", "parse", 2},
		{famRust, "use ml::text::{\n    parse as p,\n};\n", "p", "parse", 2},
	} {
		names, lines := brought(c.family, c.src, c.name)
		if !slices.Contains(names, c.orig) || !slices.Contains(lines, c.line) {
			t.Errorf("%s: %v %v", c.family, names, lines)
		}
	}
	// Un método con el mismo nombre no estorba a la definición segura del mismo proyecto.
	a := Definition{Certainty: Sure, Package: "x"}
	b := Definition{Certainty: Maybe, Package: "x"}
	b.Def.Scope = "T"
	if got := ranked([]Definition{b, a}); len(got) != 1 || got[0].Certainty != Sure {
		t.Errorf("ruido de métodos: %+v", got)
	}
}
