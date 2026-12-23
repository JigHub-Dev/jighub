package usos

import (
	"context"
	"testing"
)

func TestDotnetGlobalUsings(t *testing.T) {
	o := &Origin{Name: "Parser", Family: famDotnet, Package: "Acme.Text", Exact: []string{"Acme.Text.Parser"}, Dist: "acme.text"}
	app := `<Project><ItemGroup><PackageReference Include="Acme.Text" Version="1.0.0" /></ItemGroup></Project>`
	use := "namespace App;\n\nclass C { void F() { var p = new Parser(); } }\n"
	for _, m := range []manifest{
		{Path: "app/GlobalUsings.cs", Src: "global using Acme.Text;\n"},
		{Path: "app/App.csproj", Src: `<Project><ItemGroup><Using Include="Acme.Text" /></ItemGroup></Project>`},
	} {
		decls := csDecls(context.Background(), []manifest{m, {Path: "app/Otro.csproj", Src: app}})
		f, ok := dotnetUses(o, decls, "app/C.cs", use)
		if !ok || f.Certainty != Sure || len(f.Imports) != 0 {
			t.Errorf("%s: %v %+v", m.Path, ok, f)
		}
		if _, ok := dotnetUses(o, decls, "otra/C.cs", use); ok {
			t.Errorf("%s: fuera de su proyecto no cuenta", m.Path)
		}
	}
	// Con otro espacio ajeno importado, el nombre suelto puede ser de otro.
	decls := csDecls(context.Background(), []manifest{{Path: "app/Usings.cs", Src: "global using Acme.Text;\nglobal using Otro.Espacio;\n"}})
	if f, ok := dotnetUses(o, decls, "app/C.cs", use); !ok || f.Certainty != Maybe {
		t.Errorf("%v %+v", ok, f)
	}
}
