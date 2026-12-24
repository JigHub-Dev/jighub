package community

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/hechos"
	"jighub/internal/tapado"
)

// Actividad (docs/COMUNIDAD-WEB.md): lo que hicieron las cuentas y organizaciones que sigues y los proyectos que observas.
// Sale de trunk_index, projects, releases y stars (lo que jig sabe, agrupado por tarea: un renglón por tarea, no uno por
// land) y de events (lo hecho fuera del código, internal/hechos). Este paquete no decide qué ve quien mira: la capa web le pasa ya
// resueltos los proyectos visibles, aquellos de los que es miembro, las cuentas cuyo perfil puede ver y lo que observa.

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
	ItemWork     = "trabajo"   // lands de una tarea de un proyecto
	ItemProject  = "proyecto"  // proyecto nuevo de una organización seguida
	ItemStarred  = "destaco"   // una cuenta seguida destacó un proyecto
	ItemStars    = "estrellas" // estrellas nuevas (solo cuenta) en un proyecto observado
	ItemFact     = "hecho"     // algo hecho con el proyecto fuera del código (internal/hechos); solo para miembros
	ItemAnnounce = "anuncio"   // anuncio de una organización seguida (del proyecto de sus discusiones)
	ItemRelease  = "version"   // versión publicada en lo seguido u observado
)

// ActivityType dice si kind es un tipo por el que se puede filtrar la actividad (FeedInput.Only). ItemStarred vale por las
// dos clases de renglón de estrellas.
func ActivityType(kind string) bool {
	switch kind {
	case ItemWork, ItemProject, ItemStarred, ItemFact, ItemAnnounce, ItemRelease:
		return true
	}
	return false
}

// FeedAccount es una cuenta seguida cuyo perfil puede ver quien mira.
type FeedAccount struct {
	UserID  uuid.UUID
	Handle  string
	Name    string
	Kind    string      // person | agent
	Handles []string    // en minúsculas: la cuenta y, si es una persona, sus agentes (lo que jig anota como `agent` y `human`)
	UserIDs []uuid.UUID // la cuenta y, si es una persona, sus agentes: quién figura en lo hecho fuera del código
}

