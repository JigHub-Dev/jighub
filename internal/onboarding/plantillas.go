package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Names son los nombres de un proyecto nuevo: de cada uno salen cosas distintas.
type Names struct {
	Slug  string // nombre corto en jighub; de él salen el módulo, el crate y el paquete
	Jigd  string // nombre del proyecto en jigd: el que va en `jig start --project`
	Title string // nombre para mostrar: solo va en el texto del README, nunca en código
	Cloud bool   // en la nube no hay carpetas de jig para quien lee: el README no enseña `jig start`
	Net   bool   // jig abierto por red: desde otra computadora el ciclo del README no vale tal cual
	En    bool   // quien crea el proyecto lee en inglés: el README nace en inglés
}

// Template es una plantilla de proyecto: el lenguaje que decide `.gitignore` y `jig.toml`, y el código mínimo con el que nace. El código
// compila y pasa su `check` y su `test` desde el primer `jig land`, sin instalar nada más que la herramienta del lenguaje.
type Template struct {
	ID      string
	Label   string
	Summary string
	Lang    Lang
	Tool    string // herramienta que hace falta para correr el check (la plantilla vacía no pide ninguna)

	check, test string                          // vacío usa los del lenguaje
	dev         func(n Names) []string          // comandos de desarrollo que el README enseña
	files       func(n Names) map[string]string // código de la plantilla (sin README, LICENSE, .gitignore ni jig.toml)
}

// TemplateEmpty es la plantilla sin código: solo los archivos comunes que se marquen.
const TemplateEmpty = "vacio"

// Templates son las opciones del formulario «Nuevo proyecto», en orden. «Vacío» va primero y es la elegida por omisión.
var Templates = []Template{
	{ID: TemplateEmpty, Label: textos.EntregaFPlantillaVaciaNombre.En(idioma.ES), Summary: textos.EntregaFPlantillaVacia.En(idioma.ES), Lang: LangOther},
	{ID: "go", Label: "Go", Summary: textos.EntregaFPlantillaGo.En(idioma.ES), Lang: LangGo, Tool: "go",
		dev: func(Names) []string { return []string{"go run .", "go test ./..."} }, files: goFiles},
	{ID: "rust", Label: "Rust", Summary: textos.EntregaFPlantillaRust.En(idioma.ES), Lang: LangRust, Tool: "cargo",
		dev: func(Names) []string { return []string{"cargo run", "cargo test"} }, files: rustFiles},
	{ID: "node", Label: "Node.js", Summary: textos.EntregaFPlantillaNode.En(idioma.ES), Lang: LangNode, Tool: "node",
		dev: func(Names) []string { return []string{"npm test", "node src/index.js"} }, files: nodeFiles},
	{ID: "python", Label: "Python", Summary: textos.EntregaFPlantillaPython.En(idioma.ES), Lang: LangPython, Tool: "python3",
		test: "python3 -m unittest discover -t .", files: pythonFiles,
		dev: func(n Names) []string {
			return []string{"python3 -m " + PyPackage(n.Slug), "python3 -m unittest discover -t ."}
		}},
}

var templateSummaries = map[string]idioma.Texto{TemplateEmpty: textos.EntregaFPlantillaVacia, "go": textos.EntregaFPlantillaGo,
	"rust": textos.EntregaFPlantillaRust, "node": textos.EntregaFPlantillaNode, "python": textos.EntregaFPlantillaPython}

// LabelIn es el nombre de la plantilla en el idioma de ctx: solo el de la vacía es una palabra que se traduce.
func (t Template) LabelIn(ctx context.Context) string {
	if t.ID == TemplateEmpty {
		return textos.EntregaFPlantillaVaciaNombre.T(ctx)
	}
	return t.Label
}

// SummaryIn es la explicación de la plantilla en el idioma de ctx.
func (t Template) SummaryIn(ctx context.Context) string {
	if said, ok := templateSummaries[t.ID]; ok {
		return said.T(ctx)
	}
	return t.Summary
}

