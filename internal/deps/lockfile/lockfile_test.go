package lockfile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// show resume un paquete: "nombre@versión", "+" si es directo, "~" si es de desarrollo, "> a,b" lo que requiere.
func show(p Package) string {
	s := p.Name + "@" + p.Version
	if p.Direct {
		s += " +"
	}
	if p.Dev {
		s += " ~"
	}
	if len(p.Requires) > 0 {
		s += " > " + strings.Join(p.Requires, ",")
	}
	return s
}

func check(t *testing.T, path, data, ecosystem string, want ...string) {
	t.Helper()
	f, err := Parse(context.Background(), path, []byte(data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if f.Ecosystem != ecosystem || f.Truncated {
		t.Errorf("%s: ecosistema %q, recortado %v", path, f.Ecosystem, f.Truncated)
	}
	var got []string
	for _, p := range f.Packages {
		if p.Ecosystem != ecosystem {
			t.Errorf("%s: %s con ecosistema %q", path, p.Name, p.Ecosystem)
		}
		got = append(got, show(p))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s\nse esperaba:\n%s", path, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRecognizes(t *testing.T) {
	for path, want := range map[string]bool{
		"package-lock.json":                true,
		"web/npm-shrinkwrap.json":          true,
		"a/b/pnpm-lock.yaml":               true,
		"go.mod":                           true,
		"go.sum":                           false,
		"requirements-dev.txt":             true,
		"notas.txt":                        false,
		"app/buildscript-gradle.lockfile":  true,
		"src/packages.miapp.lock.json":     true,
		"node_modules/x/package-lock.json": false,
		"a/vendor/y/go.mod":                false,
		"pkg/testdata/Cargo.lock":          false,
		"vendor":                           false,
		"":                                 false,
	} {
		if got := Recognizes(path); got != want {
			t.Errorf("Recognizes(%q) = %v", path, got)
		}
	}
}

func TestNPM(t *testing.T) {
	check(t, "package-lock.json", `{"lockfileVersion":3,"packages":{
		"":{"name":"app","dependencies":{"a":"^1","alias":"npm:real@^2"},"devDependencies":{"d":"1"}},
		"packages/ws":{"name":"ws","version":"0.0.1","dependencies":{"c":"1"}},
		"node_modules/ws":{"resolved":"packages/ws","link":true},
		"node_modules/a":{"version":"1.0.0","dependencies":{"b":"^2"}},
		"node_modules/a/node_modules/b":{"version":"2.0.0"},
		"node_modules/b":{"version":"1.0.0"},
		"node_modules/c":{"version":"3.0.0","dependencies":{"b":"^1"}},
		"node_modules/alias":{"name":"real","version":"2.1.0"},
		"node_modules/d":{"version":"1.0.0","dev":true}
	}}`, "npm",
		"a@1.0.0 + > b@2.0.0",
		"b@1.0.0",
		"b@2.0.0",
		"c@3.0.0 + > b@1.0.0",
		"d@1.0.0 + ~",
		"real@2.1.0 +")

	check(t, "npm-shrinkwrap.json", `{"lockfileVersion":1,"requires":true,"dependencies":{
		"a":{"version":"1.0.0","requires":{"b":"^2","c":"1"},"dependencies":{"b":{"version":"2.0.0"}}},
		"b":{"version":"1.0.0","dev":true},
		"c":{"version":"npm:@s/c@1.2.3"},
		"g":{"version":"git+ssh://git@github.com/o/g.git#abc"}
	}}`, "npm",
		"@s/c@1.2.3",
		"a@1.0.0 + > @s/c@1.2.3,b@2.0.0",
		"b@1.0.0 + ~",
		"b@2.0.0")
}

func TestPnpm(t *testing.T) {
	check(t, "pnpm-lock.yaml", `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      a:
        specifier: ^1
        version: 1.0.0(peer@3.0.0)
    devDependencies:
      '@s/d':
        specifier: ^1
        version: 1.0.0

packages:

  '@s/d@1.0.0':
    resolution: {integrity: sha512-x}

  a@1.0.0:
    resolution: {integrity: sha512-x}
    engines: {node: '>=8'}

  b@2.0.0:
    resolution: {integrity: sha512-x}

  peer@3.0.0:
    resolution: {integrity: sha512-x}

snapshots:

  '@s/d@1.0.0':
    dependencies:
      b: 2.0.0

  a@1.0.0(peer@3.0.0):
    dependencies:
      peer: 3.0.0
      otro: b@2.0.0
    transitivePeerDependencies:
      - x

  b@2.0.0: {}

  peer@3.0.0: {}
`, "npm",
		"@s/d@1.0.0 + ~ > b@2.0.0",
		"a@1.0.0 + > b@2.0.0,peer@3.0.0",
		"b@2.0.0",
		"peer@3.0.0")

	check(t, "pnpm-lock.yaml", `lockfileVersion: '6.0'

dependencies:
  a:
    specifier: ^1
    version: 1.0.0

packages:

  /a@1.0.0:
    resolution: {integrity: sha512-x}
    dependencies:
      b: 2.0.0
    dev: false

  /b@2.0.0:
    resolution: {integrity: sha512-x}
    dev: false
`, "npm",
		"a@1.0.0 + > b@2.0.0",
		"b@2.0.0")

	if _, err := Parse(context.Background(), "pnpm-lock.yaml", []byte("lockfileVersion: 5.4\n")); err == nil {
		t.Error("la versión 5 no está soportada")
	}
}

func TestYarn(t *testing.T) {
	check(t, "yarn.lock", `# yarn lockfile v1


"@s/a@^1.0.0", "@s/a@~1.0":
  version "1.0.1"
  resolved "https://registry.yarnpkg.com/x"
  dependencies:
    b "^2.0.0"

b@^2.0.0:
  version "2.3.0"

"w-cjs@npm:w@^4":
  version "4.2.0"
`, "npm",
		"@s/a@1.0.1 + > b@2.3.0",
		"b@2.3.0",
		"w@4.2.0 +")

	check(t, "yarn.lock", `__metadata:
  version: 8

"a@npm:^1.0.0":
  version: 1.0.1
  resolution: "a@npm:1.0.1"
  dependencies:
    b: "npm:^2.0.0"
  linkType: hard

"app@workspace:.":
  version: 0.0.0-use.local
  resolution: "app@workspace:."
  dependencies:
    a: ^1.0.0
  linkType: soft

"b@npm:^2.0.0":
  version: 2.3.0
  resolution: "b@npm:2.3.0"
  linkType: hard
`, "npm",
		"a@1.0.1 + > b@2.3.0",
		"b@2.3.0")
}

func TestGoMod(t *testing.T) {
	check(t, "go.mod", `module x

go 1.27

require github.com/solo/uno v1.0.0

require (
	github.com/a/b v1.2.3
	github.com/c/d v0.0.0-20240101000000-abcdefabcdef // indirect
	github.com/local/e v1.0.0
	github.com/old/f v1.0.0
)

replace github.com/local/e => ../e

replace (
	github.com/old/f v1.0.0 => github.com/fork/f v1.0.1
)
`, "Go",
		"github.com/a/b@1.2.3 +",
		"github.com/c/d@0.0.0-20240101000000-abcdefabcdef",
		"github.com/fork/f@1.0.1 +",
		"github.com/solo/uno@1.0.0 +")
}

func TestCargo(t *testing.T) {
	check(t, "Cargo.lock", `# generado
version = 3

[[package]]
name = "app"
version = "0.1.0"
dependencies = [
 "serde",
 "rand 0.8.5",
]

[[package]]
name = "rand"
version = "0.7.0"
source = "registry+https://github.com/rust-lang/crates.io-index"

[[package]]
name = "rand"
version = "0.8.5"
source = "registry+https://github.com/rust-lang/crates.io-index"
dependencies = ["serde"]

[[package]]
name = "serde"
version = "1.0.0"
source = "registry+https://github.com/rust-lang/crates.io-index"
checksum = "abc"

[metadata]
"checksum x" = "y"
`, "crates.io",
		"rand@0.7.0",
		"rand@0.8.5 + > serde@1.0.0",
		"serde@1.0.0 +")
}

func TestPython(t *testing.T) {
	check(t, "poetry.lock", `[[package]]
name = "Requests_Oauth"
version = "1.0"
description = """
larga "con comillas"
"""
groups = ["main"]
files = [
    {file = "a.whl", hash = "sha256:x"},
]

[package.dependencies]
idna = ">=2"
"zope.interface" = {version = "*", optional = true}

[[package]]
name = "idna"
version = "3.6"
groups = ["dev"]

[metadata]
lock-version = "2.0"
`, "PyPI",
		"idna@3.6 ~",
		"requests-oauth@1.0 + > idna@3.6")

	check(t, "uv.lock", `version = 1
requires-python = ">=3.12"

[[package]]
name = "anyio"
version = "4.3.0"
source = { registry = "https://pypi.org/simple" }
dependencies = [
    { name = "idna", marker = "python_version < '4'" },
]
wheels = [
    { url = "https://x/a.whl", hash = "sha256:x", size = 1 },
]

[[package]]
name = "app"
version = "0.1.0"
source = { virtual = "." }
dependencies = [{ name = "anyio" }]

[package.dev-dependencies]
dev = [
    { name = "pytest" },
]

[[package]]
name = "idna"
version = "3.6"
source = { registry = "https://pypi.org/simple" }

[[package]]
name = "pytest"
version = "8.0.0"
source = { registry = "https://pypi.org/simple" }
`, "PyPI",
		"anyio@4.3.0 + > idna@3.6",
		"idna@3.6",
		"pytest@8.0.0 + ~")

	check(t, "Pipfile.lock", `{"_meta":{},"default":{"Django":{"version":"==5.0"},"local":{"path":"."}},
		"develop":{"django":{"version":"==5.0"},"pytest":{"version":"==8.0.0"}}}`, "PyPI",
		"django@5.0",
		"pytest@8.0.0 ~")

	check(t, "requirements.txt", `# comentario
-r otro.txt
--index-url https://example.invalid/simple
Flask[async]==3.0.0 ; python_version > "3.8"
sin-fijar>=1
comodin==1.*
`, "PyPI",
		"flask@3.0.0 +")

	check(t, "requirements-dev.txt", `certifi==2024.2.2 \
    --hash=sha256:aaaa \
    --hash=sha256:bbbb
    # via requests
requests==2.31.0
    # via
    #   -r requirements.in
idna==3.6  # via requests
`, "PyPI",
		"certifi@2024.2.2 ~",
		"idna@3.6 ~",
		"requests@2.31.0 + ~ > certifi@2024.2.2,idna@3.6")
}

func TestGemfile(t *testing.T) {
	check(t, "Gemfile.lock", `PATH
  remote: .
  specs:
    migema (0.1.0)
      rake

GEM
  remote: https://rubygems.org/
  specs:
    nokogiri (1.16.0-x86_64-linux)
      racc (~> 1.4)
    racc (1.7.3)
    rake (13.1.0)

PLATFORMS
  x86_64-linux

DEPENDENCIES
  migema!
  nokogiri (~> 1.16)

BUNDLED WITH
   2.5.3
`, "RubyGems",
		"nokogiri@1.16.0 + > racc@1.7.3",
		"racc@1.7.3",
		"rake@13.1.0 +")
}

func TestMaven(t *testing.T) {
	check(t, "pom.xml", `<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <parent><groupId>org.ej</groupId><artifactId>padre</artifactId><version>2.0</version></parent>
  <artifactId>app</artifactId>
  <properties><jackson.version>2.17.0</jackson.version></properties>
  <dependencyManagement><dependencies>
    <dependency><groupId>junit</groupId><artifactId>junit</artifactId><version>4.13.2</version><scope>test</scope></dependency>
  </dependencies></dependencyManagement>
  <dependencies>
    <dependency><groupId>com.fasterxml.jackson.core</groupId><artifactId>jackson-databind</artifactId><version>${jackson.version}</version></dependency>
    <dependency><groupId>${project.groupId}</groupId><artifactId>hermano</artifactId><version>${project.version}</version></dependency>
    <dependency><groupId>junit</groupId><artifactId>junit</artifactId></dependency>
    <dependency><groupId>x</groupId><artifactId>rango</artifactId><version>[1.0,2.0)</version></dependency>
    <dependency><groupId>x</groupId><artifactId>sin</artifactId><version>${no.existe}</version></dependency>
  </dependencies>
</project>`, "Maven",
		"com.fasterxml.jackson.core:jackson-databind@2.17.0 +",
		"junit:junit@4.13.2 + ~",
		"org.ej:hermano@2.0 +")

	check(t, "gradle.lockfile", `# This is a Gradle generated file for dependency locking.
com.google.guava:guava:32.1.2-jre=compileClasspath,runtimeClasspath
junit:junit:4.13.2=testCompileClasspath,testRuntimeClasspath
empty=annotationProcessor
`, "Maven",
		"com.google.guava:guava@32.1.2-jre",
		"junit:junit@4.13.2 ~")
}

func TestComposerAndNuGet(t *testing.T) {
	check(t, "composer.lock", `{"packages":[
		{"name":"monolog/monolog","version":"3.5.0","require":{"php":">=8.1","psr/log":"^3"}},
		{"name":"psr/log","version":"v3.0.0","require":[]}],
		"packages-dev":[{"name":"phpunit/phpunit","version":"11.0.0"}]}`, "Packagist",
		"monolog/monolog@3.5.0 + > psr/log@3.0.0",
		"phpunit/phpunit@11.0.0 + ~",
		"psr/log@3.0.0")

	check(t, "packages.lock.json", `{"version":1,"dependencies":{
		"net8.0":{
			"Serilog":{"type":"Direct","resolved":"3.1.1","dependencies":{"system.text.json":"8.0.0"}},
			"System.Text.Json":{"type":"Transitive","resolved":"8.0.0"},
			"miproyecto":{"type":"Project"}},
		"net6.0":{"Serilog":{"type":"Direct","resolved":"3.1.1"}}}}`, "NuGet",
		"Serilog@3.1.1 + > System.Text.Json@8.0.0",
		"System.Text.Json@8.0.0")
}

func TestHostile(t *testing.T) {
	ctx := context.Background()

	if _, err := Parse(ctx, "go.mod", make([]byte, MaxBytes+1)); err == nil {
		t.Error("se aceptó un archivo demasiado grande")
	}
	if _, err := Parse(ctx, "desconocido.lock", nil); err == nil {
		t.Error("se aceptó un formato desconocido")
	}

	bad := map[string]string{
		"package-lock.json":  `{"dependencies":` + strings.Repeat(`{"a":{"dependencies":`, 20_000),
		"composer.lock":      "[",
		"Cargo.lock":         "a = " + strings.Repeat("[", 100_000),
		"poetry.lock":        `a = "sin cerrar`,
		"uv.lock":            "a = " + strings.Repeat("{b=", 1000),
		"pom.xml":            `<?xml version="1.0"?><!DOCTYPE p [<!ENTITY a "aaaa">]><project>&a;</project>`,
		"pnpm-lock.yaml":     "a: &a [x]\nb: *a\n",
		"packages.lock.json": "{}",
	}
	for path, data := range bad {
		if _, err := Parse(ctx, path, []byte(data)); err == nil {
			t.Errorf("%s: se esperaba un error", path)
		}
	}
	if _, err := Parse(ctx, "pom.xml", []byte("<project>"+strings.Repeat("<a>", 1000))); err == nil {
		t.Error("se aceptó XML sin fondo")
	}

	// Propiedades que se multiplican entre sí: la dependencia se descarta sin gastar memoria.
	bomb := "<project><properties><a>${b}${b}${b}${b}</a><b>${a}${a}${a}${a}</b></properties>" +
		"<dependencies><dependency><groupId>g</groupId><artifactId>x</artifactId><version>${a}</version></dependency></dependencies></project>"
	check(t, "pom.xml", bomb, "Maven")

	// Nombres y versiones imposibles se descartan.
	check(t, "package-lock.json", `{"packages":{"node_modules/a b":{"version":"1"},"node_modules/c":{"version":"1@2"},
		"node_modules/`+strings.Repeat("x", 2000)+`":{"version":"1"}}}`, "npm")
}

func TestTruncated(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("require (\n")
	for i := range maxPackages + 10 {
		fmt.Fprintf(&sb, "\tm.example/p%d v1.0.0\n", i)
	}
	sb.WriteString(")\n")
	f, err := Parse(context.Background(), "go.mod", []byte(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Truncated || len(f.Packages) != maxPackages {
		t.Errorf("recortado %v con %d paquetes", f.Truncated, len(f.Packages))
	}
}

func TestEdgeBudget(t *testing.T) {
	// Muchas versiones de un nombre requeridas por nombre: las aristas paran en el tope.
	var sb strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&sb, "[[package]]\nname = \"b\"\nversion = \"1.%d\"\n", i)
	}
	for i := range 1000 {
		fmt.Fprintf(&sb, "[[package]]\nname = \"a%d\"\nversion = \"1\"\n[package.dependencies]\nb = \"*\"\n", i)
	}
	f, err := Parse(context.Background(), "poetry.lock", []byte(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	edges := 0
	for _, p := range f.Packages {
		edges += len(p.Requires)
	}
	if !f.Truncated || edges > maxEdges {
		t.Errorf("recortado %v con %d aristas", f.Truncated, edges)
	}
}

func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Parse(ctx, "go.mod", []byte("require a.example/b v1.0.0\n")); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}

// Una clave enorme con muchas líneas debajo no se guarda ni se vuelve a mirar: se salta con lo que cuelga de ella.
func TestLasClavesEnormesSeSaltan(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	var sb strings.Builder
	sb.WriteString("lockfileVersion: '9.0'\npackages:\n  " + long + "@1.0.0:\n")
	for range 100_000 {
		sb.WriteString("    version: 9.9.9\n")
	}
	sb.WriteString("    dependencies:\n      a: 1.0.0\n  ok@2.0.0:\n    resolution: {integrity: x}\n")
	f, err := Parse(context.Background(), "pnpm-lock.yaml", []byte(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !f.Truncated || len(f.Packages) != 1 || f.Packages[0].Name != "ok" {
		t.Errorf("recortado %v, paquetes %d", f.Truncated, len(f.Packages))
	}

	berry := "__metadata:\n  version: 8\n\n\"a@npm:^1\":\n  version: 1.0.0\n  resolution: \"a@npm:1.0.0\"\n\n\"" + long +
		"@npm:^1\":\n  version: 6.6.6\n  resolution: \"b@npm:6.6.6\"\n"
	f, err = Parse(context.Background(), "yarn.lock", []byte(berry))
	if err != nil {
		t.Fatal(err)
	}
	// Lo que cuelga de la clave saltada no se le atribuye a la entrada anterior.
	if !f.Truncated || len(f.Packages) != 1 || f.Packages[0].Version != "1.0.0" {
		t.Errorf("berry: recortado %v, %+v", f.Truncated, len(f.Packages))
	}
}
