package community

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Orden de Explorar.
const (
	SortMoving = "movimiento" // «En movimiento»: tronco sano y revisado, no volumen ni estrellas
	SortNew    = "nuevos"
	SortStars  = "estrellas"
	SortSwarms = "enjambres" // «Enjambres activos»: agentes distintos con lands en las últimas 24 h
)

// WindowDays es la ventana de «En movimiento».
const WindowDays = 14

// Card es un proyecto tal como lo ve Explorar: portada resumida y los números que sostienen su orden.
type Card struct {
	Project          store.Project
	OrgSlug, OrgName string
	Stars, Watchers  int
	Forks            int
	Lands, Reverts   int // en la ventana
	Reviewed         int // lands de la ventana con una revisión posterior en «ok»
	Runs, RunsOK     int // corridas del verificador en la ventana
	Agents24h        int
	LastRunOK        *bool
	LastOKAt         *time.Time
	SinCubrir        bool    // el tronco avanzó desde el último verde: lo último que entró no está probado
	Health           float64 // 0..1
	Activity         float64 // 0..1, satura con pocos lands
	Rank             float64
}

// Base es la ruta del proyecto.
func (c Card) Base() string { return "/" + c.OrgSlug + "/" + c.Project.Slug }

// Rank calcula la salud y el puesto de un proyecto. Premia lo que cuesta inflar: pruebas en verde, lands que siguen en el
// tronco, lands revisados y el tronco en verde ahora. El volumen satura enseguida (20 lands netos ya dan toda la
// puntuación de actividad) y las estrellas solo desempatan: un proyecto que entra mucho y se revierte no sube.
//
//	salud     = 0,35·verde + 0,30·siguen + 0,20·revisados + 0,15·verde-ahora
//	actividad = min(1, ln(1 + lands que siguen) / ln(21))
//	puesto    = salud · actividad + 0,02 · ln(1 + estrellas) / ln(101)
func Rank(c Card) (health, activity, rank float64) {
	green := 0.5 // sin corridas observadas: neutro
	if c.Runs > 0 {
		green = float64(c.RunsOK) / float64(c.Runs)
	}
	kept, reviewed := 0.5, 0.0
	if c.Lands > 0 {
		kept = float64(c.Lands-c.Reverts) / float64(c.Lands)
		reviewed = float64(c.Reviewed) / float64(c.Lands)
	}
	now := 0.5
	if c.LastRunOK != nil {
		now = 0
		if *c.LastRunOK {
			now = 1
		}
	}
	health = 0.35*green + 0.30*kept + 0.20*reviewed + 0.15*now
	net := max(c.Lands-c.Reverts, 0)
	activity = math.Min(1, math.Log(1+float64(net))/math.Log(21))
	rank = health*activity + 0.02*math.Log(1+float64(c.Stars))/math.Log(101)
	return
}

// Valores de los filtros de Explorar que no son un nombre (docs/COMUNIDAD-WEB.md, «Filtros de Explorar»).
const (
	LicenseOther  = "otra"    // facetas: hay texto de licencia, pero no es una conocida tal cual
	LicenseNone   = "ninguna" // filtro: proyectos calculados que no traen archivo de licencia
	AgentsWith    = "con"     // filtro: con agentes que entraron lands en las últimas 24 h
	AgentsWithout = "sin"     // filtro: sin ninguno en ese tiempo
)

// ExploreQuery es lo que pide la pantalla de Explorar. Los filtros vacíos no filtran; se combinan todos con «y».
type ExploreQuery struct {
	Sort   string
	Topic  string
	Text   string
	Limit  int
	Offset int

	Language  string // un lenguaje de LanguagesOf, tal como se escribe («Go»)
	License   string // un SPDX («MIT»), LicenseOther o LicenseNone
	GreenOnly bool   // la última corrida del verificador del tronco salió en verde
	Agents    string // "", AgentsWith o AgentsWithout
}

