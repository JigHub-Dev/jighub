package community

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/tapado"
)

// Lo que hicieron las cuentas, organizaciones y temas que sigues: lo cuentan el resumen semanal y el canal Atom de una
// organización. Sale de trunk_index, projects, releases y discussions (lo que jig sabe, agrupado por tarea: un renglón por
// tarea, no uno por land). Este paquete no decide qué ve quien recibe: la capa web le pasa ya resueltos los proyectos
// visibles y las cuentas cuyo perfil puede ver.

// Tipos de renglón.
const (
	ItemWork     = "trabajo"  // lands de una tarea de un proyecto
	ItemProject  = "proyecto" // proyecto nuevo de una organización, un tema o una cuenta que se sigue
	ItemAnnounce = "anuncio"  // anuncio de una organización seguida (del proyecto de sus discusiones)
	ItemRelease  = "version"  // versión publicada en lo seguido
)

// FeedAccount es una cuenta seguida cuyo perfil puede ver quien la sigue.
type FeedAccount struct {
	Handles []string    // en minúsculas: la cuenta y, si es una persona, sus agentes (lo que jig anota como `agent` y `human`)
	UserIDs []uuid.UUID // la cuenta y, si es una persona, sus agentes: quién figura como autor de proyectos y versiones
}

// FeedInput es todo lo que Feed necesita de quien sigue.
type FeedInput struct {
	Viewer      uuid.UUID
	Visible     []uuid.UUID   // proyectos que puede leer
	Accounts    []FeedAccount // cuentas que sigue, con perfil visible
	OrgIDs      []uuid.UUID   // organizaciones que sigue
	OrgProjects []uuid.UUID   // proyectos visibles de esas organizaciones
	NoReleases  bool          // quien llama pone las versiones por su cuenta
	Days        int           // ventana hacia atrás
	Limit       int
}

// FeedItem es un renglón.
type FeedItem struct {
	Kind      string
	At        time.Time
	ProjectID uuid.UUID

	// ItemWork
	Task     string
	Motive   string
	Lands    int
	Kept     int
	Reverted int
	Agents   []string
	LastTx   int64

	// ItemProject que llega por un tema seguido (vacío si es de una organización)
	Topic string

	// ItemAnnounce y ItemRelease: su título; la discusión del anuncio y la versión publicada.
	Title      string
	Number     int
	Tag        string
	Prerelease bool
}

