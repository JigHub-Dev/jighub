package usos

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/symbols"
)

func TestJVM(t *testing.T) {
	ctx := context.Background()
	lib := []manifest{{Path: "pom.xml", Src: "<project><groupId>com.acme</groupId><artifactId>lib</artifactId></project>"}}
	dep := jvmDecls(ctx, []manifest{{Path: "pom.xml", Src: "<project><artifactId>app</artifactId><dependencies><dependency><groupId>com.acme</groupId><artifactId>lib</artifactId></dependency></dependencies></project>"}})
	const def = "package com.acme.lib;\npublic final class Parser { public static int parse(String s) { return 0; } }\n"
	class := &Origin{Name: "Parser", Path: "src/main/java/com/acme/lib/Parser.java", Family: famJVM, Kind: symbols.KindClass, sig: "public final class Parser"}
	method := &Origin{Name: "parse", Path: class.Path, Family: famJVM, Kind: symbols.KindMethod, scope: "Parser", sig: "public static int parse(String s)", Member: true}
	for _, o := range []*Origin{class, method} {
		if note := jvmOrigin(o, lib, def); note != "" {
			t.Fatal(note)
		}
	}
	if class.Dist != "com.acme:lib" || class.Exact[0] != "com.acme.lib.Parser" || method.Exact[0] != "com.acme.lib.Parser.parse" {
		t.Fatalf("%q %v %v", class.Dist, class.Exact, method.Exact)
	}
	const at = "src/main/java/app/Main.java"
	f, ok := jvmUses(class, dep, at, "package app;\nimport com.acme.lib.Parser;\nclass Main { Parser p = new Parser(); }\n")
	want(t, "importado", f, ok, Sure)
	f, ok = jvmUses(class, dep, "a.kt", "package app\nimport com.acme.lib.Parser\nfun f(p: Parser) {}\n")
	want(t, "tipo anotado en Kotlin", f, ok, Sure)
	f, ok = jvmUses(class, nil, at, "package app;\nimport com.acme.lib.Parser;\nclass Main { Parser p; }\n")
	want(t, "sin dependencia", f, ok, Maybe)
	f, ok = jvmUses(class, dep, at, "package app;\nimport com.acme.lib.*;\nclass Main { Parser p; }\n")
	want(t, "con asterisco", f, ok, Maybe)
	f, ok = jvmUses(class, dep, at, "package app;\nclass Main { com.acme.lib.Parser p; }\n")
	want(t, "nombre entero", f, ok, Sure)
	f, ok = jvmUses(class, dep, at, "package app;\nimport com.otro.Parser;\n// com.acme.lib.Parser\nclass Main { Parser p; String s = \"com.acme.lib.Parser\"; }\n")
	want(t, "otro Parser, y el nuestro solo en comentario y cadena", f, ok, "")
	f, ok = jvmUses(method, dep, at, "package app;\nimport com.acme.lib.Parser;\nclass Main { int n = Parser.parse(\"1\"); }\n")
	want(t, "miembro del tipo", f, ok, Sure)
	f, ok = jvmUses(method, dep, at, "package app;\nimport static com.acme.lib.Parser.parse;\nclass Main { int n = parse(\"1\"); }\n")
	want(t, "import static", f, ok, Sure)
	f, ok = jvmUses(method, dep, at, "package app;\nimport com.acme.lib.Parser;\nclass Main { void f(Parser p) { p.parse(\"1\"); } }\n")
	want(t, "sobre un valor", f, ok, Maybe)
	f, ok = jvmUses(method, dep, at, "package app;\nclass Main { void f(Otro p) { p.parse(\"1\"); } }\n")
	want(t, "sin ver el tipo", f, ok, "")

	kt := &Origin{Name: "leer", Path: "src/main/kotlin/com/acme/io/Io.kt", Family: famJVM, Kind: symbols.KindFunc, sig: "fun leer(ruta: String): String"}
	if note := jvmOrigin(kt, lib, "package com.acme.io\n\nfun leer(ruta: String): String = ruta\n"); note != "" {
		t.Fatal(note)
	}
	f, ok = jvmUses(kt, dep, "a.kt", "package app\nimport com.acme.io.leer as lee\nfun f() = lee(\"a\")\n")
	want(t, "alias de Kotlin", f, ok, Sure)
	if names, _ := brought(famJVM, "import com.acme.io.leer as lee\n", "lee"); !slices.Contains(names, "leer") {
		t.Errorf("nombre en origen: %v", names)
	}
	for _, sig := range []string{"private fun leer()", "internal fun leer()"} {
		o := &Origin{Name: "leer", Path: kt.Path, Family: famJVM, sig: sig}
		if jvmOrigin(o, lib, "package com.acme.io\n") == "" {
			t.Errorf("%s: no se usa desde fuera", sig)
		}
	}

	got := External("a.kt", "package app\nimport com.acme.lib.Parser\nimport java.util.List\nfun f() { Parser.parse(\"\"); List.of() }\n")
	if !slices.Contains(got, "Parser") || !slices.Contains(got, "parse") || slices.Contains(got, "List") || slices.Contains(got, "of") {
		t.Errorf("de fuera: %v", got)
	}
}

// Sin pom.xml, las coordenadas salen del build.gradle y del settings.
func TestCoordenadasGradle(t *testing.T) {
	ms := []manifest{{Path: "build.gradle", Src: "group = 'com.acme'\n"}, {Path: "settings.gradle", Src: "rootProject.name = 'lib'\n"},
		{Path: "extra/build.gradle.kts", Src: ""}}
	if got := jvmCoordinates("src/main/java/A.java", ms); got != "com.acme:lib" {
		t.Errorf("raíz: %q", got)
	}
	if got := jvmCoordinates("extra/src/main/java/A.java", ms); got != "com.acme:extra" {
		t.Errorf("módulo: %q", got)
	}
	decls := jvmDecls(context.Background(), []manifest{{Path: "gradle/libs.versions.toml", Src: "[libraries]\nlib = \"com.acme:lib:1\"\n"}})
	if jvmDeclared(decls, "app/src/main/java/A.java", "com.acme:lib") == "" {
		t.Error("el catálogo declara la dependencia")
	}
}