// cardSelect toma lo que pide recorrer el tronco y las corridas de project_figures cuando vale (del @N indexado y de hace menos
// de dos horas); si no, k es nulo y se calcula aquí. Lo barato (estrellas, seguidores, derivados, agentes de hoy, última
// corrida) se lee siempre.
const cardSelect = `
SELECT p.id, p.org_id, p.slug, p.name, p.description, p.jigd_project, p.visibility, p.created_at, p.topics, p.listed, p.homepage,
       p.origin_project_id, p.origin_tx, p.fork_state, p.fork_via, p.discussions_on, o.slug, o.name,
       (SELECT count(*) FROM stars s WHERE s.project_id = p.id),
       (SELECT count(*) FROM project_subscriptions w WHERE w.project_id = p.id AND w.explicit AND w.level <> 'silencio'),
       (SELECT count(*) FROM projects f WHERE f.origin_project_id = p.id AND f.visibility = 'public'),
       CASE WHEN k.project_id IS NOT NULL THEN k.lands ELSE
           (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > $1) END,
       CASE WHEN k.project_id IS NOT NULL THEN k.reverts ELSE
           (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > $1
                AND EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx)) END,
       CASE WHEN k.project_id IS NOT NULL THEN k.reviewed ELSE
           (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > $1
                AND EXISTS (SELECT 1 FROM land_reviews lr WHERE lr.project_id = t.project_id AND lr.tx = t.tx AND lr.state = 'ok')) END,
       CASE WHEN k.project_id IS NOT NULL THEN k.runs ELSE
           (SELECT count(*) FROM verify_runs v WHERE v.project_id = p.id AND v.run_ms > $2) END,
       CASE WHEN k.project_id IS NOT NULL THEN k.runs_ok ELSE
           (SELECT count(*) FROM verify_runs v WHERE v.project_id = p.id AND v.run_ms > $2 AND v.ok) END,
       (SELECT count(DISTINCT lower(t.agent)) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > now() - interval '24 hours'),
       (SELECT v.ok FROM verify_runs v WHERE v.project_id = p.id ORDER BY v.run_ms DESC LIMIT 1),
       CASE WHEN k.project_id IS NOT NULL THEN k.last_ok_ms ELSE
           (SELECT max(v.run_ms + v.duration_ms) FROM verify_runs v WHERE v.project_id = p.id AND v.ok) END,
       coalesce(coalesce(k.tip, (SELECT s.indexed_tip FROM trunk_index_state s WHERE s.project_id = p.id))
           > (SELECT v.tip FROM verify_runs v WHERE v.project_id = p.id AND v.ok ORDER BY v.run_ms DESC LIMIT 1), false)
FROM projects p JOIN organizations o ON o.id = p.org_id
LEFT JOIN project_figures k ON k.project_id = p.id AND k.computed_at > now() - interval '2 hours'
     AND k.tip = (SELECT s.indexed_tip FROM trunk_index_state s WHERE s.project_id = p.id)`

