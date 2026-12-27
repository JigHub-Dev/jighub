package community

// La galería del inicio (`/`): proyectos para descubrir. Lee lo precalculado (project_gallery, project_facets, project_covers)
// para no recorrer troncos ni corridas en cada visita, y lo público entero en movimiento o nuevos sale además ya ordenado
// (gallery_order, gallery_topics: los mantiene la base). Quién ve qué lo decide quien llama: `Only`.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
)

// GalleryQuery pide una página de la galería.
type GalleryQuery struct {
	// Only, si no es nil, limita a esos proyectos (lo que la persona puede ver en una instalación de empresa; vacío: nada).
	// Con nil salen los públicos.
	Only   []uuid.UUID
	Text   string
	Topic  string
	Sort   string // SortMoving, SortNew o SortWeek; al buscar con filtros, también SortStars y SortSwarms
	Limit  int
	Offset int
	// NoArchived deja fuera los archivados (el inicio).
	NoArchived bool
}

// GalleryCard es un proyecto en la galería.
type GalleryCard struct {
	ID           uuid.UUID
	Org, Slug    string
	Name         string
	Description  string // la del proyecto; vacía, se usa Summary
	Summary      string // primera frase del README
	Image        string // primera imagen útil del README
	CoverVersion string // portada subida; vacía si no hay
	Language     string
	Topics       []string
	ChangedAt    *time.Time
	Stars        int
	Week         *Week // solo con SortWeek: por qué sale
	HelpWanted   int   // tareas para empezar libres (busca_ayuda.go); lo pone quien pinta
	Archived     bool
}

// Sentence es la frase de la tarjeta: la descripción, si no la primera del README, y si no nada.
func (c GalleryCard) Sentence() string {
	if d := strings.TrimSpace(c.Description); d != "" {
		return d
	}
	return c.Summary
}

// galleryScope filtra por quién ve qué; $1 es GalleryQuery.Only.
const galleryScope = `($1::uuid[] IS NULL AND ` + publicProject + `
	OR p.id = ANY($1::uuid[]))`

// galleryColumns y galleryJoins son las tarjetas de una página: `pagina` trae los id y `p` y `o` sus filas.
const (
	galleryColumns = `p.id, o.slug, p.slug, p.name, p.description, coalesce(g.summary, ''), coalesce(g.image, ''), coalesce(c.version, ''),
		       coalesce(f.languages[1], ''), p.topics, g.changed_at, (SELECT count(*) FROM stars s WHERE s.project_id = p.id), p.archived_at IS NOT NULL`
	galleryJoins = `
		JOIN projects p ON p.id = pagina.id
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN project_gallery g ON g.project_id = p.id
		LEFT JOIN project_facets f ON f.project_id = p.id
		LEFT JOIN project_covers c ON c.project_id = p.id`
)

// galleryStoredOrder son los órdenes que están guardados en gallery_order (alias l), sobre todo lo público.
var galleryStoredOrder = map[string]string{
	"":         `l.sunk, l.score DESC, l.changed_at DESC NULLS LAST, l.created_at DESC, l.project_id`,
	SortMoving: `l.sunk, l.score DESC, l.changed_at DESC NULLS LAST, l.created_at DESC, l.project_id`,
	SortNew:    `l.sunk, l.created_at DESC, l.project_id`,
}

