package resumenrev

// Lo que se sabe de un archivo por su ruta: si es una prueba y qué código cubre, si lo escribe una herramienta y si decide
// cómo se revisa. Son convenciones de nombres, no se ejecuta nada.

import (
	"bytes"
	"path"
	"slices"
	"strings"

	"jighub/internal/symbols"
)

var (
	lockFiles         = []string{"package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", "bun.lock", "go.sum", "cargo.lock", "composer.lock", "gemfile.lock", "poetry.lock", "uv.lock", "pipfile.lock"}
	generatedSuffixes = []string{"_templ.go", ".sql.go", ".pb.go", "_pb2.py", "_pb.js", ".min.js", ".min.css", ".js.map", ".css.map"}
)

// Lockfile dice si es un candado de dependencias.
func Lockfile(rel string) bool { return slices.Contains(lockFiles, strings.ToLower(path.Base(rel))) }

// Generated dice si por el nombre lo escribe una herramienta (candados, código generado, minificados). vendor/, dist/ y
// node_modules/ no cuentan, porque ahí se puede esconder código que alguien escribió a mano. Lo usa también el diff de la web.
func Generated(rel string) bool {
	name := strings.ToLower(path.Base(rel))
	return Lockfile(rel) || slices.ContainsFunc(generatedSuffixes, func(s string) bool { return strings.HasSuffix(name, s) })
}

// generatedHeader reconoce en las primeras líneas la marca con la que las herramientas firman lo que escriben.
func generatedHeader(src []byte) bool {
	for range 10 {
		var line []byte
		line, src, _ = bytes.Cut(src, []byte("\n"))
		t := strings.TrimSpace(string(line[:min(len(line), 300)]))
		comment := strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "--")
		if comment && (strings.Contains(t, "Code generated ") && strings.Contains(t, "DO NOT EDIT") || strings.Contains(t, "@generated")) {
			return true
		}
	}
	return false
}

// policy dice si el archivo, en la raíz, decide cómo se prueba, se aprueba o se revisa.
func policy(rel string) bool { return rel == "jig.toml" || rel == "CODEOWNERS" }

// testDir dice si una carpeta, por su nombre, es de pruebas.
func testDir(seg string) bool {
	s := strings.ToLower(seg)
	return s == "test" || s == "tests" || s == "__tests__" || s == "spec" || s == "specs" || strings.HasSuffix(s, ".tests")
}

// IsTest dice si un archivo de código es de pruebas.
func IsTest(rel string) bool {
	lang := symbols.LangOf(rel)
	if lang == "" {
		return false
	}
	stem := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	low := strings.ToLower(stem)
	if lang == symbols.Go {
		return strings.HasSuffix(low, "_test")
	}
	if low == "conftest" || strings.HasPrefix(low, "test_") || slices.ContainsFunc([]string{"_test", "_spec", ".test", ".spec"}, func(s string) bool { return strings.HasSuffix(low, s) }) {
		return true
	}
	switch lang {
	case symbols.Java, symbols.Kotlin, symbols.CSharp, symbols.Swift, symbols.PHP:
		if strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "Spec") {
			return true
		}
	}
	dir := path.Dir(rel)
	return dir != "." && slices.ContainsFunc(strings.Split(dir, "/"), testDir)
}

// needsTests dice si es código del que se esperan pruebas.
func needsTests(rel string) bool {
	lang := symbols.LangOf(rel)
	return lang != "" && lang != symbols.Shell && !strings.HasSuffix(strings.ToLower(rel), ".d.ts")
}

// testFamily junta los lenguajes que se prueban unos a otros.
func testFamily(rel string) string {
	switch l := symbols.LangOf(rel); l {
	case symbols.TypeScript:
		return symbols.JavaScript
	case symbols.Cpp:
		return symbols.C
	case symbols.Kotlin:
		return symbols.Java
	case symbols.Templ:
		return symbols.Go
	default:
		return l
	}
}

// stem es el nombre sin extensión ni los añadidos de prueba: «test_bar.py», «bar_spec.rb», «bar.test.ts» y «BarTest.java» son «bar».
func stem(rel string) string {
	s := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	for _, suf := range []string{"Tests", "Test", "Spec"} {
		if t, cut := strings.CutSuffix(s, suf); cut && t != "" {
			s = t
			break
		}
	}
	s = strings.TrimPrefix(strings.ToLower(s), "test_")
	for _, suf := range []string{"_test", "_spec", ".test", ".spec"} {
		s = strings.TrimSuffix(s, suf)
	}
	return s
}

// Nombres que se repiten en cada carpeta: coincidir en ellos no dice nada.
var genericStems = map[string]bool{"index": true, "mod": true, "__init__": true, "main": true, "lib": true, "utils": true, "types": true, "conftest": true}

// module es la carpeta sin los tramos de disposición (src, test…), para juntar «src/test/java/x» con «src/main/java/x».
// tests dice si alguno era de pruebas.
func module(rel string) (key string, tests bool) {
	var keep []string
	if dir := path.Dir(rel); dir != "." {
		for _, seg := range strings.Split(dir, "/") {
			switch {
			case testDir(seg):
				tests = true
				if t, cut := strings.CutSuffix(strings.ToLower(seg), ".tests"); cut {
					keep = append(keep, t)
				}
			case seg == "src" || seg == "main" || seg == "java" || seg == "kotlin" || seg == "lib":
			default:
				keep = append(keep, strings.ToLower(seg))
			}
		}
	}
	return strings.Join(keep, "/"), tests
}

// covers dice si la prueba test cuenta como prueba del paquete o módulo de code. En Go, la misma carpeta. En el resto, la misma
// carpeta, el mismo nombre, o estar en la carpeta de pruebas de una que contiene a code.
func covers(test, code string) bool {
	family := testFamily(test)
	if family != testFamily(code) {
		return false
	}
	if path.Dir(test) == path.Dir(code) {
		return true
	}
	if family == symbols.Go {
		return false
	}
	if s := stem(test); s == stem(code) && !genericStems[s] {
		return true
	}
	key, tests := module(test)
	other, _ := module(code)
	return tests && (key == "" || other == key || strings.HasPrefix(other, key+"/"))
}

// Covers, SameName, SameFamily y NeedsTests dan a quien busca las pruebas de un archivo (internal/contexto) las mismas
// convenciones que usa el resumen de revisión.

// Covers dice si, por convención de carpetas y nombres, el archivo de pruebas test prueba code.
func Covers(test, code string) bool { return covers(test, code) }

// SameName dice si los dos se llaman igual sin extensión ni añadidos de prueba («pago_test.go» y «pago.go»).
func SameName(test, code string) bool { return stem(test) == stem(code) }

// SameFamily dice si son de lenguajes que se prueban unos a otros.
func SameFamily(test, code string) bool {
	f := testFamily(test)
	return f != "" && f == testFamily(code)
}

// NeedsTests dice si es código del que se esperan pruebas.
func NeedsTests(rel string) bool { return needsTests(rel) && !IsTest(rel) }

// inlineTests dice si un archivo de Rust cambió sus propias pruebas (el módulo #[cfg(test)]).
func inlineTests(f File) bool {
	if symbols.LangOf(f.Path) != symbols.Rust {
		return false
	}
	tail := func(src []byte) []byte {
		if i := bytes.Index(src, []byte("#[cfg(test)]")); i >= 0 {
			return src[i:]
		}
		return nil
	}
	now := tail(f.New)
	return now != nil && !bytes.Equal(now, tail(f.Old))
}
