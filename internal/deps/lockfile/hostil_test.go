package lockfile

import (
	"context"
	"strings"
	"testing"
)

// Una cabecera de yarn.lock con millones de especificaciones se corta en el tope y lo dice.
func TestYarnCabeceraDesmedida(t *testing.T) {
	head := strings.Repeat("a@1,", maxEdges+10) + "a@2:\n  version \"1.0.0\"\n"
	f, err := Parse(context.Background(), "yarn.lock", []byte(head))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Truncated || len(f.Packages) != 1 {
		t.Fatalf("recortado %v con %d paquetes", f.Truncated, len(f.Packages))
	}
}

var fuzzNames = []string{
	"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "go.mod", "Cargo.lock", "poetry.lock", "uv.lock", "Pipfile.lock",
	"Gemfile.lock", "pom.xml", "composer.lock", "packages.lock.json", "gradle.lockfile", "requirements.txt",
	"build.gradle", "libs.versions.toml", "app.csproj", "packages.config", "Gemfile", "composer.json",
}

// Todos los formatos con el mismo texto: ninguno se cae ni se pasa de los topes.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		`{"lockfileVersion":3,"packages":{"":{"dependencies":{"a":"1"}},"node_modules/a":{"version":"1.0.0"}}}`,
		`{"dependencies":{"a":{"version":"npm:b@1","requires":{"a":"1"},"dependencies":{"a":{"version":"2"}}}}}`,
		"lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      a:\n        version: 1(b@2)\npackages:\n  a@1: {}\nsnapshots:\n  a@1(b@2):\n    dependencies:\n      b: 2\n",
		"__metadata:\n  version: 8\n\"a@npm:^1, b@npm:1\":\n  version: 1.0.0\n  dependencies:\n    b: 1\n",
		"a@^1, \"@s/b@npm:c@2\":\n  version \"1\"\n  dependencies:\n    x \"1\"\n",
		"[[package]]\nname=\"a\"\nversion=\"1\"\nsource={editable='.'}\ndependencies=[{name='a'}]\n[package.dev-dependencies]\nx=[\"\"\"y\"\"\"]\n",
		"require (\n a v1 // indirect\n)\nreplace a => ../b\n",
		"GEM\n  specs:\n    a (1.0-x86)\n      b\nDEPENDENCIES\n  a!\n",
		"<project><properties><v>${v}</v></properties><dependencies><dependency><groupId>g</groupId><artifactId>a</artifactId><version>[${v}]</version></dependency></dependencies></project>",
		`<Project><ItemGroup><PackageReference Include="a"><Version>$(</Version></PackageReference></ItemGroup></Project>`,
		"implementation(\"g:a:$v\")\nval v = \"1\"\n/* x\n */ api group: 'g', name: 'a'\n",
		"[versions]\nv='1'\n[libraries]\na = { module = \"g:a\", version.ref = \"v\" }\nb = \"g:b:1\"\n",
		"a==1 # via b, -r x (y)\n    # via\n    #   c\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		ctx, data := context.Background(), []byte(doc)
		for _, name := range fuzzNames {
			file, err := Parse(ctx, name, data)
			// Parse convierte un pánico en error: aquí es un fallo.
			if err != nil && strings.Contains(err.Error(), "no se pudo leer") {
				t.Fatalf("%s: %v", name, err)
			}
			if len(file.Packages) > maxPackages {
				t.Fatalf("%s: %d paquetes", name, len(file.Packages))
			}
		}
		_, _ = ReadPOM(ctx, data)
		_, _ = ReadMSBuild(ctx, data)
		GradleCoordinates(ctx, "build.gradle", data)
		GradleCoordinates(ctx, "libs.versions.toml", data)
	})
}
