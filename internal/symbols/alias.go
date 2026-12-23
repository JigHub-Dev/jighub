package symbols

// Alias de importación de un proyecto de JavaScript o TypeScript: `compilerOptions.paths` y `baseUrl` del tsconfig.json (o
// jsconfig.json) más cercano, para que `@/components/Boton` lleve a su archivo. El tsconfig es de quien sube código: todo
// lleva tope y lo que no se entiende se deja sin enlazar.

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	tsChain   = 4   // archivos de una cadena de extends, contando el primero
	tsDirs    = 8   // carpetas por encima del archivo en las que se busca el tsconfig
	tsRefs    = 3   // referencias que se siguen si el de la carpeta no declara alias (plantillas de Vite)
	tsPattern = 100 // entradas de paths que se miran
	tsTargets = 4   // destinos de una entrada
)

// tsOptions es lo que de un tsconfig cambia adónde lleva una importación.
type tsOptions struct {
	paths    map[string][]string
	pathsDir string // carpeta de quien declara paths: sin baseUrl, sus destinos salen de ahí
	base     string // baseUrl, como carpeta del proyecto
	hasBase  bool
}

func (o tsOptions) empty() bool { return o.paths == nil && !o.hasBase }

// readTSOptions lee at siguiendo sus extends relativos. Como en TypeScript, cada opción que declara un archivo sustituye a la
// de su base, y en una lista de extends gana el último. refs son las carpetas o archivos de `references`.
func readTSOptions(at string, stat func(string) string, read func(string) []byte, left *int) (o tsOptions, refs []string) {
	if *left <= 0 || stat(at) != StatFile {
		return o, nil
	}
	*left--
	src := read(at)
	var d struct {
		Extends    json.RawMessage `json:"extends"`
		References []struct {
			Path string `json:"path"`
		} `json:"references"`
		Options struct {
			BaseURL *string             `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if len(src) > maxGoMod || json.Unmarshal(JSONC(string(src)), &d) != nil {
		return o, nil
	}
	dir := path.Dir(at)
	if d.Options.Paths != nil {
		o.paths, o.pathsDir = d.Options.Paths, dir
	}
	if d.Options.BaseURL != nil {
		if b := within(dir, *d.Options.BaseURL); b != "" {
			o.base, o.hasBase = b, true
		}
	}
	for _, r := range d.References {
		if p := within(dir, r.Path); p != "" && len(refs) < tsRefs {
			refs = append(refs, p)
		}
	}
	var bases []string
	var one string
	if json.Unmarshal(d.Extends, &one) == nil {
		bases = []string{one}
	} else if json.Unmarshal(d.Extends, &bases) != nil {
		return o, refs
	}
	for i := len(bases) - 1; i >= 0 && i >= len(bases)-tsChain; i-- {
		if o.paths != nil && o.hasBase {
			break
		}
		if !strings.HasPrefix(bases[i], "./") && !strings.HasPrefix(bases[i], "../") {
			continue // un paquete
		}
		b := within(dir, bases[i])
		if b == "" {
			continue
		}
		if !strings.HasSuffix(b, ".json") {
			b += ".json"
		}
		from, _ := readTSOptions(b, stat, read, left)
		if o.paths == nil {
			o.paths, o.pathsDir = from.paths, from.pathsDir
		}
		if !o.hasBase {
			o.base, o.hasBase = from.base, from.hasBase
		}
	}
	return o, refs
}

// nearestTSOptions son las del tsconfig.json o jsconfig.json más cercano por encima de from, declare alias o no.
func nearestTSOptions(from string, stat func(string) string, read func(string) []byte) tsOptions {
	for dir, n := path.Dir(from), 0; n < tsDirs; dir, n = path.Dir(dir), n+1 {
		for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
			at := path.Join(dir, name)
			if stat(at) != StatFile {
				continue
			}
			left := tsChain
			o, refs := readTSOptions(at, stat, read, &left)
			for _, ref := range refs {
				if !o.empty() {
					break
				}
				if stat(ref) == StatDir {
					ref = path.Join(ref, "tsconfig.json")
				}
				left = tsChain
				o, _ = readTSOptions(ref, stat, read, &left)
			}
			return o
		}
		if dir == "." || dir == "/" {
			break
		}
	}
	return tsOptions{}
}

// pattern es la entrada de paths que vale para spec y lo que cae en su «*»: la exacta y, si no, la de prefijo más largo.
func (o tsOptions) pattern(spec string) (targets []string, star string) {
	keys := make([]string, 0, len(o.paths))
	for k := range o.paths {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	best := -1
	for _, k := range keys[:min(len(keys), tsPattern)] {
		pre, suf, wild := strings.Cut(k, "*")
		switch {
		case !wild && k == spec:
			return o.paths[k], ""
		case wild && len(spec) >= len(pre)+len(suf) && strings.HasPrefix(spec, pre) && strings.HasSuffix(spec, suf) && len(pre) > best:
			best, targets, star = len(pre), o.paths[k], spec[len(pre):len(spec)-len(suf)]
		}
	}
	return targets, star
}

// roots son las rutas del proyecto, tal como salen de lo escrito, que el tsconfig da a una importación que no es relativa: las
// de la entrada de paths que vale (paths) o, sin ninguna, spec desde baseUrl.
func (o tsOptions) roots(spec string) (out []string, paths bool) {
	if targets, star := o.pattern(spec); targets != nil {
		root := o.pathsDir
		if o.hasBase {
			root = o.base
		}
		for _, to := range targets[:min(len(targets), tsTargets)] {
			if strings.Contains(to, "node_modules") || len(to) > maxModuleName {
				continue
			}
			if p := within(root, strings.Replace(to, "*", star, 1)); p != "" {
				out = append(out, p)
			}
		}
		return out, true
	}
	if o.hasBase {
		if p := within(o.base, spec); p != "" && p != "." {
			out = []string{p}
		}
	}
	return out, false
}

// candidates son los archivos y carpetas en los que puede estar lo que roots dice.
func (o tsOptions) candidates(spec string, stat func(string) string) []moduleTarget {
	roots, paths := o.roots(spec)
	var out []moduleTarget
	if paths {
		for _, p := range roots {
			out = append(out, jsTargets(".", p)...)
		}
		return out
	}
	if len(roots) == 0 {
		return nil
	}
	p := roots[0]
	// Con baseUrl casi todo lo suelto es un paquete: no se gasta en él lo que cuesta probar todas las extensiones.
	if first, _, deeper := strings.Cut(spec, "/"); deeper {
		if stat(within(o.base, first)) != StatDir {
			return nil
		}
		return jsTargets(".", p)
	}
	for _, tail := range []string{".ts", ".tsx", ".js", "/index.ts", "/index.tsx", "/index.js"} {
		out = append(out, moduleTarget{p + tail, false})
	}
	return out
}

// aliasImports es lo que from trae por un alias de su tsconfig, para ordenar definiciones y atribuir llamadas: fromImports solo
// ve las relativas. Sin importaciones sueltas no se lee nada.
func aliasImports(from string, src []byte, stat func(string) string, read func(string) []byte) []fromImport {
	if lang := LangOf(from); lang != JavaScript && lang != TypeScript || len(src) > MaxBytes {
		return nil
	}
	var o tsOptions
	var out []fromImport
	loaded, specs, text := false, 0, normalize(src)
	for _, re := range []*regexp.Regexp{JSImportRE, JSExportRE, JSRequireRE} {
		for _, m := range re.FindAllStringSubmatch(text, maxFromImports) {
			if strings.HasPrefix(m[2], ".") || specs >= maxModules {
				continue
			}
			if !loaded {
				o, loaded = nearestTSOptions(from, stat, read), true
			}
			if o.empty() {
				return nil
			}
			specs++
			roots, _ := o.roots(m[2])
			if len(roots) == 0 {
				continue
			}
			names := importedNames(m[1])
			for _, p := range roots {
				if p != "." && len(out) < maxFromImports {
					out = append(out, fromImport{target: jsStem(p), names: names})
				}
			}
		}
	}
	return out
}

// aliasTargets pone las candidatas de las importaciones que no son relativas, si el tsconfig de from dice adónde van.
func aliasTargets(refs []moduleRef, from string, stat func(string) string, read func(string) []byte) {
	if !slices.ContainsFunc(refs, func(r moduleRef) bool { return !strings.HasPrefix(r.Name, ".") }) {
		return
	}
	o := nearestTSOptions(from, stat, read)
	if o.empty() {
		return
	}
	for i := range refs {
		if !strings.HasPrefix(refs[i].Name, ".") {
			refs[i].candidates = o.candidates(refs[i].Name, stat)
		}
	}
}
