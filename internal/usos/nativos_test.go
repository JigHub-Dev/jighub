package usos

import (
	"slices"
	"testing"

	"jighub/internal/symbols"
)

func TestC(t *testing.T) {
	lib := []manifest{{Path: "vcpkg.json", Src: `{"name":"acme-str"}`}}
	o := &Origin{Name: "acme_trim", Path: "include/acme/str.h", Family: famC, Kind: symbols.KindFunc, sig: "int acme_trim(char *s);"}
	if note := cOrigin(o, lib, ""); note != "" || o.Exact[0] != "acme/str.h" || o.Dist != "acme-str" {
		t.Fatalf("%q %v %q", note, o.Exact, o.Dist)
	}
	req := map[string][]string{"vcpkg.json": cRequires(manifest{Path: "vcpkg.json", Src: `{"name":"app","dependencies":["acme-str",{"name":"z"}]}`})}
	f, ok := cUses(o, req, "src/a.c", "#include <acme/str.h>\nint main() { return acme_trim(0); }\n")
	want(t, "cabecera con carpeta", f, ok, Sure)
	f, ok = cUses(o, nil, "src/a.c", "#include \"acme/str.h\"\nint x = acme_trim(0);\n")
	want(t, "sin declarar", f, ok, Maybe)
	f, ok = cUses(o, req, "src/a.c", "#include \"str.h\"\nint x = acme_trim(0);\n")
	want(t, "sin carpeta", f, ok, Maybe)
	f, ok = cUses(o, req, "src/a.c", "// #include <acme/str.h>\nint x = acme_trim(0);\n")
	want(t, "sin incluir", f, ok, "")
	static := &Origin{Name: "f", Path: "a.c", Family: famC, sig: "static int f(void)"}
	if cOrigin(static, nil, "") == "" {
		t.Error("lo static no se usa desde fuera")
	}
	if got := cRequires(manifest{Path: "CMakeLists.txt", Src: "find_package(Acme REQUIRED)\nFetchContent_Declare(\n  otra GIT_REPOSITORY x)\n"}); !slices.Equal(got, []string{"acme", "otra"}) {
		t.Errorf("cmake: %v", got)
	}
	if got := cRequires(manifest{Path: "conanfile.txt", Src: "[requires]\nfmt/10.2.1\nzlib/[>=1.2]\n"}); !slices.Equal(got, []string{"fmt", "zlib"}) {
		t.Errorf("conan: %v", got)
	}
}

func TestSwift(t *testing.T) {
	lib := []manifest{{Path: "Package.swift", Src: "let package = Package(\n  name: \"acme-text\")\n"}}
	o := &Origin{Name: "Parser", Path: "Sources/AcmeText/Parser.swift", Family: famSwift, Kind: symbols.KindStruct, sig: "public struct Parser"}
	if note := swiftOrigin(o, lib, ""); note != "" || o.Package != "AcmeText" {
		t.Fatalf("%q %q", note, o.Package)
	}
	dep := []manifest{{Path: "Package.swift", Src: ".executableTarget(name: \"App\", dependencies: [.product(name: \"AcmeText\", package: \"acme-text\")])"}}
	f, ok := swiftUses(o, dep, "Sources/App/a.swift", "import Foundation\nimport AcmeText\nlet p: Parser = Parser()\n")
	want(t, "único módulo ajeno", f, ok, Sure)
	f, ok = swiftUses(o, dep, "Sources/App/a.swift", "import AcmeText\nimport Otra\nlet p = Parser()\n")
	want(t, "con otro módulo", f, ok, Maybe)
	f, ok = swiftUses(o, dep, "Sources/App/a.swift", "import Otra\nimport struct AcmeText.Parser\nlet p = Parser()\n")
	want(t, "importado por nombre", f, ok, Sure)
	f, ok = swiftUses(o, nil, "Sources/App/a.swift", "import AcmeText\nlet p = Parser()\n")
	want(t, "sin Package.swift", f, ok, Maybe)
	f, ok = swiftUses(o, dep, "Sources/App/a.swift", "// import AcmeText\nlet p = Parser()\n")
	want(t, "sin import", f, ok, "")
	hidden := &Origin{Name: "X", Path: "Sources/AcmeText/x.swift", Family: famSwift, sig: "struct X"}
	if swiftOrigin(hidden, lib, "") == "" {
		t.Error("sin public no sale del módulo")
	}
}
