package community

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Actividad (docs/COMUNIDAD-WEB.md): lo que hicieron las cuentas y organizaciones que sigues y los proyectos que observas.
// Todo sale de trunk_index, projects y stars: lo que jig sabe, agrupado por tarea (un renglón por tarea, no uno por land).
// Este paquete no decide qué ve quien mira: la capa web le pasa ya resueltos los proyectos visibles, las cuentas cuyo
// perfil puede ver y lo que observa.

// Fuentes de la actividad.
const (
	FeedAll      = ""
	FeedFollowed = "seguidos"
	FeedWatched  = "observados"
)

// Tipos de autor de un land: una persona entra directamente; un agente entra con su nombre.
const (
	AuthorPerson = "persona"
	AuthorAgent  = "agente"
)

// Tipos de renglón de la actividad.
const (
	ItemWork    = "trabajo"   // lands de una tarea de un proyecto
	ItemProject = "proyecto"  // proyecto nuevo de una organización seguida
	ItemStarred = "destaco"   // una cuenta seguida destacó un proyecto
	ItemStars   = "estrellas" // estrellas nuevas (solo cuenta) en un proyecto observado
)

// FeedAccount es una cuenta seguida cuyo perfil puede ver quien mira.
type FeedAccount struct {
	UserID  uuid.UUID
	Handle  string
	Name    string
	Kind    string   // person | agent
	Handles []string // en minúsculas: la cuenta y, si es una persona, sus agentes (lo que jig anota como `agent` y `human`)
}

// FeedInput es todo lo que la actividad necesita de quien mira.
type FeedInput struct {
	Viewer      uuid.UUID
	Visible     []uuid.UUID   // proyectos que puede leer
	Accounts    []FeedAccount // cuentas que sigue, con perfil visible
	OrgIDs      []uuid.UUID   // organizaciones que sigue
	OrgProjects []uuid.UUID   // proyectos visibles de esas organizaciones
	Watched     []uuid.UUID   // proyectos visibles que observa
	Source      string        // FeedAll | FeedFollowed | FeedWatched
	Who         string        // handle de una cuenta seguida: solo lo suyo
	Kind        string        // AuthorPerson | AuthorAgent: solo lands de ese tipo de autor
	Before      time.Time     // paginación: solo renglones anteriores a este instante (cero: desde ahora)
	Days        int           // ventana hacia atrás
	Limit       int
}

// FeedItem es un renglón de la actividad.
type FeedItem struct {
	Kind      string
	At        time.Time
	ProjectID uuid.UUID
	Via       string // seguidos | observados | ambos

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

	// ItemStars: cuántas estrellas nuevas; ItemStarred: quién destacó
	Stars int
	Who   string
	Name  string
}

