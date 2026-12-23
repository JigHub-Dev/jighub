package usos

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"jighub/internal/symbols"
)

// De un tsconfig solo cuentan los alias que llevan a un paquete, también heredados con extends, y las líneas no se mueven.
func TestAliasDeTsconfig(t *testing.T) {
	files := map[string]string{
		"web/tsconfig.json": `{ // de la web
  "extends": "../tsconfig.base", /* la base */
  "include": ["src/**/*",],
}`,
		"tsconfig.base.json": `{"compilerOptions":{"paths":{
  "react": ["./node_modules/preact/compat"],
  "@ds/*": ["./node_modules/@acme/ds/src/*"],
  "@/*": ["./src/*"],
  "tipos": ["./node_modules/@types/tipos"],
}}}`,
	}
	read := func(p string) (string, bool) { s, ok := files[p]; return s, ok }
	left := tsconfigChain
	paths, ok := tsPaths("web/tsconfig.json", read, &left)
	if !ok {
		t.Fatal("no se siguió extends")
	}
	aliases := packageAliases(paths)
	if len(aliases) != 2 {
		t.Fatalf("alias a paquetes: %v", aliases)
	}
	src := "import { h } from 'react'\nimport Boton from '@ds/boton'\nimport x from '@/x'\n"
	got := unalias("web/src/a.ts", src, aliases)
	want := "import { h } from 'preact/compat'\nimport Boton from '@acme/ds/src/boton'\nimport x from '@/x'\n"
	if got != want {
		t.Errorf("reescrito:\n%s", got)
	}
	if !json.Valid(symbols.JSONC(`{"a":"// no es comentario", "b":[1,2,],}`)) || !strings.Contains(string(symbols.JSONC(`{"a":"/*x*/"}`)), "/*x*/") {
		t.Error("jsonc toca las cadenas")
	}
	// Un extends circular se corta solo.
	files["a.json"] = `{"extends":"./a"}`
	left = tsconfigChain
	if _, ok := tsPaths("a.json", read, &left); ok || left != 0 {
		t.Errorf("círculo: %v %d", ok, left)
	}
}

// En un proyecto de fuera, lo importado por un alias cuenta como importado del paquete y las líneas salen como están escritas.
func TestUsosPorAliasDeTsconfig(t *testing.T) {
	aliases := tsProject{"web": {{from: "@ds/*", to: "@acme/ds/src/*"}}, "web/suelta": nil}
	if !aliases.reach([]string{"@acme/ds"}) || aliases.reach([]string{"react"}) {
		t.Errorf("reach: %v", aliases)
	}
	if !(tsProject{".": {{from: "@x/*", to: "@acme/*"}}}).reach([]string{"@acme/ds"}) {
		t.Error("un alias con «*» en mitad del nombre del paquete también llega")
	}
	o := &Origin{Name: "Boton", Package: "@acme/ds", Dist: "@acme/ds", Family: famJS, Exact: []string{"@acme/ds", "@acme/ds/src/boton"}}
	analyze := aliases.uses(func(file, src string) (File, bool) { return jsUses(o, nil, file, src) })
	src := "import { Boton } from '@ds/boton'\nBoton()\n"
	f, ok := analyze("web/src/a.ts", src)
	if !ok || len(f.Lines) != 1 || f.Lines[0].Line != 2 {
		t.Fatalf("por alias: %v %+v", ok, f)
	}
	if len(f.Imports) != 1 || !strings.Contains(f.Imports[0].Text, "@ds/boton") {
		t.Errorf("la importación sale como está escrita: %+v", f.Imports)
	}
	// Manda el tsconfig más cercano, aunque no declare alias; fuera de su carpeta no valen.
	for _, file := range []string{"web/suelta/a.ts", "otra/a.ts"} {
		if _, ok := analyze(file, src); ok {
			t.Errorf("%s no tiene ese alias", file)
		}
	}
}

// Las claves de importación con las que se buscan los archivos que llegan a un paquete por un alias.
func TestClavesDeAlias(t *testing.T) {
	to := "@acme/ds/src/*"
	aliases := tsProject{".": {{from: "@ds/*", to: to}, {from: "ui/*", to: to}, {from: "~ds", to: "@acme/ds"}, {from: "@k/ds/*", to: to},
		{from: "lib-*", to: to}, {from: "*", to: to}, {from: "otra", to: "react"}}}
	exact, prefixes := aliases.importKeys("@acme/ds")
	if !slices.Equal(exact, []string{"@js:@k/ds", "@js:ui", "@js:~ds"}) || !slices.Equal(prefixes, []string{"@js:@ds/", "@js:lib-"}) {
		t.Errorf("%q %q", exact, prefixes)
	}
	m := []manifest{{Path: "package.json", Src: `{"devDependencies":{"@acme/ds":"1"}}`}}
	if !dependsJS(m, []string{"@acme/ds"}) || dependsJS(m, []string{"react"}) {
		t.Error("dependsJS")
	}
	got := withFirst([]versionOf{{path: "b"}}, []versionOf{{path: "a"}, {path: "b"}})
	if len(got) != 2 || got[0].path != "b" || got[1].path != "a" {
		t.Errorf("%v", got)
	}
}
