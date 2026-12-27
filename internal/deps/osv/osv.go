// Package osv guarda la base pública de fallos conocidos de OSV (https://osv.dev) y dice cuáles afectan a una lista de
// paquetes con su versión. La base se descarga entera, un zip por ecosistema (sync.go): nada de ningún proyecto sale de la
// instalación, ni siquiera el nombre de un paquete.
package osv

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"jighub/internal/store"
)

// Los ecosistemas que se descargan, con el nombre que les da OSV.
const (
	NPM       = "npm"
	Go        = "Go"
	Crates    = "crates.io"
	PyPI      = "PyPI"
	RubyGems  = "RubyGems"
	Maven     = "Maven"
	Packagist = "Packagist"
	NuGet     = "NuGet"
)

// Ecosystems son todos los que se guardan, en el orden en que se descargan.
func Ecosystems() []string { return []string{Go, Crates, RubyGems, NuGet, Maven, Packagist, PyPI, NPM} }

// Ref es un paquete en la versión que usa un proyecto. Las versiones van como las da OSV (Go sin «v»); en Maven el nombre es
// «grupo:artefacto».
type Ref struct{ Name, Version string }

// Vuln es un fallo conocido que afecta a un Ref.
type Vuln struct {
	ID       string
	Aliases  []string
	Summary  string
	Severity string // "critical" | "high" | "medium" | "low" | ""
	FixedIn  string // la menor versión arreglada mayor que la usada; "" si no hay
	URL      string
	Modified time.Time
}

// interval es un tramo de versiones afectadas: desde Intro («0»: desde siempre) hasta antes de Fixed o hasta Last incluida;
// sin ninguna de las dos, sin final.
type interval struct {
	Intro string `json:"i"`
	Fixed string `json:"f,omitempty"`
	Last  string `json:"l,omitempty"`
}

// DB consulta lo descargado.
type DB struct{ q store.Querier }

// New arma la consulta sobre q.
func New(q store.Querier) *DB { return &DB{q: q} }

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

// normalizeName deja el nombre como se guarda: PyPI según PEP 503; NuGet y Packagist no distinguen mayúsculas.
func normalizeName(ecosystem, name string) string {
	name = strings.TrimSpace(name)
	switch ecosystem {
	case PyPI:
		return strings.ToLower(pypiSeparators.ReplaceAllString(name, "-"))
	case NuGet, Packagist:
		return strings.ToLower(name)
	}
	return name
}

// normalizeVersion quita la «v» que Packagist admite delante: las de los proyectos llegan sin ella, y lo que se guarda y se
// enseña como arreglada tiene que ir igual.
func normalizeVersion(ecosystem, v string) string {
	if ecosystem == Packagist && len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// Match devuelve los fallos de cada ref, con una sola consulta para toda la tanda. Los ref sin fallos no salen en el mapa.
func (d *DB) Match(ctx context.Context, ecosystem string, refs []Ref) (map[Ref][]Vuln, error) {
	byName := map[string][]Ref{}
	seen := map[Ref]bool{}
	for _, r := range refs {
		name := normalizeName(ecosystem, r.Name)
		if name == "" || r.Version == "" || seen[r] {
			continue
		}
		seen[r] = true
		byName[name] = append(byName[name], r)
	}
	out := map[Ref][]Vuln{}
	if len(byName) == 0 {
		return out, nil
	}
	rows, err := d.q.MatchOSVAffected(ctx, store.MatchOSVAffectedParams{Ecosystem: ecosystem, Names: slices.Sorted(maps.Keys(byName))})
	if err != nil {
		return nil, fmt.Errorf("osv: consultando: %w", err)
	}
	compare := comparatorFor(ecosystem)
	for _, row := range rows {
		var ranges []interval
		if err := json.Unmarshal(row.Ranges, &ranges); err != nil {
			return nil, fmt.Errorf("osv: tramos de %s: %w", row.ID, err) // idioma: no
		}
		for _, r := range byName[row.Name] {
			version := normalizeVersion(ecosystem, r.Version)
			if !affected(compare, version, ranges, row.Versions) {
				continue
			}
			out[r] = append(out[r], Vuln{ID: row.ID, Aliases: row.Aliases, Summary: row.Summary, Severity: row.Severity,
				FixedIn: fixedIn(compare, version, ranges, row.Versions), URL: "https://osv.dev/vulnerability/" + url.PathEscape(row.ID),
				Modified: row.Modified.Time})
		}
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b Vuln) int {
			return cmp.Or(cmp.Compare(severityRank(b.Severity), severityRank(a.Severity)), cmp.Compare(a.ID, b.ID))
		})
	}
	return out, nil
}

// ValidFor es cuánto vale una descarga para dar algo por revisado. La diaria sale a las 23 h de la anterior y la que falla se
// reintenta cada hora: con más, lleva un día sin salir y no encontrar fallos en ella no dice nada.
const ValidFor = 48 * time.Hour

// Current dice si una descarga hecha en at todavía vale.
func Current(at time.Time) bool { return time.Since(at) < ValidFor }

// Synced dice cuándo fue la última descarga buena de cada ecosistema; el que no sale todavía no se descargó.
func (d *DB) Synced(ctx context.Context) (map[string]time.Time, error) {
	rows, err := d.q.ListOSVSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("osv: estado de las descargas: %w", err) // idioma: no
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.Ecosystem] = r.SyncedAt.Time
	}
	return out, nil
}

// Failure es el último intento fallido de poner al día un ecosistema que sigue sin ponerse.
type Failure struct {
	Ecosystem, Error string
	At               time.Time
}

// Failures son los ecosistemas cuyo último intento falló.
func (d *DB) Failures(ctx context.Context) ([]Failure, error) {
	rows, err := d.q.ListOSVFailures(ctx)
	if err != nil {
		return nil, fmt.Errorf("osv: fallos de las descargas: %w", err) // idioma: no
	}
	out := make([]Failure, len(rows))
	for i, r := range rows {
		out[i] = Failure{Ecosystem: r.Ecosystem, Error: r.Error, At: r.UpdatedAt.Time}
	}
	return out, nil
}

// affected dice si version está en la lista suelta o dentro de algún tramo. Una versión o un límite que no se entienden no
// entran en un tramo acotado.
func affected(compare comparator, version string, ranges []interval, versions []string) bool {
	for _, v := range versions {
		if v == version {
			return true
		}
		if c, ok := compare(version, v); ok && c == 0 {
			return true
		}
	}
	return slices.ContainsFunc(ranges, func(i interval) bool {
		if i.Intro != "0" {
			if c, ok := compare(version, i.Intro); !ok || c < 0 {
				return false
			}
		}
		if i.Fixed != "" {
			if c, ok := compare(version, i.Fixed); !ok || c >= 0 {
				return false
			}
		}
		if i.Last != "" {
			if c, ok := compare(version, i.Last); !ok || c > 0 {
				return false
			}
		}
		return true
	})
}

// fixedIn es la menor versión arreglada mayor que version que ya no está afectada (una rama posterior puede volver a estarlo).
func fixedIn(compare comparator, version string, ranges []interval, versions []string) string {
	best := ""
	for _, i := range ranges {
		if i.Fixed == "" {
			continue
		}
		if c, ok := compare(i.Fixed, version); !ok || c <= 0 {
			continue
		}
		if best != "" {
			if c, ok := compare(i.Fixed, best); !ok || c >= 0 {
				continue
			}
		}
		if !affected(compare, i.Fixed, ranges, versions) {
			best = i.Fixed
		}
	}
	return best
}

func severityRank(s string) int {
	return slices.Index([]string{"", "low", "medium", "high", "critical"}, s)
}
