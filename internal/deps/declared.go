package deps

// Dónde se declara cada paquete (docs/diseno/DEPENDENCIAS.md): los manifiestos vigentes del tronco principal se leen al pedirlo y
// se juntan con lo que dicen los archivos de bloqueo. No se guarda nada y no decide permisos: quien llama lo pide solo para
// quien lee el código.

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/deps/lockfile"
	"jighub/internal/store"
)

// Topes de la lectura de manifiestos.
const (
	maxDeclaredManifests = 40
	maxDeclaredBytes     = 256 << 10 // por manifiesto
)

// Declaration es un paquete escrito en un manifiesto.
type Declaration struct {
	Manifest string
	Spec     string // lo que pide; vacío si no dice versión
	Dev      bool
}

// Listed es un paquete con dónde se declara. Sin Version no está en ningún archivo de bloqueo que se haya leído: Path es entonces
// el manifiesto que lo pide.
type Listed struct {
	Package
	Declared []Declaration
}

// Declared es una declaración con el paquete al que se refiere.
type Declared struct {
	Ecosystem string
	Name      string
	Declaration
}

// Manifests lee lo que piden los manifiestos vigentes, los de más arriba primero. partial: había más o alguno no se leyó.
func (s *Service) Manifests(ctx context.Context, read Reader, p store.Project) (out []Declared, partial bool, err error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil, false, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT path, tx, size FROM path_current
		WHERE project_id = $1 AND live AND (name_lower = ANY($2::text[]) OR name_lower LIKE ANY($3::text[]))
			AND path !~ '(^|/)(node_modules|vendor|bower_components|testdata|\.venv|venv|site-packages)/'
		ORDER BY length(path) - length(replace(path, '/', '')), path LIMIT $4`,
		p.ID, lockfile.Manifests, lockfile.ManifestPatterns, maxDeclaredManifests+1)
	if err != nil {
		return nil, false, err
	}
	type manifest struct {
		path     string
		tx, size int64
	}
	var list []manifest
	defer rows.Close()
	for rows.Next() {
		var m manifest
		if err := rows.Scan(&m.path, &m.tx, &m.size); err != nil {
			return nil, false, err
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	if len(list) > maxDeclaredManifests {
		list, partial = list[:maxDeclaredManifests], true
	}
	for _, m := range list {
		if lockfile.Ignored(m.path) || len(m.path) > maxPath {
			continue
		}
		if m.size > maxDeclaredBytes {
			partial = true
			continue
		}
		data, _, err := read.ReadFile(ctx, p.JigdProject, uint64(m.tx), m.path, maxDeclaredBytes)
		if err == nil {
			var found []lockfile.Constraint
			found, err = lockfile.Constraints(ctx, m.path, data)
			for _, c := range found {
				out = append(out, Declared{Ecosystem: c.Ecosystem, Name: c.Name, Declaration: Declaration{Manifest: m.path, Spec: c.Spec, Dev: c.Dev}})
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			partial = true
		}
	}
	return out, partial, nil
}

func dirOf(path string) string { return path[:strings.LastIndexByte(path, '/')+1] }

// packageKey es cómo se comparan un manifiesto y un bloqueo: NuGet no distingue mayúsculas.
func packageKey(ecosystem, name string) string {
	if ecosystem == "NuGet" {
		name = strings.ToLower(name)
	}
	return ecosystem + "\x00" + name
}

// Join pone cada declaración en los paquetes del archivo de bloqueo que gobierna su manifiesto (el más cercano hacia arriba que
// tiene ese paquete); si en él hay varias versiones y consta cuál es la directa, solo en esa. Lo declarado que no está en ningún
// bloqueo sale como paquete sin versión.
func Join(pkgs []Package, declared []Declared) []Listed {
	out := make([]Listed, len(pkgs))
	at := map[string][]int{}
	for i, p := range pkgs {
		out[i] = Listed{Package: p}
		k := packageKey(p.Ecosystem, p.Name)
		at[k] = append(at[k], i)
	}
	alone := map[string]int{}
	for _, d := range declared {
		dir := dirOf(d.Manifest)
		best := -1
		for _, i := range at[packageKey(d.Ecosystem, d.Name)] {
			if have := dirOf(out[i].Path); strings.HasPrefix(dir, have) && len(have) > best {
				best = len(have)
			}
		}
		if best >= 0 {
			var rows []int
			direct := false
			for _, i := range at[packageKey(d.Ecosystem, d.Name)] {
				if have := dirOf(out[i].Path); strings.HasPrefix(dir, have) && len(have) == best {
					rows = append(rows, i)
					direct = direct || Yes(out[i].Direct)
				}
			}
			for _, i := range rows {
				if !direct || Yes(out[i].Direct) {
					out[i].Declared = append(out[i].Declared, d.Declaration)
				}
			}
			continue
		}
		k := packageKey(d.Ecosystem, d.Name) + "\x00" + d.Manifest
		i, ok := alone[k]
		if !ok {
			yes, dev := true, d.Dev
			i = len(out)
			alone[k] = i
			out = append(out, Listed{Package: Package{Ecosystem: d.Ecosystem, Name: d.Name, Path: d.Manifest, Direct: &yes, Dev: &dev}})
		}
		out[i].Declared = append(out[i].Declared, d.Declaration)
	}
	slices.SortStableFunc(out, func(a, b Listed) int {
		if c := strings.Compare(a.Ecosystem, b.Ecosystem); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// DeclaredIn dice si el archivo es el de bloqueo del paquete o uno de los manifiestos que lo piden.
func (l Listed) DeclaredIn(file string) bool {
	return l.Path == file || slices.ContainsFunc(l.Declared, func(d Declaration) bool { return d.Manifest == file })
}
