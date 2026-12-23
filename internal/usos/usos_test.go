package usos

import "testing"

func want(t *testing.T, name string, f File, ok bool, certainty string) {
	t.Helper()
	switch {
	case certainty == "" && ok:
		t.Errorf("%s: no debía salir: %+v", name, f)
	case certainty != "" && (!ok || f.Certainty != certainty):
		t.Errorf("%s: quería %s y salió %v %+v", name, certainty, ok, f)
	}
}

func TestGo(t *testing.T) {
	o := &Origin{Name: "Parse", Path: "rng/r.go", Family: famGo}
	mods := []goMod{parseGoMod("go.mod", "module example.com/lib\n")}
	if note := goOrigin(o, mods, "package rng\n\nfunc Parse() {}\n"); note != "" {
		t.Fatal(note)
	}
	dep := []goMod{parseGoMod("go.mod", "module example.com/app\n\nrequire (\n\texample.com/lib v1.0.0 // indirect\n)\n")}
	bare := []goMod{parseGoMod("go.mod", "module example.com/app\n")}
	use := "package a\n\nimport r \"example.com/lib/rng\"\n\nfunc f() { r.Parse() }\n"
	f, ok := goUses(o, dep, "a.go", use)
	want(t, "declarada", f, ok, Sure)
	f, ok = goUses(o, bare, "a.go", use)
	want(t, "sin require", f, ok, Maybe)
	f, ok = goUses(o, dep, "a.go", "package a\n\nfunc Parse() {}\n\nfunc f() { Parse() }\n")
	want(t, "solo el nombre", f, ok, "")
	f, ok = goUses(o, dep, "a.go", "package a\n\nimport \"example.com/lib/rng\"\n\nfunc f(rng T) { rng.Parse() }\n\nvar _ = rng.Other\n")
	want(t, "tapado por un parámetro", f, ok, "")
	f, ok = goUses(o, mods, "a.go", use)
	want(t, "su propia copia", f, ok, "")

	if note := goOrigin(&Origin{Name: "parse", Path: "r.go"}, mods, "package rng\n"); note == "" {
		t.Error("un nombre sin exportar no se usa desde fuera")
	}
}

func TestJS(t *testing.T) {
	o := &Origin{Name: "parse", Path: "src/index.ts", Line: 1, Family: famJS}
	lib := []jsPkg{parsePackageJSON("package.json", `{"name":"@acme/lib"}`)}
	if note := jsOrigin(o, lib, "export function parse() {}\n", func(string) string { return "" }); note != "" {
		t.Fatal(note)
	}
	dep := []jsPkg{parsePackageJSON("package.json", `{"name":"app","dependencies":{"@acme/lib":"^1"}}`)}
	f, ok := jsUses(o, dep, "a.ts", "import { parse as p } from '@acme/lib'\np()\n")
	want(t, "con alias", f, ok, Sure)
	f, ok = jsUses(o, dep, "a.ts", "import * as lib from \"@acme/lib\"\nlib.parse()\n")
	want(t, "espacio de nombres", f, ok, Sure)
	f, ok = jsUses(o, dep, "a.ts", "import { parse } from '@acme/lib/otro'\nparse()\n")
	want(t, "otra subruta", f, ok, Maybe)
	f, ok = jsUses(o, nil, "a.ts", "import { parse } from '@acme/lib'\nparse()\n")
	want(t, "sin dependencia", f, ok, Maybe)
	f, ok = jsUses(o, dep, "a.ts", "// import { parse } from '@acme/lib'\nimport { parse } from './local'\nparse()\n")
	want(t, "comentado y relativo", f, ok, "")
}

func TestPython(t *testing.T) {
	o := &Origin{Name: "parse", Path: "src/mylib/text.py", Family: famPython}
	own := []manifest{{Path: "pyproject.toml", Src: "[project]\nname = \"my-lib\"\n"}}
	pkg := func(dir string) bool { return dir == "src/mylib" }
	if note := pyOrigin(o, own, pkg, func(string) string { return "" }); note != "" {
		t.Fatal(note)
	}
	dep := []manifest{{Path: "requirements.txt", Src: "My_Lib>=1\n"}}
	f, ok := pyUses(o, dep, "from mylib.text import parse\nparse('x')\n")
	want(t, "from", f, ok, Sure)
	f, ok = pyUses(o, dep, "import mylib.text as t\nt.parse('x')\n")
	want(t, "import con alias", f, ok, Sure)
	f, ok = pyUses(o, nil, "from mylib.text import parse\nparse('x')\n")
	want(t, "sin dependencia", f, ok, Maybe)
	f, ok = pyUses(o, dep, "from otra.text import parse\nparse('mylib')\n")
	want(t, "otro módulo", f, ok, "")
}

func TestRust(t *testing.T) {
	o := &Origin{Name: "parse", Path: "src/text.rs", Line: 1, Family: famRust}
	lib := []cargo{parseCargo("Cargo.toml", "[package]\nname = \"my-lib\"\n")}
	read := func(p string) string {
		if p == "src/lib.rs" {
			return "pub mod text;\n"
		}
		return ""
	}
	if note := rustOrigin(o, lib, "pub fn parse() {}\n", read); note != "" {
		t.Fatal(note)
	}
	dep := []cargo{parseCargo("Cargo.toml", "[package]\nname = \"app\"\n\n[dependencies]\nml = { package = \"my-lib\", version = \"1\" }\n")}
	f, ok := rustUses(o, dep, "src/main.rs", "use ml::text::{self, parse};\nfn main() { parse(); }\n")
	want(t, "use con alias del crate", f, ok, Sure)
	f, ok = rustUses(o, dep, "src/main.rs", "fn main() { ml::text::parse(); }\n")
	want(t, "camino entero", f, ok, Sure)
	f, ok = rustUses(o, nil, "src/main.rs", "use my_lib::text::parse;\nfn main() { parse(); }\n")
	want(t, "sin dependencia", f, ok, Maybe)
	f, ok = rustUses(o, dep, "src/main.rs", "use other::text::parse;\nfn main() { parse(); }\n")
	want(t, "otro crate", f, ok, "")
}
