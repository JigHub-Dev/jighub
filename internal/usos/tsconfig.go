package usos

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Los alias de `compilerOptions.paths` que apuntan dentro de node_modules son lo único de un tsconfig que cambia de proyecto:
// `"react": ["./node_modules/preact/compat"]` hace que `react` venga de preact. El resto renombra carpetas del propio proyecto.
// El archivo es de quien sube código, así que todo lleva tope: tamaño, cadena de `extends` (solo rutas relativas dentro del
// proyecto) y número de alias. Un paquete en `extends` no se sigue.
const (
	tsconfigBytes   = 64 << 10
	tsconfigChain   = 4 // archivos de una cadena de extends, contando el primero
	tsconfigAliases = 100
	tsconfigDirs    = 8  // carpetas por encima del archivo en las que se busca el tsconfig
	tsconfigFiles   = 16 // tsconfig.json y jsconfig.json que se miran en un proyecto de fuera
)

// tsAlias es una entrada de paths que apunta a un paquete: from y to llevan como mucho un «*».
type tsAlias struct{ from, to string }

// jsonc quita los comentarios y las comas sobrantes de un JSON «con comentarios», como el de un tsconfig.
func jsonc(src string) []byte {
	out := make([]byte, 0, len(src))
	comma := -1 // dónde quedó una coma que sobra si lo siguiente cierra
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(src) && src[j] != '"' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(src))
			out, comma, i = append(out, src[i:j]...), -1, j-1
		case strings.HasPrefix(src[i:], "//"):
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 3
			out = append(out, ' ')
		case c == ',':
			comma = len(out)
			out = append(out, c)
		default:
			if (c == '}' || c == ']') && comma >= 0 {
				out[comma] = ' '
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				comma = -1
			}
			out = append(out, c)
		}
	}
	return out
}

// tsPaths lee paths del tsconfig at, siguiendo extends. Como en TypeScript, quien declara paths sustituye a los de su base y
// en una lista de extends gana el último. ok dice si algún archivo de la cadena los declara.
func tsPaths(at string, read func(string) (string, bool), left *int) (paths map[string][]string, ok bool) {
	if *left <= 0 {
		return nil, false
	}
	*left--
	src, found := read(at)
	if !found || len(src) > tsconfigBytes {
		return nil, false
	}
	var d struct {
		Extends json.RawMessage `json:"extends"`
		Options struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(jsonc(src), &d) != nil {
		return nil, false
	}
	if d.Options.Paths != nil {
		return d.Options.Paths, true
	}
	var bases []string
	var one string
	if json.Unmarshal(d.Extends, &one) == nil {
		bases = []string{one}
	} else if json.Unmarshal(d.Extends, &bases) != nil {
		return nil, false
	}
	for i := len(bases) - 1; i >= 0 && i >= len(bases)-tsconfigChain; i-- {
		b := bases[i]
		if !strings.HasPrefix(b, "./") && !strings.HasPrefix(b, "../") {
			continue
		}
		b = path.Join(path.Dir(at), b)
		if b == ".." || strings.HasPrefix(b, "../") {
			continue
		}
		if !strings.HasSuffix(b, ".json") {
			b += ".json"
		}
		if paths, ok = tsPaths(b, read, left); ok {
			return paths, true
		}
	}
	return nil, false
}

// packageAliases deja de paths los que llevan a un paquete: cuenta el primer destino, que es el que TypeScript prueba antes.
func packageAliases(paths map[string][]string) []tsAlias {
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []tsAlias
	for _, k := range keys {
		to := paths[k]
		if len(to) == 0 || len(out) >= tsconfigAliases || len(k) > 200 || len(to[0]) > 300 || strings.Count(k, "*") > 1 || strings.Count(to[0], "*") > 1 {
			continue
		}
		i := strings.LastIndex("/"+to[0], "/node_modules/")
		if i < 0 {
			continue
		}
		target := strings.TrimSuffix((("/" + to[0])[i+len("/node_modules/"):]), "/")
		// Los @types son solo declaraciones, y una comilla rompería la sentencia que se reescribe.
		if target == "" || strings.HasPrefix(target, "@types/") || strings.HasPrefix(target, "*") || strings.ContainsAny(target, "\"'`\\\n\r") || slices.Contains(strings.Split(target, "/"), "..") {
			continue
		}
		out = append(out, tsAlias{from: k, to: trimJSExt(target)})
	}
	return out
}

// aliased dice a qué paquete lleva la especificación: gana la entrada exacta y, si no, el prefijo más largo.
func aliased(spec string, aliases []tsAlias) (string, bool) {
	best, out := -1, ""
	for _, a := range aliases {
		pre, suf, star := strings.Cut(a.from, "*")
		switch {
		case !star && spec == a.from:
			return a.to, true
		case star && len(spec) >= len(pre)+len(suf) && strings.HasPrefix(spec, pre) && strings.HasSuffix(spec, suf) && len(pre) > best:
			best, out = len(pre), strings.Replace(a.to, "*", spec[len(pre):len(spec)-len(suf)], 1)
		}
	}
	return out, best >= 0 && !strings.ContainsAny(out, "*\"'`")
}

// unalias reescribe en raw las importaciones que pasan por un alias con el paquete al que llevan. Las líneas no cambian.
func unalias(file, raw string, aliases []tsAlias) string {
	if len(aliases) == 0 {
		return raw
	}
	src := symbols.Normalize([]byte(raw))
	stmts := jsStatements(src, symbols.Mask(symbols.LangOf(file), src))
	slices.SortFunc(stmts, func(a, b jsStmt) int { return b.from - a.from }) // de atrás adelante: gana la que empieza después
	type change struct {
		at, n int
		to    string
	}
	var changes []change // de atrás adelante
	last := len(src)
	for _, s := range stmts {
		to, ok := aliased(s.spec, aliases)
		if !ok || s.to > last {
			continue
		}
		stmt := src[s.from:s.to]
		i := strings.LastIndex(stmt, s.spec)
		if i < 0 {
			continue
		}
		changes = append(changes, change{s.from + i, len(s.spec), to})
		last = s.from
	}
	if len(changes) == 0 {
		return src
	}
	var out strings.Builder
	done := 0
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		if c.at < done || c.at+c.n > len(src) || out.Len() > 2*symbols.MaxBytes { // un alias largo repetido no multiplica el archivo
			continue
		}
		out.WriteString(src[done:c.at])
		out.WriteString(c.to)
		done = c.at + c.n
	}
	out.WriteString(src[done:])
	return out.String()
}

