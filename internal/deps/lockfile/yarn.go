package lockfile

import (
	"bytes"
	"context"
	"strings"
)

// yarn.lock: el clásico (yarn 1) y el YAML de berry (yarn 2 en adelante, con "__metadata"). El clásico no dice qué es
// directo (se infiere) y ninguno de los dos dice qué es de desarrollo.

type yarnEntry struct {
	specs      []string // "nombre@rango" que esta entrada resuelve
	version    string
	resolution string   // solo berry
	deps       []string // "nombre@rango"
}

func parseYarn(ctx context.Context, b *builder, data []byte) error {
	if bytes.HasPrefix(data, []byte("__metadata:")) || bytes.Contains(data, []byte("\n__metadata:")) {
		return parseBerry(ctx, b, data)
	}
	return parseYarnClassic(ctx, b, data)
}

// splitSpec separa "nombre@rango"; la arroba del ámbito no cuenta.
func splitSpec(spec string) (name, rng string) {
	if len(spec) < 2 {
		return spec, ""
	}
	at := strings.IndexByte(spec[1:], '@') + 1
	if at <= 0 {
		return spec, ""
	}
	return spec[:at], spec[at+1:]
}

// localRange dice si el rango apunta a código del propio árbol y no a un paquete publicado.
func localRange(rng string) bool {
	for _, p := range []string{"file:", "link:", "portal:", "workspace:", "exec:"} {
		if strings.HasPrefix(rng, p) {
			return true
		}
	}
	return false
}

// yarnSpecs parte la cabecera `a@^1, "@b/c@^2"`, hasta limit especificaciones.
func yarnSpecs(s string, limit int) []string {
	var out []string
	for s != "" && len(out) < limit {
		var spec string
		if s[0] == '"' {
			var ok bool
			if spec, s, ok = unquote(s); !ok {
				break
			}
		} else if i := strings.IndexByte(s, ','); i >= 0 {
			spec, s = s[:i], s[i:]
		} else {
			spec, s = s, ""
		}
		out = append(out, strings.TrimSpace(spec))
		s = strings.TrimLeft(s, ", ")
	}
	return out
}

// yarnField parte `clave "valor"`, con o sin comillas en cualquiera de las dos.
func yarnField(s string) (key, value string) {
	key, rest, ok := unquote(s)
	if !ok {
		key, rest, _ = strings.Cut(s, " ")
	}
	value = strings.TrimSpace(rest)
	if inner, _, ok := unquote(value); ok {
		value = inner
	}
	return key, value
}

func parseYarnClassic(ctx context.Context, b *builder, data []byte) error {
	var (
		entries []*yarnEntry
		cur     *yarnEntry
		section string
		deps    int
		specs   int
	)
	err := eachLine(ctx, data, func(line string) {
		indent, text := indentOf(line)
		switch {
		case text == "" || text[0] == '#':
		case indent == 0:
			cur, section = nil, ""
			head, ok := strings.CutSuffix(text, ":")
			if !ok {
				return
			}
			if len(entries) >= 2*maxPackages {
				b.truncated = true
				return
			}
			// Una sola cabecera puede traer millones de especificaciones, y cada una ocupa su sitio en el índice.
			list := yarnSpecs(head, maxEdges-specs)
			specs += len(list)
			if specs >= maxEdges {
				b.truncated = true
			}
			cur = &yarnEntry{specs: list}
			entries = append(entries, cur)
		case cur == nil:
		case indent == 2:
			if s, ok := strings.CutSuffix(text, ":"); ok {
				section = s
				return
			}
			section = ""
			if k, v := yarnField(text); k == "version" {
				cur.version = v
			}
		case section == "dependencies" || section == "optionalDependencies":
			if deps >= maxEdges {
				b.truncated = true
				return
			}
			deps++
			name, rng := yarnField(text)
			cur.deps = append(cur.deps, name+"@"+rng)
		}
	})
	if err != nil {
		return err
	}
	ids := map[string]int{}
	from := make([]int, len(entries))
	for n, e := range entries {
		from[n] = -1
		if len(e.specs) == 0 {
			continue
		}
		name, rng := splitSpec(e.specs[0])
		if localRange(rng) {
			continue
		}
		if alias, ok := strings.CutPrefix(rng, "npm:"); ok { // "a@npm:b@^1" instala b con el nombre a
			if at := strings.LastIndexByte(alias, '@'); at > 0 {
				name = alias[:at]
			}
		}
		i := b.add(name, e.version, false)
		from[n] = i
		for _, spec := range e.specs {
			ids[spec] = i
		}
	}
	for n, e := range entries {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		for _, d := range e.deps {
			if to, ok := ids[d]; ok {
				b.edge(from[n], to)
			}
		}
	}
	b.inferDirect()
	return nil
}

func parseBerry(ctx context.Context, b *builder, data []byte) error {
	var (
		entries []*yarnEntry
		cur     *yarnEntry
		deps    int
	)
	err := walkYAML(ctx, b, data, func(k []string, value string) {
		switch {
		case len(k) == 1:
			cur = nil
			if k[0] == "__metadata" {
				return
			}
			if len(entries) >= 2*maxPackages {
				b.truncated = true
				return
			}
			cur = &yarnEntry{specs: strings.Split(k[0], ", ")}
			entries = append(entries, cur)
		case cur == nil:
		case len(k) == 2 && k[1] == "version":
			cur.version = value
		case len(k) == 2 && k[1] == "resolution":
			cur.resolution = value
		case len(k) == 3 && (k[1] == "dependencies" || k[1] == "optionalDependencies"):
			if deps >= maxEdges {
				b.truncated = true
				return
			}
			deps++
			cur.deps = append(cur.deps, k[2]+"@"+value)
		}
	})
	if err != nil {
		return err
	}
	ids := map[string]int{}
	from := make([]int, len(entries))
	own := make([]bool, len(entries))
	workspaces := false
	for n, e := range entries {
		from[n] = -1
		res := e.resolution
		if res == "" {
			res = e.specs[0]
		}
		name, rng := splitSpec(res)
		if strings.HasPrefix(rng, "workspace:") {
			own[n], workspaces = true, true
			continue
		}
		if localRange(rng) {
			continue
		}
		i := b.add(name, e.version, false)
		from[n] = i
		for _, spec := range e.specs {
			ids[spec] = i
		}
	}
	for n, e := range entries {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		for _, d := range e.deps {
			to, ok := ids[d]
			if !ok { // los berry antiguos omiten "npm:" en las dependencias
				name, rng := splitSpec(d)
				to, ok = ids[name+"@npm:"+rng]
			}
			if !ok {
				continue
			}
			if own[n] {
				b.direct(to)
			} else {
				b.edge(from[n], to)
			}
		}
	}
	if !workspaces {
		b.inferDirect()
	}
	return nil
}
