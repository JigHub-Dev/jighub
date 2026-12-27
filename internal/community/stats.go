package community

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/db"
	"jighub/internal/tapado"
)

// PersonStats son las cifras honestas de una cuenta (o de un responsable con sus agentes): lands que siguen en el tronco y
// lands revertidos con ella como culpable. Un land cuenta como «en verde» si ya lo cubre el último verde de su proyecto y no
// se revirtió; los lands posteriores al verde no cuentan ni a favor ni en contra (sin verificar).
type PersonStats struct {
	Lands, Kept, Reverted int
	Judged, Green         int // lands ya cubiertos por un verde, y de ésos los que siguen en el tronco
	Projects              int
}

// GreenPct es el porcentaje de lands que quedaron en verde; ok=false si todavía no hay ninguno verificado.
func (p PersonStats) GreenPct() (int, bool) {
	if p.Judged == 0 {
		return 0, false
	}
	return p.Green * 100 / p.Judged, true
}

// authored es el principio de la condición «este @N (t) es de alguna de estas cuentas»: se cierra con el parámetro y «))». La
// autoría la decide internal/autoria por id de cuenta; el nombre que declara jig no se compara con el de ninguna cuenta.
const authored = `EXISTS (SELECT 1 FROM change_authors ca JOIN users cu ON cu.id = ca.author_id
	WHERE ca.project_id = t.project_id AND ca.tx = t.tx AND cu.handle = ANY(`

// mineSet es la misma condición para las consultas que recorren todos los proyectos: en vez de decidir el autor de cada @N, parte
// de las cuentas ($1, nombres; $2, proyectos), junta los @N que podrían ser suyos por cada prueba de change_authors (lo que
// registró jighub o un token, propuestas, nombres vinculados y correos de git) y solo a esos les pregunta a la vista. No guarda
// nada: no puede quedar atrasado. Una prueba nueva en la vista tiene que añadirse aquí.
const mineSet = `(t.project_id, t.tx) IN (
	WITH u AS (SELECT id FROM users WHERE handle = ANY($1)),
	k AS (
		SELECT c.project_id, c.tx FROM change_authorship c JOIN u ON u.id = c.author_id WHERE c.trunk = '' AND c.project_id = ANY($2)
		UNION SELECT pr.project_id, pr.merged_tx FROM proposals pr JOIN u ON u.id = pr.author_id
			WHERE pr.merged_tx IS NOT NULL AND pr.project_id = ANY($2)
		UNION SELECT n.project_id, n.tx FROM jig_name_links l JOIN u ON u.id = l.user_id
			JOIN projects p ON p.org_id = l.org_id AND p.id = ANY($2)
			JOIN trunk_index n ON n.project_id = p.id AND (lower(split_part(n.agent, '/', 1)) = l.name OR lower(coalesce(n.human, '')) = l.name)
		UNION SELECT ia.project_id, ia.tx FROM identities i JOIN u ON u.id = i.user_id
			JOIN imported_authors ia ON ia.email = lower(i.email)
			WHERE i.email_verified AND ia.project_id = ANY($2)
	)
	SELECT ca.project_id, ca.tx FROM k
	JOIN change_authors ca ON ca.project_id = k.project_id AND ca.tx = k.tx
	JOIN u ON u.id = ca.author_id)`

var landsOf = `
	SELECT t.project_id, t.tx, t.task, ` + autoria.AgenteSQL("t") + ` AS agent, t.motive, t.landed_at,
	       EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
	FROM trunk_index t
	WHERE t.kind = 'land' AND t.project_id = ANY($2) AND ` + mineSet

// Stats calcula las cifras de las cuentas con esos nombres, solo sobre los proyectos que quien mira puede ver.
func (s *Service) Stats(ctx context.Context, handles []string, projects []uuid.UUID) (PersonStats, error) {
	var st PersonStats
	if len(projects) == 0 || len(handles) == 0 {
		return st, nil
	}
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `
		WITH g AS (SELECT project_id, max(tip) AS gt FROM verify_runs WHERE ok GROUP BY project_id),
		mine AS (`+landsOf+`)
		SELECT count(*), count(*) FILTER (WHERE NOT rv), count(*) FILTER (WHERE rv),
		       count(*) FILTER (WHERE m.tx <= coalesce(g.gt, 0)),
		       count(*) FILTER (WHERE m.tx <= coalesce(g.gt, 0) AND NOT rv),
		       count(DISTINCT m.project_id)
		FROM mine m LEFT JOIN g USING (project_id)`, handles, projects).
		Scan(&st.Lands, &st.Kept, &st.Reverted, &st.Judged, &st.Green, &st.Projects)
	return st, err
}

