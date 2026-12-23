package symbols

// «Ir al paquete o módulo» desde una importación (docs/diseno/SIMBOLOS.md): qué carpeta o archivo del propio proyecto trae cada
// una. Se lee el texto del archivo (y el go.mod o el tsconfig de encima) y se pregunta si las rutas candidatas existen. No compila ni
// ejecuta nada, y ante la duda no se enlaza: lo que no se encuentra en el proyecto se deja sin destino.

import (
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
)

// Import es una importación de un archivo y, si lo que trae está en el proyecto, adónde lleva.
type Import struct {
	Name string `json:"name"`             // lo escrito: la ruta o el módulo
	Line int    `json:"line"`             // desde 1
	Path string `json:"path,omitempty"`   // archivo o carpeta del proyecto ("" si no está; "." es la raíz)
	Dir  bool   `json:"folder,omitempty"` // Path es una carpeta
}

// Kinds de Stat.
const (
	StatFile = "file"
	StatDir  = "dir"
)

// Tree es lo que hace falta saber del proyecto para resolver: qué hay en una ruta ("file", "dir" o "") y leer un archivo.
type Tree struct {
	Stat func(p string) string
	Read func(p string) []byte
}

const (
	maxModules       = 100  // importaciones que se miran de un archivo
	maxModuleLookups = 300  // y preguntas al árbol en total
	maxModuleName    = 300  // bytes de un nombre
	maxImportLine    = 1000 // una línea más larga no se mira
)

// moduleRef es una importación con las rutas en las que podría estar, por orden.
type moduleRef struct {
	Import
	candidates []moduleTarget
}

type moduleTarget struct {
	path string
	dir  bool
}

var (
	jsModuleRE    = regexp.MustCompile(`(?:^|[^\w$.])(from|import|require)\s*\(?\s*["']([^"'\n]+)["']`)
	pyFromLineRE  = regexp.MustCompile(`^\s*from\s+(\.*[\w.]*)\s+import\b`)
	pyPlainLineRE = regexp.MustCompile(`^\s*import\s+([\w. ,]+)`)
	jvmImportRE   = regexp.MustCompile(`^\s*import\s+(static\s+)?([A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*)(\.\*)?`)
	cIncludeRE    = regexp.MustCompile(`^\s*#\s*(?:include|import)\s*(["<])([^">\n]+)[">]`)
	rustModRE     = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_]\w*)\s*;`)
	rustUseRE     = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+(crate(?:::[A-Za-z_]\w*)+)`)
	rubyRequireRE = regexp.MustCompile(`^\s*(require_relative|require)\s*\(?\s*["']([^"'\n]+)["']`)
	phpRequireRE  = regexp.MustCompile(`\b(require|include)(?:_once)?\s*\(?\s*(?:__DIR__\s*\.\s*)?["']([^"'\n$]+)["']`)
	swiftImportRE = regexp.MustCompile(`^\s*(?:@testable\s+)?import\s+(?:(?:class|struct|func|enum|protocol)\s+)?([A-Za-z_]\w*)`)
	goModuleRE    = regexp.MustCompile(`(?m)^[ \t]*module[ \t]+"?([^\s"]+)"?`)
)

// within une y limpia una ruta del repositorio; "" si se sale de él.
func within(dir, rel string) string {
	if strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") || len(rel) > maxModuleName {
		return ""
	}
	p := path.Join(dir, rel)
	if p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return ""
	}
	if p == "" {
		return "."
	}
	return p
}

// ResolveImports son las importaciones del archivo from, con contenido src, y adónde llevan las que están en el proyecto.
func ResolveImports(from string, src []byte, tree Tree) (out []Import) {
	// Sin plazo: tree es de quien llama y no puede seguir usándose en otra goroutine después de volver.
	defer ajeno.Red("symbols.imports", func(error) { out = nil })
	return resolveImportsHere(from, src, tree)
}

func resolveImportsHere(from string, src []byte, tree Tree) []Import {
	lang := LangOf(from)
	if len(src) > MaxBytes || lang == "" {
		return nil
	}
	refs := moduleRefs(lang, from, normalize(src))
	if len(refs) == 0 {
		return nil
	}
	seen, lookups := map[string]string{}, 0
	stat := func(p string) string {
		if p == "." {
			return StatDir
		}
		if k, ok := seen[p]; ok {
			return k
		}
		if lookups >= maxModuleLookups {
			return ""
		}
		lookups++
		seen[p] = tree.Stat(p)
		return seen[p]
	}
	switch lang {
	case Go, Templ:
		goTargets(refs, from, stat, tree.Read)
	case JavaScript, TypeScript:
		aliasTargets(refs, from, stat, tree.Read) // alias.go
	}
	out := make([]Import, 0, len(refs))
	for _, r := range refs {
		im := r.Import
		for _, c := range r.candidates {
			want := StatFile
			if c.dir {
				want = StatDir
			}
			if c.path != "" && c.path != from && stat(c.path) == want {
				im.Path, im.Dir = c.path, c.dir
				break
			}
		}
		// De los paquetes de JavaScript solo se dice lo que un alias trae del propio proyecto.
		if im.Path == "" && (lang == JavaScript || lang == TypeScript) && !strings.HasPrefix(im.Name, ".") {
			continue
		}
		out = append(out, im)
	}
	return out
}

