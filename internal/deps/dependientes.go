package deps

// Quién depende de un proyecto (docs/diseno/DEPENDENCIAS.md): los paquetes que el proyecto publica, según sus manifiestos, y
// qué otros proyectos los tienen en sus archivos de bloqueo (lo ya calculado en deps_package). Es por nombre: otro paquete
// público puede llamarse igual. No decide permisos: quien llama pasa solo los proyectos que quien mira puede leer.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/deps/lockfile"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Topes.
const (
	MaxDependentProjects = 500
	MaxDependents        = 500
	maxPublishManifests  = 30
	maxManifestBytes     = 256 << 10
)

// Published es un paquete que el proyecto publica.
type Published struct{ Ecosystem, Name, Manifest string }

// Dependent es un proyecto que tiene uno de esos paquetes en un archivo de bloqueo.
type Dependent struct {
	Project   uuid.UUID
	Ecosystem string
	Name      string
	Version   string
	Path      string // el archivo de bloqueo
	Direct    *bool  // nil: el formato no lo dice
	Dev       *bool
}

var gemspecName = regexp.MustCompile(`(?m)^\s*\w+\.name\s*=\s*["']([\w.-]+)["']`)

// publishedIn es el paquete que declara un manifiesto, si declara alguno.
func publishedIn(path string, data []byte) (ecosystem, name string) {
	base := strings.ToLower(path[strings.LastIndexByte(path, '/')+1:])
	switch base {
	case "go.mod":
		for _, line := range strings.Split(string(data), "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
				return "Go", strings.Trim(f[1], `"`+"`")
			}
		}
	case "package.json":
		var v struct {
			Name    string `json:"name"`
			Private bool   `json:"private"`
		}
		if json.Unmarshal(data, &v) == nil && !v.Private {
			return "npm", v.Name
		}
	case "composer.json":
		var v struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &v) == nil {
			return "Packagist", strings.ToLower(v.Name)
		}
	case "cargo.toml":
		return "crates.io", tomlName(string(data), "[package]")
	case "pyproject.toml":
		n := tomlName(string(data), "[project]")
		if n == "" {
			n = tomlName(string(data), "[tool.poetry]")
		}
		return "PyPI", pypiName(n)
	case "pom.xml":
		var v struct {
			Group    string `xml:"groupId"`
			Artifact string `xml:"artifactId"`
			Parent   struct {
				Group string `xml:"groupId"`
			} `xml:"parent"`
		}
		if xml.Unmarshal(data, &v) == nil {
			group := strings.TrimSpace(v.Group)
			if group == "" {
				group = strings.TrimSpace(v.Parent.Group)
			}
			if artifact := strings.TrimSpace(v.Artifact); group != "" && artifact != "" {
				return "Maven", group + ":" + artifact
			}
		}
	}
	switch {
	case strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".fsproj") || strings.HasSuffix(base, ".vbproj"):
		// Solo con PackageId: sin él, casi siempre es un programa y no un paquete.
		if p, err := lockfile.ReadMSBuild(context.Background(), data); err == nil {
			return "NuGet", p.PackageID
		}
	case strings.HasSuffix(base, ".gemspec"):
		if m := gemspecName.FindSubmatch(data); m != nil {
			return "RubyGems", string(m[1])
		}
	}
	return "", ""
}

// tomlName es el «name = "…"» de una tabla.
func tomlName(src, table string) string {
	in := false
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			head, _, _ := strings.Cut(line, "#")
			in = strings.TrimSpace(head) == table
			continue
		}
		if !in {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || strings.TrimSpace(key) != "name" {
			continue
		}
		if value = strings.TrimSpace(value); len(value) > 1 && (value[0] == '"' || value[0] == '\'') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				return value[1 : end+1]
			}
		}
	}
	return ""
}

// pypiName es el nombre como se compara (PEP 503).
func pypiName(n string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(n), func(r rune) bool { return r == '-' || r == '_' || r == '.' }), "-")
}

