package lockfile

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

const (
	maxNPMPath  = 1024      // clave de "packages" más larga que se mira
	maxNPMSteps = 1_000_000 // pasos totales de búsqueda por el árbol de node_modules
	maxNPMDepth = 64        // anidado de "dependencies" en lockfileVersion 1
)

// package-lock.json y npm-shrinkwrap.json: "packages" en las versiones 2 y 3, "dependencies" anidado en la 1.
type npmLock struct {
	Packages     map[string]*npmPackage `json:"packages"`
	Dependencies map[string]*npmV1      `json:"dependencies"`
}

type npmPackage struct {
	Name                 string                     `json:"name"`
	Version              string                     `json:"version"`
	Dev                  bool                       `json:"dev"`
	Link                 bool                       `json:"link"`
	License              any                        `json:"license"`
	Dependencies         map[string]json.RawMessage `json:"dependencies"`
	DevDependencies      map[string]json.RawMessage `json:"devDependencies"`
	OptionalDependencies map[string]json.RawMessage `json:"optionalDependencies"`
	PeerDependencies     map[string]json.RawMessage `json:"peerDependencies"`
}

type npmV1 struct {
	Version      string                     `json:"version"`
	Dev          bool                       `json:"dev"`
	Requires     map[string]json.RawMessage `json:"requires"`
	Dependencies map[string]*npmV1          `json:"dependencies"`
}

func parseNPM(ctx context.Context, b *builder, data []byte) error {
	var lock npmLock
	if err := readJSON(data, &lock); err != nil {
		return err
	}
	if len(lock.Packages) > 0 {
		return npmTree(ctx, b, lock.Packages)
	}
	return npmNested(ctx, b, lock.Dependencies)
}

// ownNPMPath dice si la clave es el propio proyecto ("") o uno de sus workspaces, no un paquete instalado.
func ownNPMPath(k string) bool { return !strings.Contains(k, "node_modules/") }

func npmTree(ctx context.Context, b *builder, packages map[string]*npmPackage) error {
	keys := slices.Sorted(maps.Keys(packages))
	res := npmResolver{ids: make(map[string]int, len(keys))}
	for n, k := range keys {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		p := packages[k]
		if p == nil || p.Link || ownNPMPath(k) || len(k) > maxNPMPath || !registryVersion(p.Version) {
			continue
		}
		name := p.Name // solo viene cuando no coincide con la carpeta (alias)
		if name == "" {
			name = k[strings.LastIndex(k, "node_modules/")+len("node_modules/"):]
		}
		if i := b.add(name, p.Version, p.Dev); i >= 0 {
			b.license(i, npmLicense(p.License))
			res.ids[k] = i
		}
	}
	for n, k := range keys {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		p := packages[k]
		if p == nil || len(k) > maxNPMPath {
			continue
		}
		own := ownNPMPath(k)
		from, installed := res.ids[k]
		if !own && !installed {
			continue
		}
		sets := []map[string]json.RawMessage{p.Dependencies, p.OptionalDependencies, p.PeerDependencies}
		if own {
			sets = append(sets, p.DevDependencies)
		}
		for _, set := range sets {
			for name := range set {
				to := res.find(k, name)
				if own {
					b.direct(to)
				} else {
					b.edge(from, to)
				}
			}
		}
	}
	if res.steps >= maxNPMSteps {
		b.truncated = true
	}
	return nil
}

// npmResolver busca como Node: en el node_modules del paquete y luego en los de sus carpetas superiores.
type npmResolver struct {
	ids   map[string]int
	buf   []byte
	steps int
}

func (r *npmResolver) find(from, name string) int {
	if len(name) > maxName {
		return -1
	}
	base := from
	for r.steps < maxNPMSteps {
		r.steps++
		r.buf = r.buf[:0]
		if base != "" {
			r.buf = append(append(r.buf, base...), '/')
		}
		r.buf = append(append(r.buf, "node_modules/"...), name...)
		if i, ok := r.ids[string(r.buf)]; ok {
			return i
		}
		if base == "" {
			return -1
		}
		if i := strings.LastIndex(base, "/node_modules/"); i >= 0 {
			base = base[:i]
		} else if i := strings.LastIndexByte(base, '/'); i >= 0 {
			base = base[:i]
		} else {
			base = ""
		}
	}
	return -1
}

type npmScope struct {
	deps   map[string]*npmV1
	ids    map[string]int
	parent *npmScope
	depth  int
}

func npmNested(ctx context.Context, b *builder, root map[string]*npmV1) error {
	type job struct {
		from     int
		requires map[string]json.RawMessage
		scope    *npmScope
	}
	var jobs []job
	queue := []*npmScope{{deps: root, ids: map[string]int{}}}
	seen := 0
	for q := 0; q < len(queue); q++ {
		s := queue[q]
		for _, key := range slices.Sorted(maps.Keys(s.deps)) {
			if seen++; seen%1024 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			d := s.deps[key]
			if d == nil {
				continue
			}
			name, version := key, d.Version
			if alias, ok := strings.CutPrefix(version, "npm:"); ok {
				if at := strings.LastIndexByte(alias, '@'); at > 0 {
					name, version = alias[:at], alias[at+1:]
				}
			}
			i := -1
			if registryVersion(version) {
				i = b.add(name, version, d.Dev)
			}
			s.ids[key] = i
			inner := s
			if len(d.Dependencies) > 0 {
				if s.depth+1 >= maxNPMDepth {
					b.truncated = true
				} else {
					inner = &npmScope{deps: d.Dependencies, ids: map[string]int{}, parent: s, depth: s.depth + 1}
					queue = append(queue, inner)
				}
			}
			if i >= 0 && len(d.Requires) > 0 {
				jobs = append(jobs, job{i, d.Requires, inner})
			}
		}
	}
	steps := 0
	for n, j := range jobs {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		for name := range j.requires {
			if len(name) > maxName {
				continue // ningún paquete se llama así
			}
			for s := j.scope; s != nil; s = s.parent {
				if steps++; steps > maxNPMSteps {
					b.truncated = true
					return nil
				}
				if to, ok := s.ids[name]; ok {
					b.edge(j.from, to)
					break
				}
			}
		}
	}
	b.inferDirect()
	return nil
}