// FeedInput es todo lo que la actividad necesita de quien mira.
type FeedInput struct {
	Viewer      uuid.UUID
	Visible     []uuid.UUID   // proyectos que puede leer
	Member      []uuid.UUID   // de los visibles, los que además son suyos como miembro: solo de estos se cuentan hechos
	Accounts    []FeedAccount // cuentas que sigue, con perfil visible
	OrgIDs      []uuid.UUID   // organizaciones que sigue
	OrgProjects []uuid.UUID   // proyectos visibles de esas organizaciones
	Watched     []uuid.UUID   // proyectos visibles que observa
	Source      string        // FeedAll | FeedFollowed | FeedWatched
	Who         string        // handle de una cuenta seguida: solo lo suyo
	Kind        string        // AuthorPerson | AuthorAgent: solo lands de ese tipo de autor
	Only        string        // un ActivityType: solo renglones de esa clase; vacío, todos
	NoReleases  bool          // quien llama pone las versiones por su cuenta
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

	// ItemFact: la frase (sin nombres), quién fue y, si fue un agente, quién responde por él (cero: no consta)
	Title         string
	ActorID       uuid.UUID
	ResponsibleID uuid.UUID

	// ItemAnnounce: el número de la discusión; el título va en Title
	Number int

	// ItemRelease: la versión; su título va en Title y quién la creó en ActorID
	Tag        string
	Prerelease bool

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
	wants := func(kind string) bool { return in.Only == "" || in.Only == kind }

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
	var acctActors []string
	var acctIDs []uuid.UUID
	var whoActors []string // hechos solo de esta cuenta
	for _, a := range selected {
		acctHandles = append(acctHandles, a.Handles...)
		for _, id := range a.UserIDs {
			acctActors = append(acctActors, id.String())
			acctIDs = append(acctIDs, id)
		}
		if in.Who != "" {
			whoActors = append([]string{}, acctActors...)
		}
		if in.Kind == "" || (in.Kind == AuthorAgent) == (a.Kind == "agent") {
			acctUsers = append(acctUsers, a.UserID)
		}
	}

	var out []FeedItem
	// Trabajo agrupado por tarea.
	if len(in.Visible) > 0 && wants(ItemWork) {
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
	// Lo hecho con el proyecto fuera del código, solo donde quien mira es miembro.
	if len(in.Member) > 0 && wants(ItemFact) {
		var actors []string
		var orgProjects, watched []uuid.UUID
		if useFollowed {
			actors, orgProjects = acctActors, in.OrgProjects
		}
		if useWatched {
			watched = in.Watched
		}
		if len(actors) > 0 || len(orgProjects) > 0 || len(watched) > 0 {
			items, err := s.feedFacts(ctx, in, actors, whoActors, orgProjects, watched, before, useFollowed, useWatched)
			if err != nil {
				return nil, time.Time{}, err
			}
			out = append(out, items...)
		}
	}
	// Proyectos nuevos de organizaciones seguidas: no los hace una cuenta, así que no entran con filtros de cuenta.
	if useFollowed && !filtered && len(in.OrgIDs) > 0 && len(in.Visible) > 0 && wants(ItemProject) {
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
	if useFollowed && !filtered && len(in.Visible) > 0 && wants(ItemProject) {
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
	// Proyectos nuevos de cuentas seguidas, los que quien mira puede leer. Los de organizaciones o temas que sigue ya salieron.
	if useFollowed && !filtered && len(acctIDs) > 0 && len(in.Visible) > 0 && wants(ItemProject) {
		rows, err := s.pool.Query(ctx, `
			SELECT p.id, p.created_at, u.id, u.handle, u.display_name FROM projects p
			JOIN users u ON u.id = p.created_by
			WHERE p.created_by = ANY($1) AND p.id = ANY($2) AND p.archived_at IS NULL AND NOT (p.org_id = ANY($6))
			  AND NOT (p.visibility = 'public' AND p.listed AND EXISTS (SELECT 1 FROM topic_follows f WHERE f.user_id = $7 AND f.topic = ANY(p.topics)))
			  AND p.created_at > now() - make_interval(days => $3) AND p.created_at < $4
			ORDER BY p.created_at DESC LIMIT $5`,
			acctIDs, in.Visible, in.Days, before, in.Limit+1, append([]uuid.UUID{}, in.OrgIDs...), in.Viewer)
		if err != nil {
			return nil, time.Time{}, err
		}
		for rows.Next() {
			it := FeedItem{Kind: ItemProject, Via: FeedFollowed}
			if err := rows.Scan(&it.ProjectID, &it.At, &it.ActorID, &it.Who, &it.Name); err != nil {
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
	// Anuncios de las organizaciones seguidas: los del proyecto del que salen sus discusiones, si quien mira lo puede leer.
	if useFollowed && !filtered && len(in.OrgIDs) > 0 && len(in.Visible) > 0 && wants(ItemAnnounce) {
		items, err := s.feedAnnouncements(ctx, in, before)
		if err != nil {
			return nil, time.Time{}, err
		}
		out = append(out, items...)
	}
	// Versiones publicadas: las de los proyectos de organizaciones seguidas u observados y las que creó una cuenta seguida.
	if !in.NoReleases && len(in.Visible) > 0 && wants(ItemRelease) {
		var creators, orgProjects, watched []uuid.UUID
		if useFollowed {
			creators, orgProjects = acctIDs, in.OrgProjects
		}
		if useWatched {
			watched = in.Watched
		}
		if len(creators) > 0 || len(orgProjects) > 0 || len(watched) > 0 {
			items, err := s.feedReleases(ctx, in, creators, orgProjects, watched, before)
			if err != nil {
				return nil, time.Time{}, err
			}
			out = append(out, items...)
		}
	}
	// Proyectos que una cuenta seguida destacó.
	if useFollowed && len(acctUsers) > 0 && len(in.Visible) > 0 && wants(ItemStarred) {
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
	if useWatched && !filtered && len(in.Watched) > 0 && wants(ItemStarred) {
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

// feedReleases son las versiones publicadas y no retiradas. Con filtro de cuenta, solo las que creó ella; con filtro de tipo
// de autor, según quién las creó. Quien pasa los proyectos y las cuentas ya recortó la fuente.
func (s *Service) feedReleases(ctx context.Context, in FeedInput, creators, orgProjects, watched []uuid.UUID, before time.Time) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		    SELECT r.project_id, r.tag, r.title, r.prerelease, r.published_at, r.created_by_id,
		           coalesce(r.created_by_id = ANY($1), false) AS by_acct,
		           coalesce(r.project_id = ANY($2), false) AS in_org,
		           coalesce(r.project_id = ANY($3), false) AS watched
		    FROM releases r
		    WHERE r.state = 'published' AND r.withdrawn_at IS NULL AND r.project_id = ANY($4)
		      AND r.published_at > now() - make_interval(days => $5) AND r.published_at < $6
		      AND (NOT $7::boolean OR coalesce(r.created_by_id = ANY($1), false))
		      AND ($8::text = '' OR EXISTS (SELECT 1 FROM users u
		           WHERE u.id = r.created_by_id AND (u.kind = 'agent') = ($8::text = 'agente')))
		)
		SELECT project_id, tag, title, prerelease, published_at, created_by_id, by_acct OR in_org, watched
		FROM mine
		WHERE by_acct OR in_org OR watched
		ORDER BY published_at DESC, tag LIMIT $9`,
		creators, orgProjects, watched, in.Visible, in.Days, before, in.Who != "", in.Kind, in.Limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemRelease}
		var creator *uuid.UUID
		var seg, obs bool
		if err := rows.Scan(&it.ProjectID, &it.Tag, &it.Title, &it.Prerelease, &it.At, &creator, &seg, &obs); err != nil {
			return nil, err
		}
		if creator != nil {
			it.ActorID = *creator
		}
		it.Via = viaOf(seg, obs)
		out = append(out, it)
	}
	return out, rows.Err()
}

// feedAnnouncements son los anuncios a la vista de las organizaciones seguidas, sin los de cuentas que quien mira bloqueó
// (su responsable cuenta).
func (s *Service) feedAnnouncements(ctx context.Context, in FeedInput, before time.Time) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.project_id, d.number, d.title, d.created_at
		FROM org_discussions od
		JOIN discussions d ON d.project_id = od.project_id
		JOIN discussion_categories c ON c.id = d.category_id AND c.kind = 'anuncio'
		JOIN projects p ON p.id = d.project_id AND p.discussions_on
		WHERE od.org_id = ANY($1) AND d.project_id = ANY($2) AND NOT d.hidden
		  AND d.created_at > now() - make_interval(days => $3) AND d.created_at < $4
		  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
		                  WHERE a.id = d.author_id AND ub.blocker_id = $5)
		ORDER BY d.created_at DESC LIMIT $6`, in.OrgIDs, in.Visible, in.Days, before, in.Viewer, in.Limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemAnnounce, Via: FeedFollowed}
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
// o entró en un proyecto de una organización seguida (fuente «seguidos»), o si entró en un proyecto observado («observados»).
func (s *Service) feedWork(ctx context.Context, in FeedInput, acct []string, orgProjects, watched []uuid.UUID, who []string, before time.Time, useFollowed, useWatched bool) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		    SELECT t.project_id, t.tx, t.task, `+autoria.AgenteSQL("t")+` AS agent, t.motive, t.landed_at,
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
		it.Task, it.Motive = tapado.Texto(it.Task), tapado.Texto(it.Motive)
		it.Via = viaOf(seg, obs)
		out = append(out, it)
	}
	return out, rows.Err()
}

// FactProjects son los de ids con algo hecho fuera del código en la ventana. La capa web decide de cuáles se puede contar.
func (s *Service) FactProjects(ctx context.Context, ids []uuid.UUID, days int) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT project_id FROM events
		WHERE project_id = ANY($1) AND kind = ANY($2) AND created_at > now() - make_interval(days => $3)
		  AND (kind NOT LIKE 'wiki.%' OR jighub_asunto_abierto(project_id, 'wiki'))`, ids, hechos.Kinds, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// feedFacts son los hechos fuera del código de los proyectos de in.Member, uno por renglón, con las mismas fuentes y filtros
// que los lands: cuenta si lo hizo una cuenta seguida o es de un proyecto de una organización seguida («seguidos»), o de un
// proyecto observado («observados»).
func (s *Service) feedFacts(ctx context.Context, in FeedInput, actors, who []string, orgProjects, watched []uuid.UUID, before time.Time, useFollowed, useWatched bool) ([]FeedItem, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
		    SELECT e.id, e.project_id, e.created_at, e.title,
		           e.data->>'actor_id' AS actor, e.data->>'responsible_id' AS responsible,
		           coalesce(e.data->>'actor_id' = ANY($1), false) AS by_acct,
		           coalesce(e.project_id = ANY($2), false) AS in_org,
		           coalesce(e.project_id = ANY($3), false) AS watched
		    FROM events e
		    WHERE e.project_id = ANY($4) AND e.kind = ANY($5) AND e.created_at > now() - make_interval(days => $6) AND e.created_at < $7
		      AND (e.kind NOT LIKE 'wiki.%' OR jighub_asunto_abierto(e.project_id, 'wiki'))
		      AND ($8::text[] IS NULL OR e.data->>'actor_id' = ANY($8))
		      AND ($9::text = '' OR EXISTS (SELECT 1 FROM users u
		           WHERE u.id = (e.data->>'actor_id')::uuid AND (u.kind = 'agent') = ($9::text = 'agente')))
		)
		SELECT project_id, created_at, title, actor::uuid, responsible::uuid, by_acct OR in_org, watched
		FROM mine
		WHERE ($10::boolean AND (by_acct OR in_org)) OR ($11::boolean AND watched)
		ORDER BY created_at DESC, id DESC LIMIT $12`,
		actors, orgProjects, watched, in.Member, hechos.Kinds, in.Days, before, who, in.Kind, useFollowed, useWatched, in.Limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedItem
	for rows.Next() {
		it := FeedItem{Kind: ItemFact}
		var actor, responsible *uuid.UUID
		var seg, obs bool
		if err := rows.Scan(&it.ProjectID, &it.At, &it.Title, &actor, &responsible, &seg, &obs); err != nil {
			return nil, err
		}
		if actor != nil {
			it.ActorID = *actor
		}
		if responsible != nil {
			it.ResponsibleID = *responsible
		}
		it.Via = viaOf(seg, obs)
		out = append(out, it)
	}
	return out, rows.Err()
}

// viaOf dice por qué aparece un renglón.
func viaOf(followed, watched bool) string {
	switch {
	case followed && watched:
		return "ambos"
	case watched:
		return FeedWatched
	}
	return FeedFollowed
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