// Published lee los manifiestos vigentes del proyecto, los de más arriba primero. partial: había más o alguno no se leyó.
func (s *Service) Published(ctx context.Context, read Reader, p store.Project) (out []Published, partial bool, err error) {
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil, false, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT path, tx, size FROM path_current
		WHERE project_id = $1 AND live AND (name_lower = ANY($2::text[]) OR (`+lockfile.PorPatron+` AND name_lower LIKE ANY($3::text[])))
			AND path !~ $4
		ORDER BY length(path), path LIMIT 500`,
		p.ID, []string{"go.mod", "package.json", "composer.json", "cargo.toml", "pyproject.toml", "pom.xml"},
		[]string{"%.csproj", "%.fsproj", "%.vbproj", "%.gemspec"}, lockfile.IgnoredPattern)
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
	if len(list) > maxPublishManifests {
		list, partial = list[:maxPublishManifests], true
	}
	seen := map[string]bool{}
	for _, m := range list {
		if m.size > maxManifestBytes {
			partial = true
			continue
		}
		data, _, err := read.ReadFile(ctx, p.JigdProject, uint64(m.tx), m.path, maxManifestBytes)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			partial = true
			continue
		}
		eco, name := publishedIn(m.path, data)
		if !publishedName(name) || seen[eco+"\x00"+name] {
			continue
		}
		seen[eco+"\x00"+name] = true
		out = append(out, Published{Ecosystem: eco, Name: name, Manifest: m.path})
	}
	return out, partial, nil
}

// Dependents busca los paquetes en los archivos de bloqueo de esos proyectos, agrupados por organización (cada consulta va con
// la suya). more: había más de MaxDependents filas.
func (s *Service) Dependents(ctx context.Context, byOrg map[uuid.UUID][]uuid.UUID, published []Published) (out []Dependent, more bool, err error) {
	names := map[string][]string{}
	for _, p := range published {
		names[p.Ecosystem] = append(names[p.Ecosystem], p.Name)
	}
	ecosystems := make([]string, 0, len(names))
	for eco := range names {
		ecosystems = append(ecosystems, eco)
	}
	slices.Sort(ecosystems)
	orgs := make([]uuid.UUID, 0, len(byOrg))
	for id := range byOrg {
		orgs = append(orgs, id)
	}
	slices.SortFunc(orgs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	for _, org := range orgs {
		for _, eco := range ecosystems {
			if len(out) > MaxDependents {
				return out[:MaxDependents], true, nil
			}
			list, err := s.dependentsIn(rls.WithOrg(ctx, org), byOrg[org], eco, names[eco], MaxDependents+1-len(out))
			if err != nil {
				return nil, false, err
			}
			out = append(out, list...)
		}
	}
	if len(out) > MaxDependents {
		return out[:MaxDependents], true, nil
	}
	return out, false, nil
}

func (s *Service) dependentsIn(ctx context.Context, projects []uuid.UUID, ecosystem string, names []string, limit int) ([]Dependent, error) {
	rows, err := s.Pool.Query(ctx, `SELECT k.project_id, k.ecosystem, k.name, k.version, k.path, k.direct, k.dev, f.knows_direct, f.knows_dev
		FROM deps_package k JOIN deps_file f ON f.project_id = k.project_id AND f.path = k.path
		WHERE k.project_id = ANY($1::uuid[]) AND k.ecosystem = $2 AND k.name = ANY($3::text[])
		ORDER BY k.project_id, k.name, k.version, k.path LIMIT $4`, projects, ecosystem, names, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Dependent
	for rows.Next() {
		var d Dependent
		var direct, dev, knowsDirect, knowsDev bool
		if err := rows.Scan(&d.Project, &d.Ecosystem, &d.Name, &d.Version, &d.Path, &direct, &dev, &knowsDirect, &knowsDev); err != nil {
			return nil, err
		}
		d.Direct, d.Dev = known(direct, knowsDirect), known(dev, knowsDev)
		out = append(out, d)
	}
	return out, rows.Err()
}
