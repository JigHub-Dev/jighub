package lockfile

import (
	"context"
	"maps"
	"slices"
	"strings"
)

// pep503 normaliza un nombre de PyPI: minúsculas y cualquier racha de "-", "_" o "." queda en "-".
func pep503(name string) string {
	var sb strings.Builder
	sep := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if r == '-' || r == '_' || r == '.' {
			sep = true
			continue
		}
		if sep {
			sb.WriteByte('-')
			sep = false
		}
		sb.WriteRune(r)
	}
	if sep {
		sb.WriteByte('-')
	}
	return sb.String()
}

// poetryDev: hasta poetry 1.4 lo dice "category"; desde 2.0, "groups".
func poetryDev(top map[string]any) bool {
	if tomlString(top["category"]) == "dev" {
		return true
	}
	groups, _ := top["groups"].([]any)
	return len(groups) > 0 && !slices.ContainsFunc(groups, func(g any) bool { return tomlString(g) == "main" })
}

// poetry.lock no dice qué es directo: se infiere.
func parsePoetry(ctx context.Context, b *builder, data []byte) error {
	packages, err := readTOMLPackages(ctx, b, data)
	if err != nil {
		return err
	}
	ids := make([]int, len(packages))
	for n, p := range packages {
		ids[n] = -1
		if tomlString(p.sub["source"]["type"]) == "directory" {
			continue
		}
		ids[n] = b.add(pep503(tomlString(p.top["name"])), tomlString(p.top["version"]), poetryDev(p.top))
	}
	for n, p := range packages {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		for name := range p.sub["dependencies"] {
			b.edgeName(ids[n], pep503(name))
		}
	}
	b.inferDirect()
	return nil
}

// uvLocal dice si el paquete es el propio proyecto, un miembro del espacio de trabajo o una carpeta local.
func uvLocal(top map[string]any) bool {
	source, _ := top["source"].(map[string]any)
	return source["editable"] != nil || source["virtual"] != nil || source["directory"] != nil
}

// uvRefs recorre una lista de {name = "...", version = "..."}; sin versión vale cualquiera de ese nombre.
func uvRefs(b *builder, list any, fn func(int)) {
	items, _ := list.([]any)
	for _, item := range items {
		m, _ := item.(map[string]any)
		name := pep503(tomlString(m["name"]))
		if v := tomlString(m["version"]); v != "" {
			fn(b.find(name, v))
		} else {
			b.eachNamed(name, fn)
		}
	}
}

func parseUV(ctx context.Context, b *builder, data []byte) error {
	packages, err := readTOMLPackages(ctx, b, data)
	if err != nil {
		return err
	}
	ids := make([]int, len(packages))
	for n, p := range packages {
		ids[n] = -1
		if !uvLocal(p.top) {
			ids[n] = b.add(pep503(tomlString(p.top["name"])), tomlString(p.top["version"]), false)
		}
	}
	var prod, dev []int
	local := false
	for n, p := range packages {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		own := uvLocal(p.top)
		local = local || own
		use := func(to int) { b.edge(ids[n], to) }
		if own {
			use = func(to int) {
				if to >= 0 && len(prod) < maxEdges {
					prod = append(prod, to)
					b.direct(to)
				}
			}
		}
		uvRefs(b, p.top["dependencies"], use)
		for _, list := range p.sub["optional-dependencies"] {
			uvRefs(b, list, use)
		}
		if !own {
			continue
		}
		for _, list := range p.sub["dev-dependencies"] {
			uvRefs(b, list, func(to int) {
				if to >= 0 && len(dev) < maxEdges {
					dev = append(dev, to)
					b.direct(to)
				}
			})
		}
	}
	if !local {
		b.inferDirect()
		return nil
	}
	b.markDev(prod, dev)
	return nil
}