// Feed devuelve los renglones más recientes primero y, si hay más, el instante desde el que seguir (Before de la página siguiente).
func (s *Service) Feed(ctx context.Context, in FeedInput) ([]FeedItem, time.Time, error) {
	if in.Limit <= 0 {
		in.Limit = 30
	}
	if in.Days <= 0 {
		in.Days = 60
	}
	before := in.Before
	if before.IsZero() {
		before = time.Now().Add(time.Minute)
	}
	useFollowed := in.Source != FeedWatched
	useWatched := in.Source != FeedFollowed
	filtered := in.Who != "" || in.Kind != ""

	var who []string // lands solo de esta cuenta
	selected := in.Accounts
	if in.Who != "" {
		selected = nil
		for _, a := range in.Accounts {
			if a.Handle == in.Who {
				selected = []FeedAccount{a}
				who = a.Handles
			}
		}
		if selected == nil {
			return nil, time.Time{}, nil // no es una cuenta que siga
		}
	}
	var acctHandles []string
	var acctUsers []uuid.UUID
	for _, a := range selected {
		acctHandles = append(acctHandles, a.Handles...)
		if in.Kind == "" || (in.Kind == AuthorAgent) == (a.Kind == "agent") {
			acctUsers = append(acctUsers, a.UserID)
		}
	}

	var out []FeedItem
	// Trabajo agrupado por tarea.
	if len(in.Visible) > 0 {
		var orgProjects, watched []uuid.UUID
		if useFollowed {
			orgProjects = in.OrgProjects
		}
		if useWatched {
			watched = in.Watched
		}
		if len(acctHandles) > 0 || len(orgProjects) > 0 || len(watched) > 0 {
			items, err := s.feedWork(ctx, in, acctHandles, orgProjects, watched, who, before, useFollowed, useWatched)
			if err != nil {
				return nil, time.Time{}, err
			}
			out = append(out, items...)
		}
	}
	// Proyectos nuevos de organizaciones seguidas: no los hace una cuenta, así que no entran con filtros de cuenta.
	if useFollowed && !filtered && len(in.OrgIDs) > 0 && len(in.Visible) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT id, created_at FROM projects
			WHERE org_id = ANY($1) AND id = ANY($2) AND created_at > now() - make_interval(days => $3) AND created_at < $4
			ORDER BY created_at DESC LIMIT $5`, in.OrgIDs, in.Visible, in.Days, before, in.Limit+1)
		if err != nil {
			return nil, time.Time{}, err
		}
		for rows.Next() {
			it := FeedItem{Kind: ItemProject, Via: FeedFollowed}
			if err := rows.Scan(&it.ProjectID, &it.At); err != nil {
				rows.Close()
				return nil, time.Time{}, err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, time.Time{}, err
		}
	}
	// Proyectos nuevos de temas seguidos: solo públicos, listados y que quien mira puede leer. Los de organizaciones que sigue ya
	// salieron arriba.
	if useFollowed && !filtered && len(in.Visible) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT p.id, p.created_at, min(f.topic) FROM projects p
			JOIN topic_follows f ON f.user_id = $1 AND f.topic = ANY(p.topics)
			WHERE p.id = ANY($2) AND p.visibility = 'public' AND p.listed AND p.archived_at IS NULL AND NOT (p.org_id = ANY($6))
			  AND p.created_at > now() - make_interval(days => $3) AND p.created_at < $4
			GROUP BY p.id ORDER BY p.created_at DESC LIMIT $5`,
			in.Viewer, in.Visible, in.Days, before, in.Limit+1, append([]uuid.UUID{}, in.OrgIDs...))
		if err != nil {
			return nil, time.Time{}, err
		}
		for rows.Next() {
			it := FeedItem{Kind: ItemProject, Via: FeedFollowed}
			if err := rows.Scan(&it.ProjectID, &it.At, &it.Topic); err != nil {
				rows.Close()
				return nil, time.Time{}, err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, time.Time{}, err
		}
	}
	// Proyectos que una cuenta seguida destacó.
	if useFollowed && len(acctUsers) > 0 && len(in.Visible) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT s.project_id, s.created_at, u.handle, u.display_name
			FROM stars s JOIN users u ON u.id = s.user_id
			WHERE s.user_id = ANY($1) AND s.project_id = ANY($2) AND s.created_at > now() - make_interval(days => $3) AND s.created_at < $4
			ORDER BY s.created_at DESC LIMIT $5`, acctUsers, in.Visible, in.Days, before, in.Limit+1)
		if err != nil {
			return nil, time.Time{}, err
		}
		for rows.Next() {
			it := FeedItem{Kind: ItemStarred, Via: FeedFollowed}
			if err := rows.Scan(&it.ProjectID, &it.At, &it.Who, &it.Name); err != nil {
				rows.Close()
				return nil, time.Time{}, err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, time.Time{}, err
		}
	}
	// Estrellas nuevas de lo que observa: solo la cuenta, nunca quién (una estrella no avisa a nadie).
	if useWatched && !filtered && len(in.Watched) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT project_id, count(*), max(created_at) FROM stars
			WHERE project_id = ANY($1) AND user_id <> $2 AND created_at > now() - make_interval(days => $3)
			GROUP BY project_id HAVING max(created_at) < $4
			ORDER BY max(created_at) DESC LIMIT $5`, in.Watched, in.Viewer, in.Days, before, in.Limit+1)
		if err != nil {
			return nil, time.Time{}, err
		}
		for rows.Next() {
			it := FeedItem{Kind: ItemStars, Via: FeedWatched}
			if err := rows.Scan(&it.ProjectID, &it.Stars, &it.At); err != nil {
				rows.Close()
				return nil, time.Time{}, err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, time.Time{}, err
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	var next time.Time
	if len(out) > in.Limit {
		out = out[:in.Limit]
		next = out[len(out)-1].At
	}
	return out, next, nil
}

// feedWork agrupa los lands por (proyecto, tarea). Sin tarea, por agente y día. Un land cuenta si lo hizo una cuenta seguida
// o entró en un proyecto de una organización seguida (fuente «seguidos»), o si entró en un proyecto observado («observados»).
func (s *Service) feedWork(ctx context.Context, in FeedInput, acct []string, orgProjects, watched []uuid.UUID, who []string, before time.Time, useFollowed, useWatched bool) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		    SELECT t.project_id, t.tx, t.task, t.agent, t.motive, t.landed_at,
		           EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv,
		           `+authored+`$1)) AS by_acct,
		           coalesce(t.project_id = ANY($2), false) AS in_org,
		           coalesce(t.project_id = ANY($3), false) AS watched
		    FROM trunk_index t
		    WHERE t.kind = 'land' AND t.project_id = ANY($4) AND t.landed_at > now() - make_interval(days => $5)
		      AND ($6::text[] IS NULL OR `+authored+`$6)))
		      AND ($7::text = '' OR ($7::text = 'agente') = EXISTS (SELECT 1 FROM change_authors ck JOIN users u ON u.id = ck.author_id
		           WHERE ck.project_id = t.project_id AND ck.tx = t.tx AND u.kind = 'agent'))
		)
		SELECT project_id, max(task), count(*), count(*) FILTER (WHERE NOT rv), count(*) FILTER (WHERE rv),
		       max(landed_at), array_agg(DISTINCT agent), max(tx), (array_agg(motive ORDER BY tx DESC))[1],
		       bool_or(by_acct OR in_org), bool_or(watched)
		FROM mine
		WHERE ($8::boolean AND (by_acct OR in_org)) OR ($9::boolean AND watched)
		GROUP BY project_id, CASE WHEN task = '' THEN agent || ':' || landed_at::date::text ELSE task END
		HAVING max(landed_at) < $10
		ORDER BY max(landed_at) DESC LIMIT $11`,
		lowerAll(acct), orgProjects, watched, in.Visible, in.Days, nilIfEmpty(lowerAll(who)), in.Kind, useFollowed, useWatched, before, in.Limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemWork}
		var seg, obs bool
		if err := rows.Scan(&it.ProjectID, &it.Task, &it.Lands, &it.Kept, &it.Reverted, &it.At, &it.Agents, &it.LastTx, &it.Motive, &seg, &obs); err != nil {
			return nil, err
		}
		switch {
		case seg && obs:
			it.Via = "ambos"
		case obs:
			it.Via = FeedWatched
		default:
			it.Via = FeedFollowed
		}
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

func nilIfEmpty(l []string) []string {
	if len(l) == 0 {
		return nil
	}
	return l
}