func scanCards(rows pgx.Rows) ([]Card, error) {
	defer rows.Close()
	var out []Card
	for rows.Next() {
		var c Card
		var okMs *int64
		p := &c.Project
		if err := rows.Scan(&p.ID, &p.OrgID, &p.Slug, &p.Name, &p.Description, &p.JigdProject, &p.Visibility, &p.CreatedAt, &p.Topics, &p.Listed, &p.Homepage,
			&p.OriginProjectID, &p.OriginTx, &p.ForkState, &p.ForkVia, &p.DiscussionsOn, &c.OrgSlug, &c.OrgName,
			&c.Stars, &c.Watchers, &c.Forks, &c.Lands, &c.Reverts, &c.Reviewed, &c.Runs, &c.RunsOK, &c.Agents24h, &c.LastRunOK, &okMs, &c.SinCubrir); err != nil {
			return nil, err
		}
		if okMs != nil {
			t := time.UnixMilli(*okMs)
			c.LastOKAt = &t
		}
		c.Health, c.Activity, c.Rank = Rank(c)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ExploreRef es un proyecto de Explorar en su sitio del orden, todavía sin sus cifras.
type ExploreRef struct {
	ID        uuid.UUID
	Org, Slug string
}

// exploreExact es hasta cuántos proyectos «En movimiento» y «Enjambres activos» se ordenan con las cifras del momento. Por
// encima se usa la puntuación guardada en project_gallery (se rehace cada hora): así una visita no calcula todas las tarjetas.
var exploreExact = 200

const exploreFrom = `
FROM projects p JOIN organizations o ON o.id = p.org_id
LEFT JOIN project_gallery g ON g.project_id = p.id
WHERE p.visibility = 'public' AND p.listed
  AND ($1 = '' OR $1 = ANY(p.topics))
  AND ($2 = '' OR p.name ILIKE '%' || $2 || '%' OR p.description ILIKE '%' || $2 || '%' OR $2 = ANY(p.topics) OR o.slug ILIKE '%' || $2 || '%')
  AND ($3::text = '' OR EXISTS (SELECT 1 FROM project_facets f WHERE f.project_id = p.id AND $3::text = ANY(f.languages)))
  AND ($4::text = '' OR EXISTS (SELECT 1 FROM project_facets f WHERE f.project_id = p.id
                                AND f.license = CASE WHEN $4::text = 'ninguna' THEN '' ELSE $4::text END))
  AND (NOT $5::boolean OR coalesce((SELECT v.ok FROM verify_runs v WHERE v.project_id = p.id ORDER BY v.run_ms DESC LIMIT 1), false))
  AND ($6::text = '' OR ($6::text = 'con') = EXISTS (SELECT 1 FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land'
                                                     AND t.landed_at > now() - interval '24 hours'))`

// El desempate por nombre compara byte a byte, como sortCards.
func exploreOrder(by string) string {
	const tie = `p.name COLLATE "C", p.id`
	switch by {
	case SortNew:
		return `p.created_at DESC, ` + tie
	case SortStars:
		return `(SELECT count(*) FROM stars s WHERE s.project_id = p.id) DESC, ` + tie
	case SortSwarms:
		return `(SELECT count(DISTINCT lower(t.agent)) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land'
			AND t.landed_at > now() - interval '24 hours') DESC, coalesce(g.score, 0) DESC, ` + tie
	}
	return `coalesce(g.score, 0) DESC, ` + tie
}

// ExploreRefs son todos los proyectos públicos que pidieron aparecer y pasan los filtros, en orden (sin Limit ni Offset). Las
// cifras de los que se vayan a enseñar se piden con ListedCards.
func (s *Service) ExploreRefs(ctx context.Context, q ExploreQuery) ([]ExploreRef, error) {
	text := strings.TrimSpace(strings.ToLower(q.Text))
	rows, err := s.pool.Query(ctx, `SELECT p.id, o.slug, p.slug`+exploreFrom+` ORDER BY `+exploreOrder(q.Sort),
		strings.ToLower(strings.TrimSpace(q.Topic)), likeEscape(text),
		strings.TrimSpace(q.Language), strings.TrimSpace(q.License), q.GreenOnly, q.Agents)
	if err != nil {
		return nil, err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ExploreRef])
	if err != nil {
		return nil, err
	}
	if q.Sort == SortNew || q.Sort == SortStars || len(refs) > exploreExact {
		return refs, nil
	}
	cards, err := s.ListedCards(ctx, refs)
	if err != nil {
		return nil, err
	}
	sortCards(cards, q.Sort)
	out := make([]ExploreRef, len(cards))
	for i, c := range cards {
		out[i] = ExploreRef{ID: c.Project.ID, Org: c.OrgSlug, Slug: c.Project.Slug}
	}
	return out, nil
}

// ListedCards arma las tarjetas de esos proyectos en el mismo orden. Se vuelve a mirar que sigan siendo públicos y listados:
// uno que dejó de serlo entre las dos consultas no sale.
func (s *Service) ListedCards(ctx context.Context, refs []ExploreRef) ([]Card, error) {
	ids := make([]uuid.UUID, len(refs))
	for i, r := range refs {
		ids[i] = r.ID
	}
	cards, err := s.CardsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]Card, len(cards))
	for _, c := range cards {
		if c.Project.Visibility == "public" && c.Project.Listed {
			byID[c.Project.ID] = c
		}
	}
	out := make([]Card, 0, len(byID))
	for _, id := range ids {
		if c, ok := byID[id]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// Explore lista los proyectos públicos que pidieron aparecer, ordenados. Devuelve la página y cuántos hay en total.
func (s *Service) Explore(ctx context.Context, q ExploreQuery) ([]Card, int, error) {
	refs, err := s.ExploreRefs(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	total := len(refs)
	if q.Offset >= total {
		return nil, total, nil
	}
	end := total
	if q.Limit > 0 && q.Offset+q.Limit < end {
		end = q.Offset + q.Limit
	}
	cards, err := s.ListedCards(ctx, refs[max(q.Offset, 0):end])
	return cards, total, err
}

// FacetOption es un valor de filtro con cuántos proyectos listados lo cumplen.
type FacetOption struct {
	Value string // para la URL: el lenguaje, el SPDX, LicenseOther o LicenseNone
	N     int
}

// FacetOptions son los valores que ofrecen los filtros de lenguaje y de licencia, con su recuento entre los proyectos públicos
// y listados (de un tema, si se da). Cuentan el catálogo, no lo que dejan pasar los otros filtros activos, y solo los
// proyectos con facetas calculadas.
type FacetOptions struct {
	Languages []FacetOption
	Licenses  []FacetOption
}

// FacetOptions lee los lenguajes (los 12 más usados) y las licencias (las 8 más usadas) de los proyectos de Explorar.
func (s *Service) FacetOptions(ctx context.Context, topic string) (FacetOptions, error) {
	var out FacetOptions
	topic = strings.ToLower(strings.TrimSpace(topic))
	read := func(sql string, limit int, none string) ([]FacetOption, error) {
		rows, err := s.pool.Query(ctx, sql, topic, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var opts []FacetOption
		for rows.Next() {
			var o FacetOption
			if err := rows.Scan(&o.Value, &o.N); err != nil {
				return nil, err
			}
			if o.Value == "" {
				o.Value = none
			}
			opts = append(opts, o)
		}
		return opts, rows.Err()
	}
	var err error
	if out.Languages, err = read(`
		SELECT l, count(*)::int FROM project_facets f JOIN projects p ON p.id = f.project_id, unnest(f.languages) AS l
		WHERE p.visibility = 'public' AND p.listed AND ($1::text = '' OR $1::text = ANY(p.topics))
		GROUP BY l ORDER BY count(*) DESC, l LIMIT $2`, 12, ""); err != nil {
		return out, err
	}
	out.Licenses, err = read(`
		SELECT f.license, count(*)::int FROM project_facets f JOIN projects p ON p.id = f.project_id
		WHERE p.visibility = 'public' AND p.listed AND ($1::text = '' OR $1::text = ANY(p.topics))
		GROUP BY f.license ORDER BY count(*) DESC, f.license LIMIT $2`, 8, LicenseNone)
	return out, err
}

// CardsOf arma las portadas resumidas de proyectos ya elegidos (los de una persona, los que estrelló, los derivados).
func (s *Service) CardsOf(ctx context.Context, ids []uuid.UUID) ([]Card, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	win := time.Now().AddDate(0, 0, -WindowDays)
	rows, err := s.pool.Query(ctx, cardSelect+` WHERE p.id = ANY($3)`, win, win.UnixMilli(), ids)
	if err != nil {
		return nil, err
	}
	return scanCards(rows)
}

// ActiveAgents cuenta los agentes distintos con lands en las últimas 24 h en esos proyectos (uno que trabaja en varios cuenta una vez).
func (s *Service) ActiveAgents(ctx context.Context, projects []uuid.UUID) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT lower(agent)) FROM trunk_index
		WHERE project_id = ANY($1) AND kind = 'land' AND landed_at > now() - interval '24 hours'`, projects).Scan(&n)
	return n, err
}

func sortCards(cs []Card, by string) {
	less := func(i, j int) bool { return cs[i].Rank > cs[j].Rank }
	switch by {
	case SortNew:
		less = func(i, j int) bool { return cs[i].Project.CreatedAt.Time.After(cs[j].Project.CreatedAt.Time) }
	case SortStars:
		less = func(i, j int) bool { return cs[i].Stars > cs[j].Stars }
	case SortSwarms:
		less = func(i, j int) bool {
			if cs[i].Agents24h != cs[j].Agents24h {
				return cs[i].Agents24h > cs[j].Agents24h
			}
			return cs[i].Rank > cs[j].Rank
		}
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if less(i, j) {
			return true
		}
		if less(j, i) {
			return false
		}
		return cs[i].Project.Name < cs[j].Project.Name // desempate estable
	})
}

// likeEscape evita que % y _ del texto escrito funcionen como comodines.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// TopicCount es un tema con cuántos proyectos listados lo usan.
type TopicCount struct {
	Topic string
	N     int
}

// Topics lista los temas de los proyectos públicos listados, los más usados primero.
func (s *Service) Topics(ctx context.Context, limit int) ([]TopicCount, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t, count(*) FROM projects p, unnest(p.topics) AS t
		WHERE p.visibility = 'public' AND p.listed GROUP BY t ORDER BY count(*) DESC, t LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicCount
	for rows.Next() {
		var t TopicCount
		if err := rows.Scan(&t.Topic, &t.N); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NormalizeTopics limpia una lista escrita por una persona: minúsculas, sin repetidos, hasta 12 temas de 2 a 30 caracteres
// con letras, números y guiones.
func NormalizeTopics(raw string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' }) {
		f = strings.Trim(f, "-#")
		if f == "" || seen[f] {
			continue
		}
		if len(f) < 2 || len(f) > 30 {
			return nil, ErrBadInput
		}
		for _, r := range f {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
				return nil, ErrBadInput
			}
		}
		seen[f] = true
		out = append(out, f)
	}
	if len(out) > 12 {
		return nil, ErrBadInput
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// ---------- búsqueda de personas, agentes y organizaciones ----------

// Person es una persona o un agente en un resultado de búsqueda.
type Person struct {
	ID          uuid.UUID
	Handle      string
	DisplayName string
	Kind        string
	Bio         string
	Responsible string // handle del responsable (agentes de una persona) o slug de la organización
}

// SearchPeople busca personas con perfil visible y agentes con perfil público. Con hideAgents solo devuelve personas (`?agentes=ocultar`).
func (s *Service) SearchPeople(ctx context.Context, text string, limit int, hideAgents bool) ([]Person, error) {
	text = likeEscape(strings.TrimSpace(strings.ToLower(text)))
	if text == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.handle, u.display_name, u.kind, u.bio, coalesce(r.handle, o.slug, '')
		FROM users u LEFT JOIN users r ON r.id = u.responsible_user_id LEFT JOIN organizations o ON o.id = u.responsible_org_id
		WHERE u.disabled_at IS NULL AND ((u.kind = 'person' AND NOT u.profile_hidden) OR (u.kind = 'agent' AND u.agent_public
		  AND NOT coalesce(o.private, false)))
		  AND (u.handle ILIKE '%' || $1 || '%' OR u.display_name ILIKE '%' || $1 || '%')
		  AND (NOT $3::boolean OR u.kind <> 'agent')
		ORDER BY (lower(u.handle) = $1) DESC, u.kind, u.handle LIMIT $2`, text, limit, hideAgents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Handle, &p.DisplayName, &p.Kind, &p.Bio, &p.Responsible); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// OrgHit es una organización en un resultado de búsqueda.
type OrgHit struct {
	ID          uuid.UUID
	Slug, Name  string
	Description string
}

// SearchOrgs busca organizaciones públicas.
func (s *Service) SearchOrgs(ctx context.Context, text string, limit int) ([]OrgHit, error) {
	text = likeEscape(strings.TrimSpace(strings.ToLower(text)))
	if text == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id, o.slug, o.name, o.description FROM organizations o
		WHERE (o.slug ILIKE '%' || $1 || '%' OR o.name ILIKE '%' || $1 || '%')
		  AND NOT o.private
		ORDER BY (lower(o.slug) = $1) DESC, o.slug LIMIT $2`, text, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrgHit
	for rows.Next() {
		var h OrgHit
		if err := rows.Scan(&h.ID, &h.Slug, &h.Name, &h.Description); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