// LanguageIDs son los lenguajes con los que puede nacer un proyecto.
func LanguageIDs() []string {
	var ids []string
	for _, t := range Templates {
		if t.ID != TemplateEmpty {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// ParseTemplate entiende el valor de un formulario. Vacío es la plantilla vacía; lo que no existe da false.
func ParseTemplate(id string) (Template, bool) {
	if id == "" {
		id = TemplateEmpty
	}
	for _, t := range Templates {
		if t.ID == id {
			return t, true
		}
	}
	return Template{}, false
}

// Commands son el `check` y el `test` de la plantilla; ok es false si no hay lenguaje conocido (los comandos quedan comentados).
func (t Template) Commands() (check, test string, ok bool) {
	sp, ok := specs[t.Lang]
	if !ok {
		return "", "", false
	}
	check, test = sp.check, sp.test
	if t.check != "" {
		check = t.check
	}
	if t.test != "" {
		test = t.test
	}
	return check, test, true
}

// JigToml es el `jig.toml` de la plantilla.
func (t Template) JigToml() string {
	check, test, ok := t.Commands()
	return jigToml(check, test, ok)
}

// Gitignore es el `.gitignore` de la plantilla.
func (t Template) Gitignore() string { return Gitignore(t.Lang) }

// Code es el código de la plantilla para un proyecto con esos nombres (ruta → contenido); vacío para la plantilla vacía.
func (t Template) Code(n Names) map[string]string {
	if t.files == nil {
		return map[string]string{}
	}
	return t.files(n)
}

// Preview son las rutas del código de la plantilla, ordenadas, como se verían con un proyecto llamado «mi-proyecto».
func (t Template) Preview() []string {
	out := make([]string, 0, 8)
	for p := range t.Code(Names{Slug: "mi-proyecto", Jigd: "mi-proyecto", Title: "mi-proyecto"}) {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// ---- nombres de módulo, crate y paquete derivados del nombre del proyecto ----

// El nombre de un proyecto (jig y jighub) son minúsculas, cifras, `-`, `_` y `.`, sin empezar por `.`. Cada ecosistema pide algo más
// estricto: estas funciones lo derivan siempre a un identificador válido, aunque el nombre sea raro.

func isAlnum(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') }

// slugify pasa a minúsculas y deja solo lo que pide `keep`; el resto se vuelve `sep`.
func slugify(s string, keep func(rune) bool, sep rune) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if isAlnum(r) || keep(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(sep)
		}
	}
	return b.String()
}

func orApp(s string) string {
	if s == "" {
		return "app"
	}
	return s
}

// GoModule es la ruta del módulo de `go.mod`: letras, cifras y `-._~`, sin puntos ni guiones en los extremos, y sin chocar con `std` ni `cmd`.
func GoModule(slug string) string {
	m := orApp(strings.Trim(slugify(slug, func(r rune) bool { return strings.ContainsRune("-._~", r) }, '-'), ".-_~"))
	if m == "std" || m == "cmd" {
		m += "-app"
	}
	return m
}

var rustReserved = setOf("as", "break", "const", "continue", "crate", "else", "enum", "extern", "false", "fn", "for", "if", "impl", "in", "let", "loop",
	"match", "mod", "move", "mut", "pub", "ref", "return", "self", "static", "struct", "super", "trait", "true", "type", "unsafe", "use", "where", "while",
	"async", "await", "dyn", "abstract", "become", "box", "do", "final", "macro", "override", "priv", "typeof", "unsized", "virtual", "yield", "try", "gen",
	"test", "core", "std", "alloc", "proc_macro", "main")

// CrateName es el nombre del paquete de cargo: minúsculas, cifras y guiones bajos, empezando por letra y sin chocar con palabras
// reservadas ni con las bibliotecas de Rust.
func CrateName(slug string) string {
	c := strings.Trim(slugify(slug, func(rune) bool { return false }, '_'), "_")
	c = orApp(c)
	if c[0] >= '0' && c[0] <= '9' {
		c = "p_" + c
	}
	if rustReserved[c] {
		c += "_app"
	}
	return c
}

// NodePackage es el `name` de package.json: minúsculas y `-._~`, sin signos en los extremos (npm no admite empezar por `.` ni `_`).
func NodePackage(slug string) string {
	return orApp(strings.Trim(slugify(slug, func(r rune) bool { return strings.ContainsRune("-._~", r) }, '-'), "-._~"))
}

// PyDist es el nombre de distribución de pyproject.toml: letras, cifras, `-`, `_` y `.`, empezando y acabando en letra o cifra.
func PyDist(slug string) string {
	return orApp(strings.Trim(slugify(slug, func(r rune) bool { return strings.ContainsRune("-._", r) }, '-'), "-._"))
}

var pyReserved = setOf("False", "None", "True", "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else",
	"except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try",
	"while", "with", "yield", "match", "case", "type",
	// Módulos que el paquete taparía (o taparía al paquete) al importarlo desde la raíz del proyecto.
	"abc", "argparse", "array", "ast", "asyncio", "base64", "bisect", "builtins", "calendar", "cmd", "code", "codecs", "collections", "colorsys",
	"concurrent", "configparser", "contextlib", "copy", "csv", "ctypes", "dataclasses", "datetime", "decimal", "difflib", "dis", "email", "enum",
	"errno", "fnmatch", "fractions", "functools", "gc", "getopt", "glob", "gzip", "hashlib", "heapq", "hmac", "html", "http", "imp", "importlib",
	"inspect", "io", "ipaddress", "itertools", "json", "keyword", "locale", "logging", "math", "mimetypes", "multiprocessing", "numbers", "operator",
	"os", "pathlib", "pickle", "pip", "platform", "pprint", "queue", "random", "re", "select", "setuptools", "shlex", "shutil", "signal", "site",
	"smtplib", "socket", "sqlite3", "ssl", "stat", "statistics", "string", "struct", "subprocess", "sys", "sysconfig", "tempfile", "test", "tests",
	"textwrap", "threading", "time", "timeit", "token", "tokenize", "traceback", "types", "typing", "unittest", "urllib", "uuid", "venv", "warnings",
	"weakref", "xml", "zipfile", "zlib")

// PyPackage es el nombre del paquete que se importa: un identificador de Python en minúsculas, sin palabras reservadas ni módulos de la
// biblioteca estándar.
func PyPackage(slug string) string {
	p := orApp(strings.Trim(slugify(slug, func(rune) bool { return false }, '_'), "_"))
	if p[0] >= '0' && p[0] <= '9' {
		p = "p_" + p
	}
	if pyReserved[p] {
		p += "_app"
	}
	return p
}

func setOf(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// ---- el código de cada plantilla ----

func goFiles(n Names) map[string]string {
	return map[string]string{
		"go.mod": "module " + GoModule(n.Slug) + "\n\ngo 1.21\n",
		"main.go": `package main

import "fmt"

// Saludo es lo que imprime el programa; main_test.go lo comprueba.
func Saludo(nombre string) string {
	return "Hola, " + nombre
}

func main() {
	fmt.Println(Saludo("mundo"))
}
`,
		"main_test.go": `package main

import "testing"

func TestSaludo(t *testing.T) {
	if got, want := Saludo("jig"), "Hola, jig"; got != want {
` +
			"\t\tt.Errorf(\"Saludo = %q, se esperaba %q\", got, want)\n" + // idioma: no (código de la plantilla)
			`	}
}
`,
	}
}

func rustFiles(n Names) map[string]string {
	c := CrateName(n.Slug)
	return map[string]string{
		"Cargo.toml": fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\nedition = \"2021\"\npublish = false\n", c),
		// Con el Cargo.lock ya escrito, `cargo check --locked` pasa y el primer land no trae un archivo nuevo detrás.
		"Cargo.lock": fmt.Sprintf("# This file is automatically @generated by Cargo.\n# It is not intended for manual editing.\nversion = 3\n\n[[package]]\nname = %q\nversion = \"0.1.0\"\n", c),
		"src/main.rs": `/// Lo que imprime el programa; la prueba de abajo lo comprueba.
fn saludo(nombre: &str) -> String {
    format!("Hola, {nombre}")
}

fn main() {
    println!("{}", saludo("mundo"));
}

#[cfg(test)]
mod pruebas {
    use super::*;

    #[test]
` +
			"    fn saluda_por_su_nombre() {\n" + // idioma: no (código de la plantilla)
			`        assert_eq!(saludo("jig"), "Hola, jig");
    }
}
`,
	}
}

func nodeFiles(n Names) map[string]string {
	pkg, _ := json.MarshalIndent(map[string]any{
		"name": NodePackage(n.Slug), "version": "0.1.0", "private": true, "type": "module",
		"scripts": map[string]string{"build": "node --check src/index.js", "test": "node --test"},
	}, "", "  ")
	return map[string]string{
		"package.json": string(pkg) + "\n",
		"src/index.js": `import { fileURLToPath } from "node:url";

/** Lo que imprime el programa; index.test.js lo comprueba. */
export function saludo(nombre) {
  return ` + "`Hola, ${nombre}`" + `;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  console.log(saludo("mundo"));
}
`,
		"src/index.test.js": `import assert from "node:assert/strict";
import { test } from "node:test";

import { saludo } from "./index.js";

` +
			"test(\"saluda por su nombre\", () => {\n" + // idioma: no (código de la plantilla)
			`  assert.equal(saludo("jig"), "Hola, jig");
});
`,
	}
}

func pythonFiles(n Names) map[string]string {
	pkg := PyPackage(n.Slug)
	return map[string]string{
		"pyproject.toml":     fmt.Sprintf("[build-system]\nrequires = [\"setuptools>=61\"]\nbuild-backend = \"setuptools.build_meta\"\n\n[project]\nname = %q\nversion = \"0.1.0\"\nrequires-python = \">=3.9\"\n\n[tool.setuptools]\npackages = [%q]\n", PyDist(n.Slug), pkg),
		pkg + "/__init__.py": "from .nucleo import saludo\n\n__all__ = [\"saludo\"]\n",
		pkg + "/__main__.py": "from . import saludo\n\nprint(saludo(\"mundo\"))\n",
		pkg + "/nucleo.py": `def saludo(nombre: str) -> str:
` +
			"    \"\"\"Lo que imprime el programa; tests/test_nucleo.py lo comprueba.\"\"\"\n" + // idioma: no (código de la plantilla)
			`    return f"Hola, {nombre}"
`,
		"tests/__init__.py": "",
		"tests/test_nucleo.py": `import unittest

from ` + pkg + ` import saludo


class PruebaSaludo(unittest.TestCase):
    def test_saluda_por_su_nombre(self):
        self.assertEqual(saludo("jig"), "Hola, jig")


if __name__ == "__main__":
    unittest.main()
`,
	}
}
