package community

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Lo de este archivo alimenta la cara pública hacia fuera: la insignia de verde y el mapa del sitio. Solo lee lo que
// cualquiera ve (proyectos públicos y perfiles públicos); quien lo llama no debe pasarle nada privado.

// Streak es la racha actual del verificador de un proyecto, según lo que jighub observó (verify_runs).
type Streak struct {
	Known bool      // hay al menos una corrida observada
	OK    bool      // la racha es de verde; si no, hay un incidente abierto (en rojo)
	Since time.Time // cuándo terminó la primera corrida de la racha
	Tip   int64     // @N que cubrió la última corrida verde: el @verde
	HasOK bool      // alguna vez hubo verde (Tip y OKAt valen)
	OKAt  time.Time // cuándo terminó la última corrida verde
}

// StreakOf lee la racha de un proyecto: cuánto lleva en verde, o desde cuándo está en rojo.
func (s *Service) StreakOf(ctx context.Context, projectID uuid.UUID) (Streak, error) {
	g, err := s.GreenOf(ctx, projectID)
	if err != nil || !g.Known {
		return Streak{}, err
	}
	st := Streak{Known: true, OK: g.OK, HasOK: g.HasOK, Tip: g.LastOKTip, OKAt: g.LastOKAt, Since: g.At}
	var since *int64
	// La racha empieza en la primera corrida del mismo resultado que sigue a la última del contrario.
	err = s.pool.QueryRow(ctx, `
		SELECT min(run_ms + duration_ms) FROM verify_runs
		WHERE project_id = $1 AND ok = $2
		  AND run_ms > coalesce((SELECT max(run_ms) FROM verify_runs WHERE project_id = $1 AND ok <> $2), -1)`, projectID, g.OK).Scan(&since)
	if err != nil {
		return st, err
	}
	if since != nil {
		st.Since = time.UnixMilli(*since)
	}
	return st, nil
}

// SitemapProject es un proyecto público que pidió aparecer en Explorar, con la fecha de su último cambio.
type SitemapProject struct {
	Org, Slug string
	LastMod   time.Time // último @N, o la creación si todavía no hay
	OrgHidden bool      // la organización es privada: su página no se lista
}

// SitemapDiscussion es una discusión pública visible.
type SitemapDiscussion struct {
	Org, Slug string
	Number    int32
	LastMod   time.Time
}

// SitemapPerson es una cuenta con perfil público y lands en proyectos públicos listados.
type SitemapPerson struct {
	Handle  string
	LastMod time.Time
}

// SitemapWiki es una página de wiki visible de un proyecto público y listado.
type SitemapWiki struct {
	Org, Slug, Page string
	LastMod         time.Time
}

// Sitemap reúne lo que se publica en /sitemap.xml.
type Sitemap struct {
	Projects    []SitemapProject
	Discussions []SitemapDiscussion
	Wiki        []SitemapWiki
	People      []SitemapPerson
}

// sitemapRows es el tope de cada clase de cosa en el mapa del sitio: acota lo que cuesta armarlo.
const sitemapRows = 10000

// Un perfil nuevo no se indexa hasta tener antigüedad o actividad: es donde el spam pone sus enlaces.
const (
	ProfileIndexAge   = 30 * 24 * time.Hour
	ProfileIndexLands = 5
)

// ProfileIndexable dice si un perfil creado en created, con lands en proyectos públicos, ya puede salir en buscadores.
func ProfileIndexable(created time.Time, lands int) bool {
	return lands >= ProfileIndexLands || time.Since(created) >= ProfileIndexAge
}

// SitemapData lista, en orden estable, los proyectos públicos listados, sus discusiones y páginas de wiki visibles y los perfiles
// públicos con actividad. Se lee cada vez: lo que deja de ser público sale en la siguiente petición. Un proyecto público que no pidió aparecer en Explorar no entra (la regla de «listed» vale también para buscadores).
func (s *Service) SitemapData(ctx context.Context) (Sitemap, error) {
	var out Sitemap
	rows, err := s.pool.Query(ctx, `
		SELECT o.slug, p.slug, coalesce((SELECT max(t.landed_at) FROM trunk_index t WHERE t.project_id = p.id), p.created_at), o.private
		FROM projects p JOIN organizations o ON o.id = p.org_id
		WHERE `+listedProject+`
		ORDER BY o.slug, p.slug LIMIT $1`, sitemapRows)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p SitemapProject
		if err := rows.Scan(&p.Org, &p.Slug, &p.LastMod, &p.OrgHidden); err != nil {
			rows.Close()
			return out, err
		}
		out.Projects = append(out.Projects, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT o.slug, p.slug, d.number, d.last_activity_at
		FROM discussions d JOIN projects p ON p.id = d.project_id JOIN organizations o ON o.id = p.org_id
		WHERE `+listedProject+` AND p.discussions_on AND NOT d.hidden
		ORDER BY o.slug, p.slug, d.number LIMIT $1`, sitemapRows)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var d SitemapDiscussion
		if err := rows.Scan(&d.Org, &d.Slug, &d.Number, &d.LastMod); err != nil {
			rows.Close()
			return out, err
		}
		out.Discussions = append(out.Discussions, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT o.slug, p.slug, w.slug, w.updated_at
		FROM wiki_pages w JOIN projects p ON p.id = w.project_id JOIN organizations o ON o.id = p.org_id
		WHERE `+listedProject+` AND NOT p.wiki_off AND w.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = w.comment_id AND m.kind = 'hidden')
		ORDER BY o.slug, p.slug, w.number LIMIT $1`, sitemapRows)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var w SitemapWiki
		if err := rows.Scan(&w.Org, &w.Slug, &w.Page, &w.LastMod); err != nil {
			rows.Close()
			return out, err
		}
		out.Wiki = append(out.Wiki, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT u.handle, max(t.landed_at)
		FROM users u
		-- Lo suyo y lo de sus agentes, como en su perfil.
		JOIN users a ON a.id = u.id OR a.responsible_user_id = u.id
		JOIN change_authors ca ON ca.author_id = a.id
		JOIN trunk_index t ON t.project_id = ca.project_id AND t.tx = ca.tx AND t.kind = 'land'
		JOIN projects p ON p.id = t.project_id AND `+listedProject+`
		WHERE u.disabled_at IS NULL AND u.quarantined_at IS NULL
		  AND ((u.kind = 'agent' AND u.agent_public
		    AND NOT EXISTS (SELECT 1 FROM organizations ro WHERE ro.id = u.responsible_org_id AND ro.private))
		    OR (u.kind <> 'agent' AND NOT u.profile_hidden))
		GROUP BY u.handle, u.created_at
		HAVING u.created_at <= $1 OR count(DISTINCT (t.project_id, t.tx)) >= $2
		ORDER BY u.handle LIMIT $3`, time.Now().Add(-ProfileIndexAge), ProfileIndexLands, sitemapRows)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p SitemapPerson
		if err := rows.Scan(&p.Handle, &p.LastMod); err != nil {
			return out, err
		}
		out.People = append(out.People, p)
	}
	return out, rows.Err()
}