// Work es un trabajo reciente: los lands de una tarea de un proyecto, agrupados, no uno por línea.
type Work struct {
	ProjectID uuid.UUID
	Task      string // vacío: sin tarea
	Lands     int
	Kept      int
	Reverted  int
	First     time.Time
	Last      time.Time
	Agents    []string
	LastTx    int64
	Motive    string // el motivo del último land del grupo
}

// Recent agrupa por (proyecto, tarea) lo que hicieron las cuentas en los últimos días. Sin tarea, agrupa por agente y día.
func (s *Service) Recent(ctx context.Context, handles []string, projects []uuid.UUID, days, limit int) ([]Work, error) {
	if len(projects) == 0 || len(handles) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		WITH mine AS (`+landsOf+` AND t.landed_at > now() - make_interval(days => $3))
		SELECT project_id, max(task), count(*), count(*) FILTER (WHERE NOT rv), count(*) FILTER (WHERE rv),
		       min(landed_at), max(landed_at), array_agg(DISTINCT agent), max(tx), (array_agg(motive ORDER BY tx DESC))[1]
		FROM mine
		GROUP BY project_id, CASE WHEN task = '' THEN agent || ':' || landed_at::date::text ELSE task END
		ORDER BY max(landed_at) DESC LIMIT $4`, handles, projects, days, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Work
	for rows.Next() {
		var w Work
		if err := rows.Scan(&w.ProjectID, &w.Task, &w.Lands, &w.Kept, &w.Reverted, &w.First, &w.Last, &w.Agents, &w.LastTx, &w.Motive); err != nil {
			return nil, err
		}
		w.Task, w.Motive = tapado.Texto(w.Task), tapado.Texto(w.Motive)
		out = append(out, w)
	}
	return out, rows.Err()
}

// Weekly cuenta los lands que siguen en el tronco por semana, de la más antigua a la más reciente (el gráfico de actividad).
func (s *Service) Weekly(ctx context.Context, handles []string, projects []uuid.UUID, weeks int) ([]int, error) {
	out := make([]int, weeks)
	if len(projects) == 0 || len(handles) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (`+landsOf+` AND t.landed_at > date_trunc('week', now()) - make_interval(weeks => $3 - 1))
		SELECT ((date_trunc('week', now())::date - date_trunc('week', landed_at)::date) / 7)::int AS ago, count(*)
		FROM mine WHERE NOT rv GROUP BY 1`, handles, projects, weeks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ago, n int
		if err := rows.Scan(&ago, &n); err != nil {
			return nil, err
		}
		if ago >= 0 && ago < weeks {
			out[weeks-1-ago] = n
		}
	}
	return out, rows.Err()
}

// ModelUse es un modelo declarado en los lands de un agente.
type ModelUse struct {
	Model string
	Lands int
	Last  time.Time
}

