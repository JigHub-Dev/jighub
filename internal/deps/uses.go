package deps

// Dónde se usa un paquete (docs/diseno/DEPENDENCIAS.md): en qué archivos de bloqueo de varios proyectos de una organización
// está, según lo ya calculado en deps_package. No decide permisos: quien llama pasa solo los proyectos que quien mira puede
// leer, y de los demás no se lee nada.

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MaxUses es cuántas filas se devuelven como mucho.
const MaxUses = 1000

// Uses busca el paquete en los archivos de bloqueo de esos proyectos. ecosystem y version vacíos: cualquiera. ctx lleva la
// organización. more: había más de limit filas.
func (s *Service) Uses(ctx context.Context, projects []uuid.UUID, ecosystem, name, version string, limit int) (out []Dependent, more bool, err error) {
	name = strings.TrimSpace(name)
	// Lo que no es UTF-8 o lleva un nulo no lo admite la base: no está en ningún archivo, no es un fallo del servidor.
	if len(projects) == 0 || name == "" || len(name) > maxName || !utf8.ValidString(name+ecosystem+version) ||
		strings.ContainsRune(name+ecosystem+version, 0) {
		return nil, false, nil
	}
	limit = min(max(limit, 1), MaxUses)
	// PyPI guarda el nombre normalizado; NuGet y Packagist no distinguen mayúsculas.
	rows, err := s.Pool.Query(ctx, `SELECT k.project_id, k.ecosystem, k.name, k.version, k.path, k.direct, k.dev, f.knows_direct, f.knows_dev
		FROM deps_package k JOIN deps_file f ON f.project_id = k.project_id AND f.path = k.path
		WHERE k.project_id = ANY($1::uuid[]) AND ($2::text = '' OR k.ecosystem = $2)
		  AND (k.name = $3 OR (k.ecosystem = 'PyPI' AND k.name = $4) OR (k.ecosystem IN ('NuGet', 'Packagist') AND lower(k.name) = lower($3)))
		  AND ($5::text = '' OR k.version = $5)
		ORDER BY k.project_id, k.ecosystem, k.name, k.version, k.path LIMIT $6`,
		projects, ecosystem, name, pypiName(name), version, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var d Dependent
		var direct, dev, knowsDirect, knowsDev bool
		if err := rows.Scan(&d.Project, &d.Ecosystem, &d.Name, &d.Version, &d.Path, &direct, &dev, &knowsDirect, &knowsDev); err != nil {
			return nil, false, err
		}
		d.Direct, d.Dev = known(direct, knowsDirect), known(dev, knowsDev)
		out = append(out, d)
	}
	if len(out) > limit {
		out, more = out[:limit], true
	}
	return out, more, rows.Err()
}