// Pipfile.lock: ni directos ni quién requiere a quién.
func parsePipfile(ctx context.Context, b *builder, data []byte) error {
	type pin struct {
		Version string `json:"version"`
	}
	var lock struct {
		Default map[string]pin `json:"default"`
		Develop map[string]pin `json:"develop"`
	}
	if err := readJSON(data, &lock); err != nil {
		return err
	}
	for n, section := range []map[string]pin{lock.Default, lock.Develop} {
		for _, name := range slices.Sorted(maps.Keys(section)) {
			if v, ok := strings.CutPrefix(section[name].Version, "=="); ok {
				b.add(pep503(name), v, n == 1)
			}
		}
	}
	return ctx.Err()
}

func pyNameByte(c byte) bool { return bareKeyByte(c) || c == '.' }

// pinned lee "nombre[extras]==versión ; marcador"; cualquier otra forma no está fijada.
func pinned(line string) (name, version string, ok bool) {
	i := 0
	for i < len(line) && pyNameByte(line[i]) {
		i++
	}
	name, rest := line[:i], strings.TrimSpace(line[i:])
	if strings.HasPrefix(rest, "[") {
		j := strings.IndexByte(rest, ']')
		if j < 0 {
			return "", "", false
		}
		rest = strings.TrimSpace(rest[j+1:])
	}
	v, ok := strings.CutPrefix(rest, "==")
	if !ok || strings.HasPrefix(v, "=") {
		return "", "", false
	}
	v = strings.TrimSpace(v)
	if end := strings.IndexAny(v, " \t;,#\\"); end >= 0 {
		v = v[:end]
	}
	if name == "" || v == "" || strings.Contains(v, "*") {
		return "", "", false
	}
	return pep503(name), v, true
}

// requirementsParser lee requirements*.txt, solo las líneas fijadas con "==". Los comentarios "# via" de pip-compile dicen
// quién trajo cada paquete; sin ellos todo lo escrito cuenta como directo. "-dev" o "-test" en el nombre: desarrollo.
func requirementsParser(base string) func(context.Context, *builder, []byte) error {
	stem := strings.TrimSuffix(strings.TrimPrefix(base, "requirements"), ".txt")
	dev := strings.Contains(stem, "dev") || strings.Contains(stem, "test")
	return func(ctx context.Context, b *builder, data []byte) error {
		type via struct {
			child  int
			parent string
		}
		var (
			vias      []via
			annotated = map[int]bool{}
			fromFile  = map[int]bool{}
			last      = -1
			inVia     bool
		)
		record := func(source string) {
			source = strings.TrimSpace(source)
			switch {
			case source == "":
			case strings.HasPrefix(source, "-r ") || strings.Contains(source, "("):
				annotated[last], fromFile[last] = true, true
			case strings.HasPrefix(source, "-"):
			case len(vias) >= maxEdges:
				b.truncated = true
			default:
				annotated[last] = true
				vias = append(vias, via{last, pep503(source)})
			}
		}
		err := eachLine(ctx, data, func(line string) {
			text := strings.TrimSpace(line)
			if comment, ok := strings.CutPrefix(text, "#"); ok {
				comment = strings.TrimSpace(comment)
				switch {
				case last < 0:
				case comment == "via":
					inVia = true
				case strings.HasPrefix(comment, "via "):
					record(comment[len("via "):])
				case inVia:
					record(comment)
				}
				return
			}
			inVia = false
			if text == "" {
				last = -1
				return
			}
			if strings.HasPrefix(text, "-") { // opciones y --hash de la línea anterior
				return
			}
			last = -1
			name, version, ok := pinned(text)
			if !ok {
				return
			}
			last = b.add(name, version, dev)
			if _, comment, ok := strings.Cut(text, "# via "); ok && last >= 0 {
				for _, s := range strings.Split(comment, ",") {
					record(s)
				}
			}
		})
		if err != nil {
			return err
		}
		for i := range b.entries {
			if !annotated[i] || fromFile[i] {
				b.direct(i)
			}
		}
		for _, v := range vias {
			for _, from := range b.byName[v.parent] {
				if !b.edge(from, v.child) {
					return nil
				}
			}
		}
		return nil
	}
}
