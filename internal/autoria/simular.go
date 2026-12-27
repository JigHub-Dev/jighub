package autoria

// Probar una zona protegida antes de ponerla (docs/diseno/QUIEN-REVISA-UNA-RUTA.md): de los últimos cambios de principal,
// cuáles habría retenido una zona con estos patrones. Los patrones son los de `jig.toml`: `*` y `?` dentro de un nombre y
// `**` para cero o más carpetas; como jig al proteger, sin distinguir mayúsculas.

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxZonePatterns son los patrones que se prueban de una vez.
	MaxZonePatterns = 20
	// MaxSimulated es cuántos cambios se miran como mucho.
	MaxSimulated = 500
	// maxHeldListed y maxHeldFiles acotan lo que se devuelve; las cuentas son de todo lo mirado.
	maxHeldListed = 100
	maxHeldFiles  = 5
)

// ZonePattern es un patrón ya compilado.
type ZonePattern []string

// CompileZone compila los patrones; el error dice cuál no vale y por qué.
func CompileZone(patterns []string) ([]ZonePattern, error) {
	if len(patterns) == 0 || len(patterns) > MaxZonePatterns {
		return nil, fmt.Errorf("di de 1 a %d patrones", MaxZonePatterns) // idioma: no (solo API)
	}
	out := make([]ZonePattern, 0, len(patterns))
	for _, p := range patterns {
		if p == "" || len(p) > 512 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "[]{}\\\x00") {
			return nil, fmt.Errorf("el patrón %q no es una ruta relativa con *, ? o **", p) // idioma: no (solo API)
		}
		parts := strings.Split(strings.ToLower(p), "/")
		for _, c := range parts {
			if c == "" || c != "**" && strings.Contains(c, "**") {
				return nil, fmt.Errorf("el patrón %q no vale: sin componentes vacíos, y ** tiene que ser un nombre entero", p) // idioma: no (solo API)
			}
		}
		out = append(out, parts)
	}
	return out, nil
}

// Match dice si la ruta entera encaja.
func (z ZonePattern) Match(file string) bool {
	comps := strings.Split(strings.ToLower(file), "/")
	// reach[i]: los trozos del patrón vistos hasta ahora pueden cubrir justo los i primeros componentes.
	reach := make([]bool, len(comps)+1)
	reach[0] = true
	for _, part := range z {
		next := make([]bool, len(comps)+1)
		for i := range next {
			switch {
			case part == "**":
				next[i] = reach[i] || i > 0 && next[i-1]
			case i > 0 && reach[i-1]:
				ok, err := path.Match(part, comps[i-1])
				next[i] = err == nil && ok
			}
		}
		reach = next
	}
	return reach[len(comps)]
}

// HeldChange es un cambio que la zona habría retenido.
type HeldChange struct {
	Tx       int64
	Agent    string
	Human    string
	LandedAt time.Time
	// Files son los primeros archivos suyos que caen en la zona; Total, cuántos son.
	Files []string
	Total int
}

// Simulation es el resultado de probar una zona.
type Simulation struct {
	Looked, Matched int
	// Held son los retenidos más nuevos (hasta 100).
	Held []HeldChange
	// Agents es cuántos retenidos tiene cada agente.
	Agents map[string]int
}

const simulateSQL = `SELECT i.tx, i.agent, i.human, i.landed_at, COALESCE(t.path, '') FROM (
  SELECT project_id, tx, agent, coalesce(human, '') AS human, landed_at FROM trunk_index
  WHERE project_id = $1 AND tx <= $2 AND kind <> 'import' ORDER BY tx DESC LIMIT $3) i
LEFT JOIN path_touch t ON t.project_id = i.project_id AND t.tx = i.tx
ORDER BY i.tx DESC, t.path`

// SimulateZone prueba los patrones contra los last cambios más nuevos hasta upTo. El proyecto ya está autorizado y ctx lleva
// su organización.
func SimulateZone(ctx context.Context, db querier, project uuid.UUID, zone []ZonePattern, upTo int64, last int) (Simulation, error) {
	out := Simulation{Held: []HeldChange{}, Agents: map[string]int{}}
	rows, err := db.Query(ctx, simulateSQL, project, upTo, last)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var cur HeldChange
	flush := func() {
		if cur.Tx == 0 || cur.Total == 0 {
			return
		}
		out.Matched++
		out.Agents[cur.Agent]++
		if len(out.Held) < maxHeldListed {
			out.Held = append(out.Held, cur)
		}
	}
	for rows.Next() {
		var row HeldChange
		var file string
		if err := rows.Scan(&row.Tx, &row.Agent, &row.Human, &row.LandedAt, &file); err != nil {
			return out, err
		}
		if row.Tx != cur.Tx {
			flush()
			cur = row
			out.Looked++
		}
		for _, z := range zone {
			if file != "" && z.Match(file) {
				cur.Total++
				if len(cur.Files) < maxHeldFiles {
					cur.Files = append(cur.Files, file)
				}
				break
			}
		}
	}
	flush()
	return out, rows.Err()
}