// tsProject son los alias a paquetes de un proyecto, por la carpeta de su tsconfig.json o jsconfig.json.
type tsProject map[string][]tsAlias

// near son los alias que valen para file: los del tsconfig más cercano por encima, aunque no declare ninguno.
func (t tsProject) near(file string) []tsAlias {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if a, ok := t[dir]; ok {
			return a
		}
		if dir == "." || dir == "/" {
			return nil
		}
	}
}

// reaches dice si por este alias se puede llegar a pkg.
func (a tsAlias) reaches(pkg string) bool {
	pre, _, star := strings.Cut(a.to, "*")
	return a.to == pkg || strings.HasPrefix(a.to, pkg+"/") || star && strings.HasPrefix(pkg+"/", pre)
}

// importKeys son las claves del índice con las que puede estar apuntada una importación que por algún alias llegue a pkg: exactas,
// y comienzos cuando el «*» cae en el nombre del paquete. Un «*» a secas no se mira: llevaría a todos los archivos.
func (t tsProject) importKeys(pkg string) (exact, prefixes []string) {
	for _, aliases := range t {
		for _, a := range aliases {
			pre, _, star := strings.Cut(a.from, "*")
			if !a.reaches(pkg) || pre == "" || strings.HasPrefix(pre, ".") || strings.HasPrefix(pre, "/") {
				continue
			}
			parts := strings.SplitN(pre, "/", 3)
			whole := !star || !strings.HasPrefix(pre, "@") && len(parts) > 1 || len(parts) > 2
			if key := symbols.ImportKey(symbols.JavaScript, pre); whole {
				exact = appendNew(exact, key)
			} else {
				prefixes = appendNew(prefixes, "@js:"+pre)
			}
		}
	}
	slices.Sort(exact) // el mapa no tiene orden
	slices.Sort(prefixes)
	return exact, prefixes
}

// dependsJS dice si algún package.json declara alguno de esos paquetes.
func dependsJS(manifests []manifest, pkgs []string) bool {
	for _, m := range jsPkgs(manifests) {
		for _, name := range pkgs {
			if _, ok := m.Deps[name]; ok {
				return true
			}
		}
	}
	return false
}

// aliasedFiles son los archivos JS y TS de p que importan algo que por un alias llega a alguno de pkgs. Lo exportado por omisión
// se importa así sin nombrar ni el símbolo ni el paquete: solo lo dicen sus claves de importación.
func (s Search) aliasedFiles(ctx context.Context, p store.Project, t tsProject, pkgs []string) ([]versionOf, error) {
	var exact, prefixes []string
	for _, pkg := range pkgs {
		e, pre := t.importKeys(pkg)
		exact, prefixes = append(exact, e...), append(prefixes, pre...)
	}
	if len(exact) == 0 && len(prefixes) == 0 {
		return nil, nil
	}
	return s.versions(ctx, `SELECT f.path, f.tx FROM symbol_file f
		JOIN path_current c ON c.project_id = f.project_id AND c.path = f.path AND c.tx = f.tx AND c.live
		WHERE f.project_id = $1 AND f.lang = ANY($2::text[])
		  AND (f.words && $3::text[] OR EXISTS (SELECT 1 FROM unnest(f.words) w, unnest($4::text[]) pre WHERE starts_with(w, pre)))
		ORDER BY f.path LIMIT $5`, p.ID, familyLangs(famJS), exact, prefixes, maxCandidates+1)
}

// withFirst pone first delante de rest, sin repetir rutas.
func withFirst(first, rest []versionOf) []versionOf {
	seen := map[string]bool{}
	for _, v := range first {
		seen[v.path] = true
	}
	for _, v := range rest {
		if !seen[v.path] {
			first = append(first, v)
		}
	}
	return first
}