// goTargets pone como candidata la carpeta del módulo propio: la que dice el go.mod más cercano cuyo módulo cubre la ruta.
func goTargets(refs []moduleRef, from string, stat func(string) string, read func(string) []byte) {
	type module struct{ name, dir string }
	var mods []module
	for dir, depth := path.Dir(from), 0; depth < 20; dir, depth = path.Dir(dir), depth+1 {
		if p := path.Join(dir, "go.mod"); stat(p) == StatFile {
			if m := goModuleRE.FindSubmatch(read(p)); m != nil {
				mods = append(mods, module{string(m[1]), dir})
			}
		}
		if dir == "." || dir == "/" {
			break
		}
	}
	for i := range refs {
		for _, m := range mods {
			rest, ok := strings.CutPrefix(refs[i].Name, m.name)
			if !ok || rest != "" && rest[0] != '/' {
				continue
			}
			refs[i].candidates = []moduleTarget{{within(m.dir, strings.TrimPrefix(rest, "/")), true}}
			break
		}
	}
}

// moduleRefs lee las importaciones. Las expresiones miran la línea tal cual y la enmascarada dice si era código o comentario.
func moduleRefs(lang, from, text string) []moduleRef {
	var out []moduleRef
	add := func(name string, line int, candidates ...moduleTarget) {
		if len(out) < maxModules && name != "" && len(name) <= maxModuleName {
			out = append(out, moduleRef{Import{Name: name, Line: line}, candidates})
		}
	}
	if lang == Go || lang == Templ {
		fset := token.NewFileSet()
		f, _ := parser.ParseFile(fset, "x.go", text, parser.ImportsOnly)
		if f == nil {
			return nil
		}
		for _, im := range f.Imports {
			if spec, err := strconv.Unquote(im.Path.Value); err == nil {
				add(spec, fset.PositionFor(im.Path.Pos(), false).Line)
			}
		}
		return out
	}
	cfg, ok := maskOf(lang)
	if !ok {
		return nil
	}
	lines, masked := strings.Split(text, "\n"), strings.Split(mask(text, cfg), "\n")
	dir := path.Dir(from)
	file := func(p string) moduleTarget { return moduleTarget{p, false} }
	folder := func(p string) moduleTarget { return moduleTarget{p, true} }
	jvmRoot, jvmRooted := "", false
	for i, l := range lines {
		if len(l) > maxImportLine || len(out) >= maxModules {
			continue
		}
		m := masked[i]
		// code dice si lo que empieza en at es código: el enmascarado borra comentarios y cadenas.
		code := func(at int) bool { return at < len(m) && m[at] == l[at] }
		n := i + 1
		switch lang {
		case JavaScript, TypeScript:
			for _, g := range jsModuleRE.FindAllStringSubmatchIndex(l, 10) {
				spec := l[g[4]:g[5]]
				if !code(g[2]) {
					continue
				}
				if strings.HasPrefix(spec, ".") {
					add(spec, n, jsTargets(dir, spec)...)
				} else { // un paquete o un alias del tsconfig: sus candidatas las pone aliasTargets
					add(spec, n)
				}
			}
		case Python:
			if g := pyFromLineRE.FindStringSubmatch(m); g != nil {
				add(g[1], n, pyTargets(dir, g[1])...)
			} else if g := pyPlainLineRE.FindStringSubmatch(m); g != nil {
				for part := range strings.SplitSeq(g[1], ",") {
					if fields := strings.Fields(part); len(fields) > 0 {
						add(fields[0], n, pyTargets(dir, fields[0])...)
					}
				}
			}
		case Java, Kotlin:
			if !jvmRooted {
				if rest, ok := strings.CutPrefix(strings.TrimSpace(m), "package "); ok {
					pkg := strings.ReplaceAll(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), ";")), ".", "/")
					switch {
					case dir == pkg:
						jvmRoot, jvmRooted = ".", true
					case strings.HasSuffix(dir, "/"+pkg):
						jvmRoot, jvmRooted = strings.TrimSuffix(dir, "/"+pkg), true
					}
				}
			}
			g := jvmImportRE.FindStringSubmatch(m)
			if g == nil {
				continue
			}
			roots := []string{".", "src/main/java", "src/main/kotlin", "src"}
			if jvmRooted {
				roots = append([]string{jvmRoot}, roots...)
			}
			rel := strings.ReplaceAll(g[2], ".", "/")
			var c []moduleTarget
			for _, root := range roots {
				switch {
				case g[3] != "" && g[1] == "": // paquete.*
					c = append(c, folder(within(root, rel)))
				default:
					c = append(c, file(within(root, rel+".java")), file(within(root, rel+".kt")))
					if parent := path.Dir(rel); parent != "." { // import static a.B.metodo, clases anidadas
						c = append(c, file(within(root, parent+".java")), file(within(root, parent+".kt")))
					}
				}
			}
			add(g[2]+g[3], n, c...)
		case C, Cpp:
			g := cIncludeRE.FindStringSubmatch(l)
			if g == nil || !strings.HasPrefix(strings.TrimSpace(m), "#") {
				continue
			}
			var c []moduleTarget
			if g[1] == `"` {
				c = append(c, file(within(dir, g[2])), file(within(".", g[2])))
			}
			add(g[2], n, append(c, file(within("include", g[2])), file(within("src", g[2])))...)
		case Rust:
			if g := rustModRE.FindStringSubmatch(m); g != nil {
				base := dir
				if s := stem(path.Base(from)); s != "mod" && s != "lib" && s != "main" {
					base = path.Join(dir, s)
				}
				add(g[1], n, file(within(base, g[1]+".rs")), file(within(base, g[1]+"/mod.rs")))
			} else if g := rustUseRE.FindStringSubmatch(m); g != nil {
				root := "src"
				if at := strings.LastIndex("/"+from, "/src/"); at >= 0 {
					root = from[:at] + "src"
				}
				parts := strings.Split(g[1], "::")[1:]
				var c []moduleTarget
				for k := min(len(parts), 8); k > 0; k-- { // lo último puede ser un elemento del módulo
					rel := strings.Join(parts[:k], "/")
					c = append(c, file(within(root, rel+".rs")), file(within(root, rel+"/mod.rs")))
				}
				add(g[1], n, c...)
			}
		case Ruby:
			g := rubyRequireRE.FindStringSubmatchIndex(l)
			if g == nil || !code(g[2]) {
				continue
			}
			kind, spec := l[g[2]:g[3]], l[g[4]:g[5]]
			rel := strings.TrimSuffix(spec, ".rb") + ".rb"
			if kind == "require_relative" {
				add(spec, n, file(within(dir, rel)))
			} else {
				add(spec, n, file(within("lib", rel)), file(within(".", rel)))
			}
		case PHP:
			g := phpRequireRE.FindStringSubmatchIndex(l)
			if g == nil || !code(g[2]) {
				continue
			}
			spec := l[g[4]:g[5]]
			add(spec, n, file(within(dir, strings.TrimPrefix(spec, "/"))), file(within(".", strings.TrimPrefix(spec, "/"))))
		case Swift:
			if g := swiftImportRE.FindStringSubmatch(m); g != nil {
				add(g[1], n, folder(within("Sources", g[1])))
			}
		}
	}
	return out
}