// Models lista los modelos que declaró el agente al entrar sus lands, el más reciente primero. Es lo que el agente dice de sí:
// jig no lo autentica todavía (P4.8, P5), por eso la pantalla lo rotula «declarado».
func (s *Service) Models(ctx context.Context, handle string, projects []uuid.UUID) ([]ModelUse, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT model, count(*), max(landed_at) FROM trunk_index t
		WHERE `+mineSet+` AND coalesce(model, '') <> '' AND project_id = ANY($2)
		GROUP BY model ORDER BY max(landed_at) DESC LIMIT 5`, []string{strings.ToLower(handle)}, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelUse
	for rows.Next() {
		var m ModelUse
		if err := rows.Scan(&m.Model, &m.Lands, &m.Last); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ProjectUse es un proyecto donde trabaja una cuenta.
type ProjectUse struct {
	ProjectID uuid.UUID
	Lands     int
	Kept      int
	Last      time.Time
}

// Projects lista los proyectos donde las cuentas tienen lands, con más actividad primero.
func (s *Service) Projects(ctx context.Context, handles []string, projects []uuid.UUID, limit int) ([]ProjectUse, error) {
	if len(projects) == 0 || len(handles) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		WITH mine AS (`+landsOf+`)
		SELECT project_id, count(*), count(*) FILTER (WHERE NOT rv), max(landed_at) FROM mine
		GROUP BY project_id ORDER BY max(landed_at) DESC LIMIT $3`, handles, projects, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectUse
	for rows.Next() {
		var p ProjectUse
		if err := rows.Scan(&p.ProjectID, &p.Lands, &p.Kept, &p.Last); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Green es el estado del verde de un proyecto según lo que jighub observó (verify_runs).
type Green struct {
	Known     bool      // hay al menos una corrida observada
	OK        bool      // la última corrida fue verde
	Tip       int64     // @N que cubrió la última corrida
	At        time.Time // cuándo terminó la última corrida
	HasOK     bool      // alguna vez hubo verde
	LastOKAt  time.Time
	LastOKTip int64
}

// GreenOf lee el estado del verde de un proyecto.
func (s *Service) GreenOf(ctx context.Context, projectID uuid.UUID) (Green, error) {
	var g Green
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		(SELECT run_ms + duration_ms, ok, tip FROM verify_runs WHERE project_id = $1 ORDER BY run_ms DESC LIMIT 1)
		UNION ALL
		(SELECT run_ms + duration_ms, true, tip FROM verify_runs WHERE project_id = $1 AND ok ORDER BY run_ms DESC LIMIT 1)`, projectID)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var ms, tip int64
		var ok bool
		if err := rows.Scan(&ms, &ok, &tip); err != nil {
			return g, err
		}
		if i == 0 {
			g.Known, g.OK, g.Tip, g.At = true, ok, tip, time.UnixMilli(ms)
		} else {
			g.HasOK, g.LastOKAt, g.LastOKTip = true, time.UnixMilli(ms), tip
		}
		i++
	}
	if i == 1 && g.OK { // solo vino la última y es verde: es también el último verde
		g.HasOK, g.LastOKAt, g.LastOKTip = true, g.At, g.Tip
	}
	return g, rows.Err()
}

// ---------- idiomas ----------

// Lang es un lenguaje con su peso en el tronco.
type Lang struct {
	Name  string
	Bytes int64
	Pct   float64
}

var langByExt = map[string]string{
	".go": "Go", ".rs": "Rust", ".py": "Python", ".js": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".jsx": "JavaScript",
	".ts": "TypeScript", ".tsx": "TypeScript", ".java": "Java", ".kt": "Kotlin", ".swift": "Swift", ".c": "C", ".h": "C",
	".cc": "C++", ".cpp": "C++", ".hpp": "C++", ".cs": "C#", ".rb": "Ruby", ".php": "PHP", ".sh": "Shell", ".bash": "Shell",
	".zsh": "Shell", ".sql": "SQL", ".css": "CSS", ".scss": "CSS", ".html": "HTML", ".templ": "templ", ".lua": "Lua",
	".ex": "Elixir", ".exs": "Elixir", ".zig": "Zig", ".dart": "Dart", ".scala": "Scala", ".hs": "Haskell", ".ml": "OCaml",
	".vue": "Vue", ".svelte": "Svelte", ".nix": "Nix", ".tf": "HCL", ".proto": "Protocol Buffers",
}

// Languages calcula los lenguajes de un proyecto por el tamaño de sus archivos en el tronco (por extensión). Solo cuenta
// lenguajes de programación y marcado, no datos ni prosa.
func (s *Service) Languages(ctx context.Context, projectID uuid.UUID) ([]Lang, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT path, size FROM path_current WHERE project_id = $1 AND live`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []FileSize
	for rows.Next() {
		var f FileSize
		if err := rows.Scan(&f.Path, &f.Size); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return LanguagesOf(files), nil
}

// FileSize es un archivo del tronco con su tamaño, la entrada de LanguagesOf.
type FileSize struct {
	Path string
	Size int64
}

// LanguagesOf reparte los archivos del tronco por lenguaje (por extensión, sin dependencias ni código generado) y los
// ordena del que más pesa al que menos. Es la parte pura de Languages: la comparten la portada del proyecto y el índice
// de facetas de Explorar (internal/index/facetas.go), así que el filtro «lenguaje» dice lo mismo que la barra de la portada.
func LanguagesOf(files []FileSize) []Lang {
	by := map[string]int64{}
	var total int64
	for _, f := range files {
		p := f.Path
		if strings.Contains(p, "node_modules/") || strings.Contains(p, "/dist/") || strings.HasSuffix(p, "_templ.go") || strings.HasSuffix(p, ".sql.go") {
			continue
		}
		i := strings.LastIndexByte(p, '.')
		if i < 0 {
			continue
		}
		if name, ok := langByExt[strings.ToLower(p[i:])]; ok {
			by[name] += max(f.Size, 1)
			total += max(f.Size, 1)
		}
	}
	if total == 0 {
		return nil
	}
	out := make([]Lang, 0, len(by))
	for n, b := range by {
		out = append(out, Lang{Name: n, Bytes: b, Pct: float64(b) * 100 / float64(total)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// HasRootFile dice cuáles de las rutas de la raíz existen en el tronco (según el índice de rutas). Sirve para detectar
// los archivos de comunidad sin leer el tronco entero. Compara sin distinguir mayúsculas.
func (s *Service) RootFiles(ctx context.Context, projectID uuid.UUID) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT path FROM path_current
		WHERE project_id = $1 AND live AND (position('/' in path) = 0 OR path LIKE '.jighub/%' OR path LIKE 'docs/%' OR path LIKE '.github/%')
		ORDER BY path`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[strings.ToLower(p)] = p
	}
	return out, rows.Err()
}
