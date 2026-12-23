package usos

import (
	"context"
	"testing"

	"jighub/internal/symbols"
)

func TestCSharp(t *testing.T) {
	lib := []manifest{{Path: "src/Acme.Text/Acme.Text.csproj", Src: "<Project/>"}}
	dep := csDecls(context.Background(), []manifest{{Path: "App.csproj", Src: `<Project><ItemGroup><PackageReference Include="Acme.Text" Version="1.0.0"/></ItemGroup></Project>`}})
	const def = "namespace Acme.Text;\npublic static class Parser\n{\n    public static int Parse(string s) => 0;\n}\n"
	class := &Origin{Name: "Parser", Path: "src/Acme.Text/Parser.cs", Family: famDotnet, Kind: symbols.KindClass, sig: "public static class Parser"}
	method := &Origin{Name: "Parse", Path: class.Path, Family: famDotnet, Kind: symbols.KindMethod, scope: "Parser", sig: "public static int Parse(string s) => 0;", Member: true}
	for _, o := range []*Origin{class, method} {
		if note := dotnetOrigin(o, lib, def); note != "" {
			t.Fatal(note)
		}
	}
	if class.Dist != "acme.text" || class.Exact[0] != "Acme.Text.Parser" || method.Exact[0] != "Acme.Text.Parser.Parse" {
		t.Fatalf("%q %v %v", class.Dist, class.Exact, method.Exact)
	}
	f, ok := dotnetUses(class, dep, "a.cs", "using System;\nusing Acme.Text;\nclass A { void F() { Parser.Parse(\"\"); } }\n")
	want(t, "único using ajeno", f, ok, Sure)
	f, ok = dotnetUses(class, dep, "a.cs", "using Acme.Text;\nusing Otra.Cosa;\nclass A : Parser {}\n")
	want(t, "con otro using", f, ok, Maybe)
	f, ok = dotnetUses(class, nil, "a.cs", "using Acme.Text;\nclass A { Parser p; }\n")
	want(t, "sin referencia", f, ok, Maybe)
	f, ok = dotnetUses(class, dep, "a.cs", "class A { Acme.Text.Parser p; }\n")
	want(t, "nombre entero", f, ok, Sure)
	f, ok = dotnetUses(class, dep, "a.cs", "using Otra;\n// using Acme.Text;\nclass A { Parser p; string s = @\"using Acme.Text;\"; }\n")
	want(t, "otro espacio", f, ok, "")
	f, ok = dotnetUses(method, dep, "a.cs", "using static Acme.Text.Parser;\nclass A { int n = Parse(\"\"); }\n")
	want(t, "using static", f, ok, Sure)
	f, ok = dotnetUses(method, dep, "a.cs", "using P = Acme.Text.Parser;\nclass A { int n = P.Parse(\"\"); }\n")
	want(t, "alias", f, ok, Sure)

	block := &Origin{Name: "Doble", Path: "u.cs", Family: famDotnet, Kind: symbols.KindMethod, scope: "Acme.Util", sig: "public static int Doble(int x)"}
	if note := dotnetOrigin(block, nil, "namespace Acme\n{\n    public static class Util\n    {\n        public static int Doble(int x) => x;\n    }\n}\n"); note != "" || block.Package != "Acme" || block.scope != "Util" {
		t.Errorf("%q %q %q", note, block.Package, block.scope)
	}
	hidden := &Origin{Name: "Oculto", Path: "o.cs", Family: famDotnet, Kind: symbols.KindClass, sig: "class Oculto"}
	if dotnetOrigin(hidden, nil, "namespace Acme;\nclass Oculto {}\n") == "" {
		t.Error("sin public, un tipo es internal")
	}
}
