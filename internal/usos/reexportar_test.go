package usos

import (
	"slices"
	"testing"
)

func readMap(files map[string]string) func(string) string {
	return func(p string) string { return files[p] }
}

// Una reexportación de varios saltos cuenta igual que la directa: en JavaScript desde la entrada del paquete, en Python y Rust
// subiendo por los módulos de encima.
func TestReexportacionesEncadenadas(t *testing.T) {
	js := &Origin{Name: "Boton", Path: "src/ui/boton/Boton.ts", Line: 1, Family: famJS}
	pkgs := []jsPkg{parsePackageJSON("package.json", `{"name":"@acme/ui"}`)}
	read := readMap(map[string]string{
		"src/index.ts":          "export * from './ui'\n",
		"src/ui/index.ts":       "export { Boton } from './boton'\n",
		"src/ui/boton/index.ts": "export { Boton } from './Boton'\n",
	})
	if note := jsOrigin(js, pkgs, "export function Boton() {}\n", read); note != "" || !slices.Contains(js.Exact, "@acme/ui") {
		t.Fatalf("js: %q %v", note, js.Exact)
	}
	renamed := &Origin{Name: "Boton", Path: "src/ui/boton/Boton.ts", Line: 1, Family: famJS}
	read = readMap(map[string]string{"src/index.ts": "export { Boton as Otro } from './ui/boton/Boton'\n"})
	if jsOrigin(renamed, pkgs, "export function Boton() {}\n", read); slices.Contains(renamed.Exact, "@acme/ui") {
		t.Fatalf("con otro nombre no se publica: %v", renamed.Exact)
	}
	byDefault := &Origin{Name: "Boton", Path: "src/Boton.ts", Line: 1, Family: famJS}
	read = readMap(map[string]string{"src/index.ts": "export { default as Boton } from './Boton'\n"})
	if jsOrigin(byDefault, pkgs, "export default function Boton() {}\n", read); !slices.Contains(byDefault.Exact, "@acme/ui") {
		t.Fatalf("por omisión con su nombre: %v", byDefault.Exact)
	}
	app := []jsPkg{parsePackageJSON("package.json", `{"name":"app","dependencies":{"@acme/ui":"^1"}}`)}
	f, ok := jsUses(byDefault, app, "a.ts", "import { Boton } from '@acme/ui'\nBoton()\n")
	want(t, "importado por su nombre", f, ok, Sure)

	py := &Origin{Name: "parse", Path: "mylib/a/b/text.py", Family: famPython}
	pkg := func(dir string) bool { return dir == "mylib" || dir == "mylib/a" || dir == "mylib/a/b" }
	read = readMap(map[string]string{
		"mylib/a/b/__init__.py": "from .text import parse\n",
		"mylib/a/__init__.py":   "from .b import parse\n",
		"mylib/__init__.py":     "from mylib.a import parse\n",
	})
	if note := pyOrigin(py, nil, pkg, read); note != "" || !slices.Contains(py.Exact, "mylib") {
		t.Fatalf("python: %q %v", note, py.Exact)
	}

	rs := &Origin{Name: "parse", Path: "src/a/b/text.rs", Line: 1, Family: famRust}
	crates := []cargo{parseCargo("Cargo.toml", "[package]\nname = \"my-lib\"\n")}
	read = readMap(map[string]string{
		"src/lib.rs":     "mod a;\npub use a::parse;\n",
		"src/a/mod.rs":   "mod b;\npub use self::b::parse;\n",
		"src/a/b/mod.rs": "mod text;\npub use text::parse;\n",
	})
	if note := rustOrigin(rs, crates, "pub fn parse() {}\n", read); note != "" || !slices.Contains(rs.Exact, "my_lib") {
		t.Fatalf("rust: %q %v", note, rs.Exact)
	}
}
