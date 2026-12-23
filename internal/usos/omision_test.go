package usos

import (
	"slices"
	"testing"
)

// Lo importado por omisión se busca también por el nombre que le da el paquete.
func TestImportacionPorOmision(t *testing.T) {
	src := "import Boton from '@acme/ui'\nimport Otro from './local'\nimport { Boton as x } from 'nada'\n"
	if got := defaultImports("a.ts", src, "Boton"); !slices.Equal(got, []string{"@acme/ui"}) {
		t.Errorf("rutas: %v", got)
	}
	if got := defaultImports("a.ts", src, "Otro"); len(got) != 0 {
		t.Errorf("una ruta propia: %v", got)
	}
	for _, c := range []struct{ src, name, from string }{
		{"export default class Button {}\n", "Button", ""},
		{"export default async function cargar() {}\n", "cargar", ""},
		{"const Button = 1\nexport default Button;\n", "Button", ""},
		{"export { Button as default }\n", "Button", ""},
		{"module.exports = Button\n", "Button", ""},
		{"export { default } from './Button'\n", "", "./Button"},
		{"// export default Falso\nexport default Real\n", "Real", ""},
		{"export default { a: 1 }\n", "", ""},
	} {
		if name, from := defaultExport("index.ts", c.src); name != c.name || from != c.from {
			t.Errorf("%q: %q %q", c.src, name, from)
		}
	}
	pkg := jsPkg{Path: "ui/package.json", Name: "@acme/ui", Entries: []string{"dist/index"}}
	if got := entryCandidates(pkg, "@acme/ui"); !slices.Contains(got, "ui/dist/index.js") || !slices.Contains(got, "ui/src/index.ts") {
		t.Errorf("entrada: %v", got)
	}
	if got := entryCandidates(pkg, "@acme/ui/boton"); !slices.Contains(got, "ui/src/boton.tsx") {
		t.Errorf("subruta: %v", got)
	}
	if got := entryCandidates(pkg, "@acme/uix"); got != nil {
		t.Errorf("otro paquete: %v", got)
	}
}