// jsTargets son las rutas de una importación relativa de JavaScript o TypeScript.
func jsTargets(dir, spec string) []moduleTarget {
	base := within(dir, spec)
	if base == "" {
		return nil
	}
	c := []moduleTarget{{base, false}}
	exts := []string{".ts", ".tsx", ".js", ".jsx", ".d.ts", ".mts", ".cts", ".mjs", ".cjs"}
	if ext := path.Ext(base); ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" { // TypeScript importa el .ts como .js
		for _, e := range []string{".ts", ".tsx", ".mts", ".cts"} {
			c = append(c, moduleTarget{stem(base) + e, false})
		}
	}
	if base != "." {
		for _, e := range exts {
			c = append(c, moduleTarget{base + e, false})
		}
	}
	for _, e := range exts[:4] {
		c = append(c, moduleTarget{path.Join(base, "index"+e), false})
	}
	return append(c, moduleTarget{base, true})
}

// pyTargets: con puntos delante, desde la carpeta del archivo; sin ellos, desde la raíz, desde `src` o desde su carpeta.
func pyTargets(dir, spec string) []moduleTarget {
	rest := strings.TrimLeft(spec, ".")
	dots := len(spec) - len(rest)
	rest = strings.ReplaceAll(rest, ".", "/")
	roots := []string{".", "src", dir}
	if dots > 0 {
		base := dir
		for range min(dots, 20) - 1 {
			if base == "." {
				return nil
			}
			base = path.Dir(base)
		}
		roots = []string{base}
	}
	var c []moduleTarget
	for _, root := range roots {
		p := within(root, rest)
		if p == "" {
			continue
		}
		if rest != "" {
			c = append(c, moduleTarget{p + ".py", false})
		}
		c = append(c, moduleTarget{path.Join(p, "__init__.py"), false}, moduleTarget{p, true})
	}
	return c
}