// Feed devuelve los renglones más recientes primero.
func (s *Service) Feed(ctx context.Context, in FeedInput) ([]FeedItem, error) {
	if in.Limit <= 0 {
		in.Limit = 30
	}
	if in.Days <= 0 {
		in.Days = 60
	}
	var handles []string
	var authors []uuid.UUID
	for _, a := range in.Accounts {
		handles = append(handles, a.Handles...)
		authors = append(authors, a.UserIDs...)
	}
	if len(in.Visible) == 0 {
		return nil, nil
	}

	var out []FeedItem
	// Trabajo agrupado por tarea.
	if len(handles) > 0 || len(in.OrgProjects) > 0 {
		items, err := s.feedWork(ctx, in, handles)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	// Proyectos nuevos: de organizaciones seguidas, de temas seguidos (públicos) y de cuentas seguidas; cada uno sale una vez.
	orgs := append([]uuid.UUID{}, in.OrgIDs...)
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.created_at, coalesce(t.topic, '') FROM projects p
		LEFT JOIN LATERAL (SELECT min(f.topic) AS topic FROM topic_follows f
		    WHERE f.user_id = $1 AND f.topic = ANY(p.topics) AND p.visibility = 'public' AND p.archived_at IS NULL
		      AND NOT (p.org_id = ANY($2))) t ON true
		WHERE p.id = ANY($3) AND p.created_at > now() - make_interval(days => $4)
		  AND (p.org_id = ANY($2) OR t.topic IS NOT NULL OR (p.created_by = ANY($5) AND p.archived_at IS NULL))
		ORDER BY p.created_at DESC LIMIT $6`, in.Viewer, orgs, in.Visible, in.Days, authors, in.Limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		it := FeedItem{Kind: ItemProject}
		if err := rows.Scan(&it.ProjectID, &it.At, &it.Topic); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Anuncios de las organizaciones seguidas: los del proyecto del que salen sus discusiones, si quien sigue lo puede leer.
	if len(in.OrgIDs) > 0 {
		items, err := s.feedAnnouncements(ctx, in)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	// Versiones publicadas: las de los proyectos de organizaciones seguidas y las que creó una cuenta seguida.
	if !in.NoReleases && (len(authors) > 0 || len(in.OrgProjects) > 0) {
		items, err := s.feedReleases(ctx, in, authors)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if len(out) > in.Limit {
		out = out[:in.Limit]
	}
	return out, nil
}

// feedReleases son las versiones publicadas y no retiradas de lo que se sigue.
func (s *Service) feedReleases(ctx context.Context, in FeedInput, creators []uuid.UUID) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.project_id, r.tag, r.title, r.prerelease, r.published_at
		FROM releases r
		WHERE r.state = 'published' AND r.withdrawn_at IS NULL AND r.project_id = ANY($1)
		  AND r.published_at > now() - make_interval(days => $2)
		  AND (r.created_by_id = ANY($3) OR r.project_id = ANY($4))
		ORDER BY r.published_at DESC, r.tag LIMIT $5`, in.Visible, in.Days, creators, in.OrgProjects, in.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemRelease}
		if err := rows.Scan(&it.ProjectID, &it.Tag, &it.Title, &it.Prerelease, &it.At); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// feedAnnouncements son los anuncios a la vista de las organizaciones seguidas, sin los de cuentas que quien sigue bloqueó
// (su responsable cuenta).
func (s *Service) feedAnnouncements(ctx context.Context, in FeedInput) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.project_id, d.number, d.title, d.created_at
		FROM org_discussions od
		JOIN discussions d ON d.project_id = od.project_id
		JOIN discussion_categories c ON c.id = d.category_id AND c.kind = 'anuncio'
		JOIN projects p ON p.id = d.project_id AND p.discussions_on
		WHERE od.org_id = ANY($1) AND d.project_id = ANY($2) AND NOT d.hidden
		  AND d.created_at > now() - make_interval(days => $3)
		  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
		                  WHERE a.id = d.author_id AND ub.blocker_id = $4)
		ORDER BY d.created_at DESC LIMIT $5`, in.OrgIDs, in.Visible, in.Days, in.Viewer, in.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemAnnounce}
		var number int32
		if err := rows.Scan(&it.ProjectID, &number, &it.Title, &it.At); err != nil {
			return nil, err
		}
		it.Number = int(number)
		out = append(out, it)
	}
	return out, rows.Err()
}

// feedWork agrupa los lands por (proyecto, tarea). Sin tarea, por agente y día. Un land cuenta si lo hizo una cuenta seguida
// o entró en un proyecto de una organización seguida.
func (s *Service) feedWork(ctx context.Context, in FeedInput, acct []string) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		    SELECT t.project_id, t.tx, t.task, `+autoria.AgenteSQL("t")+` AS agent, t.motive, t.landed_at,
		           EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
		    FROM trunk_index t
		    WHERE t.kind = 'land' AND t.project_id = ANY($3) AND t.landed_at > now() - make_interval(days => $4)
		      AND (coalesce(t.project_id = ANY($2), false) OR `+authored+`$1)))
		)
		SELECT project_id, max(task), count(*), count(*) FILTER (WHERE NOT rv), count(*) FILTER (WHERE rv),
		       max(landed_at), array_agg(DISTINCT agent), max(tx), (array_agg(motive ORDER BY tx DESC))[1]
		FROM mine
		GROUP BY project_id, CASE WHEN task = '' THEN agent || ':' || landed_at::date::text ELSE task END
		ORDER BY max(landed_at) DESC LIMIT $5`, lowerAll(acct), in.OrgProjects, in.Visible, in.Days, in.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemWork}
		if err := rows.Scan(&it.ProjectID, &it.Task, &it.Lands, &it.Kept, &it.Reverted, &it.At, &it.Agents, &it.LastTx, &it.Motive); err != nil {
			return nil, err
		}
		it.Task, it.Motive = tapado.Texto(it.Task), tapado.Texto(it.Motive)
		out = append(out, it)
	}
	return out, rows.Err()
}

func lowerAll(l []string) []string {
	if l == nil {
		return nil
	}
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = strings.ToLower(s)
	}
	return out
}