// galleryStored es Gallery sin buscar ni filtrar: la página sale del índice del orden guardado. La página y el total vuelven a
// exigir publicProject a `projects`: un orden atrasado nunca enseña ni cuenta algo que ya no es público.
func (s *Service) galleryStored(ctx context.Context, q GalleryQuery, order string) ([]GalleryCard, int, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT `+galleryColumns+`,
		       (SELECT count(*) FROM projects p WHERE `+publicProject+` AND (NOT $1::bool OR p.archived_at IS NULL))
		FROM (
			SELECT l.project_id AS id, l.sunk, l.score, l.changed_at, l.created_at, l.project_id
			FROM gallery_order l
			JOIN projects p ON p.id = l.project_id
			WHERE l.listed AND `+publicProject+` AND (NOT $1::bool OR NOT l.archived AND p.archived_at IS NULL)
			ORDER BY `+order+`
			LIMIT $2 OFFSET $3
		) pagina`+galleryJoins+`
		ORDER BY `+strings.ReplaceAll(order, "l.", "pagina."),
		q.NoArchived, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, err
	}
	return scanGallery(rows)
}

func scanGallery(rows pgx.Rows) ([]GalleryCard, int, error) {
	defer rows.Close()
	var out []GalleryCard
	total := 0
	for rows.Next() {
		var c GalleryCard
		if err := rows.Scan(&c.ID, &c.Org, &c.Slug, &c.Name, &c.Description, &c.Summary, &c.Image, &c.CoverVersion,
			&c.Language, &c.Topics, &c.ChangedAt, &c.Stars, &c.Archived, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// Gallery devuelve la página pedida y cuántos proyectos coinciden. Los vacíos o rotos van al final, sin marca.
func (s *Service) Gallery(ctx context.Context, q GalleryQuery) ([]GalleryCard, int, error) {
	if q.Sort == SortWeek {
		return s.galleryWeek(ctx, q)
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	if stored, ok := galleryStoredOrder[q.Sort]; ok && q.Only == nil && text == "" && strings.TrimSpace(q.Topic) == "" {
		return s.galleryStored(ctx, q, stored)
	}
	return s.galleryQueried(ctx, q)
}

// galleryQueried ordena y cuenta leyendo los proyectos: lo que no está guardado (buscar, un tema, lo que ve una persona).
func (s *Service) galleryQueried(ctx context.Context, q GalleryQuery) ([]GalleryCard, int, error) {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	order := `coalesce(g.sunk, true), coalesce(g.score, 0) DESC, g.changed_at DESC NULLS LAST, p.created_at DESC, p.id`
	switch q.Sort {
	case SortNew:
		order = `coalesce(g.sunk, true), p.created_at DESC, p.id`
	case SortStars:
		order = `(SELECT count(*) FROM stars st WHERE st.project_id = p.id) DESC, p.id`
	case SortSwarms:
		order = `(SELECT count(DISTINCT lower(t.agent)) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land'
			AND t.landed_at > now() - interval '24 hours') DESC, coalesce(g.score, 0) DESC, p.id`
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		WITH pagina AS (
			SELECT p.id, row_number() OVER (ORDER BY `+order+`) AS puesto, count(*) OVER () AS total
			FROM projects p
			JOIN organizations o ON o.id = p.org_id
			LEFT JOIN project_gallery g ON g.project_id = p.id
			WHERE `+galleryScope+`
			  AND ($2::text = '' OR $2::text = ANY(p.topics))
			  AND ($3::text = '' OR p.name ILIKE '%' || $3 || '%' OR p.slug ILIKE '%' || $3 || '%' OR o.slug ILIKE '%' || $3 || '%'
			       OR p.description ILIKE '%' || $3 || '%' OR g.summary ILIKE '%' || $3 || '%' OR $4::text = ANY(p.topics))
			  AND (NOT $7::bool OR p.archived_at IS NULL)
			ORDER BY puesto
			LIMIT $5 OFFSET $6
		)
		SELECT `+galleryColumns+`, pagina.total
		FROM pagina`+galleryJoins+`
		ORDER BY pagina.puesto`,
		q.Only, strings.ToLower(strings.TrimSpace(q.Topic)), likeEscape(text), text, q.Limit, q.Offset, q.NoArchived)
	if err != nil {
		return nil, 0, err
	}
	return scanGallery(rows)
}

// galleryWeek es la galería de «Esta semana»: mismo alcance y mismas tarjetas, con el orden de la semana.
func (s *Service) galleryWeek(ctx context.Context, q GalleryQuery) ([]GalleryCard, int, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id FROM projects p WHERE `+galleryScope+`
		AND ($2::text = '' OR $2::text = ANY(p.topics))
		AND (NOT $3::bool OR p.archived_at IS NULL) ORDER BY p.name COLLATE "C", p.id`,
		q.Only, strings.ToLower(strings.TrimSpace(q.Topic)), q.NoArchived)
	if err != nil {
		return nil, 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, 0, err
	}
	ids, week, err := s.byWeek(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	total := len(ids)
	if q.Offset >= total {
		return nil, total, nil
	}
	page := ids[max(q.Offset, 0):]
	if q.Limit > 0 && q.Limit < len(page) {
		page = page[:q.Limit]
	}
	cards, _, err := s.Gallery(ctx, GalleryQuery{Only: page, Limit: len(page)})
	if err != nil {
		return nil, 0, err
	}
	byID := make(map[uuid.UUID]GalleryCard, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	out := make([]GalleryCard, 0, len(page))
	for _, id := range page {
		if c, ok := byID[id]; ok {
			w := week[id]
			c.Week = &w
			out = append(out, c)
		}
	}
	return out, total, nil
}

// GalleryTopics son los temas de más organizaciones distintas entre los proyectos que la galería puede mostrar.
func (s *Service) GalleryTopics(ctx context.Context, only []uuid.UUID, limit int) ([]string, error) {
	if only != nil {
		return s.galleryTopicsQueried(ctx, only, limit)
	}
	// Los recuentos, guardados. De cada tema que sale se comprueba que aún lo lleve algo público. Con `= ANY` y no `@>`: así el
	// planificador recorre los proyectos y para en el primero, en vez de juntar por el índice de temas todos los de uno común.
	return s.topicRows(ctx, `SELECT g.topic FROM gallery_topics g
		WHERE EXISTS (SELECT 1 FROM projects p WHERE `+publicProject+` AND g.topic = ANY (p.topics))
		ORDER BY g.orgs DESC, g.projects DESC, g.topic LIMIT $1`, limit)
}

// galleryTopicsQueried cuenta los temas leyendo los proyectos.
func (s *Service) galleryTopicsQueried(ctx context.Context, only []uuid.UUID, limit int) ([]string, error) {
	return s.topicRows(ctx, `SELECT t FROM projects p, unnest(p.topics) AS t WHERE `+galleryScope+`
		GROUP BY t ORDER BY count(DISTINCT p.org_id) DESC, count(*) DESC, t LIMIT $2`, only, limit)
}

func (s *Service) topicRows(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