// reach dice si por algún alias se puede llegar a alguno de esos paquetes.
func (t tsProject) reach(pkgs []string) bool {
	for _, aliases := range t {
		for _, a := range aliases {
			if slices.ContainsFunc(pkgs, a.reaches) {
				return true
			}
		}
	}
	return false
}

// uses mira cada archivo con sus alias deshechos, para que una importación por alias cuente como la del paquete, y devuelve las
// líneas como están escritas.
func (t tsProject) uses(analyze func(path, src string) (File, bool)) func(path, src string) (File, bool) {
	if len(t) == 0 {
		return analyze
	}
	return func(file, raw string) (File, bool) {
		plain := unalias(file, raw, t.near(file))
		f, ok := analyze(file, plain)
		if !ok || plain == raw {
			return f, ok
		}
		written := strings.Split(symbols.Normalize([]byte(raw)), "\n")
		for _, list := range [][]Line{f.Imports, f.Lines} {
			for i, l := range list {
				if l.Line >= 1 && l.Line <= len(written) {
					list[i].Text = symbols.LineText(written[l.Line-1])
				}
			}
		}
		return f, ok
	}
}

// projectAliases lee los alias a paquetes de un proyecto de fuera; nil si por ninguno se llega a pkgs. Cada archivo leído cuenta
// en reads. partial: había más tsconfig de los que se miran o alguno no se pudo leer.
func (s Search) projectAliases(ctx context.Context, p store.Project, pkgs []string, reads *int) (out tsProject, partial bool, err error) {
	defer ajeno.Red("usos.tsconfig", func(e error) { out, partial, err = nil, true, e })
	return s.projectAliasesHere(ctx, p, pkgs, reads)
}

func (s Search) projectAliasesHere(ctx context.Context, p store.Project, pkgs []string, reads *int) (tsProject, bool, error) {
	list, err := s.versions(ctx, `SELECT path, tx FROM path_current
		WHERE project_id = $1 AND live AND name_lower = ANY($2::text[]) AND path NOT LIKE '%node_modules/%'
		ORDER BY length(path), path LIMIT $3`, p.ID, []string{"tsconfig.json", "jsconfig.json"}, tsconfigFiles+1)
	if err != nil || len(list) == 0 {
		return nil, false, err
	}
	partial := len(list) > tsconfigFiles
	if partial {
		list = list[:tsconfigFiles]
	}
	known := map[string]uint64{}
	for _, v := range list {
		known[v.path] = uint64(v.tx)
	}
	read := func(at string) (string, bool) {
		tx, ok := known[at]
		if !ok { // la base de un extends: tsconfig.base.json y parecidos
			base, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND path = $2 LIMIT 1`, p.ID, at)
			if err != nil || len(base) == 0 {
				return "", false
			}
			tx = uint64(base[0].tx)
		}
		if ctx.Err() != nil || *reads >= maxReads {
			partial = true
			return "", false
		}
		*reads++
		data, _, err := s.JD.ReadFile(ctx, p.JigdProject, tx, at, tsconfigBytes+1)
		if err != nil || len(data) > tsconfigBytes {
			partial = true
			return "", false
		}
		return string(data), true
	}
	out := tsProject{}
	for _, v := range list {
		dir := path.Dir(v.path)
		if _, has := out[dir]; has && path.Base(v.path) == "jsconfig.json" {
			continue // en la misma carpeta manda tsconfig.json
		}
		left := tsconfigChain
		paths, _ := tsPaths(v.path, read, &left)
		out[dir] = packageAliases(paths)
	}
	if !out.reach(pkgs) {
		return nil, partial, ctx.Err()
	}
	return out, partial, ctx.Err()
}

// tsAliases lee los alias a paquetes que valen para file: los del tsconfig.json (o jsconfig.json) más cercano por encima.
// Lo que no se puede leer no cuenta: sin alias la respuesta es la de siempre.
func (s Search) tsAliases(ctx context.Context, p store.Project, file string) []tsAlias {
	var near []string
	for dir, n := path.Dir(file), 0; n < tsconfigDirs; dir, n = path.Dir(dir), n+1 {
		near = append(near, path.Join(dir, "tsconfig.json"), path.Join(dir, "jsconfig.json"))
		if dir == "." || dir == "/" {
			break
		}
	}
	read := func(at string) (string, bool) {
		list, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND path = $2 LIMIT 1`, p.ID, at)
		if err != nil || len(list) == 0 {
			return "", false
		}
		data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(list[0].tx), at, tsconfigBytes+1)
		if err != nil || len(data) > tsconfigBytes {
			return "", false
		}
		return string(data), true
	}
	list, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND path = ANY($2::text[]) LIMIT $3`, p.ID, near, len(near))
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, v := range list {
		have[v.path] = true
	}
	i := slices.IndexFunc(near, func(c string) bool { return have[c] })
	if i < 0 {
		return nil
	}
	left := tsconfigChain
	paths, _ := tsPaths(near[i], read, &left)
	return packageAliases(paths)
}
