package conv

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// «Mis suscripciones»: lo que una cuenta sigue o silenció, de todos sus proyectos (docs/diseno/mis-suscripciones.md). Todas las
// consultas filtran por la cuenta; qué proyectos puede leer lo decide quien llama con authz. En modo cloud el contexto tiene que
// ver las organizaciones de todos (rls).

// Topes de «mis suscripciones».
const (
	MySubsPageSize = 50
	MySubsMaxPage  = 200
	MySubsMaxBulk  = 100
)

// MySubscriptionsFilter acota la lista. Projects son los proyectos que quien llama puede leer: sin ninguno no sale nada.
type MySubscriptionsFilter struct {
	Projects []uuid.UUID
	State    string // "" | SubSubscribed | SubMuted (cualquier silencio)
	Reason   string // "" | Reason…
	// Moderates son los proyectos donde quien llama ve lo oculto: en los demás, una discusión oculta no sale.
	Moderates []uuid.UUID
}

// MySubscription es una fila de la lista.
type MySubscription struct {
	Project   uuid.UUID
	Kind      string
	Key       string
	State     string
	Reason    string
	UpdatedAt time.Time
}

// SubRef nombra una suscripción propia.
type SubRef struct {
	Project   uuid.UUID
	Kind, Key string
}

// MySubscriptionProjects dice en qué proyectos tiene filas la cuenta, y cuántas en cada uno.
func (s *Service) MySubscriptionProjects(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id, count(*) FROM conv_subscriptions WHERE user_id = $1 GROUP BY project_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// MySubscriptions devuelve hasta limit filas desde offset, lo más reciente primero, y cuántas hay con ese filtro (0 si offset se
// pasó del final).
func (s *Service) MySubscriptions(ctx context.Context, userID uuid.UUID, f MySubscriptionsFilter, limit, offset int) ([]MySubscription, int, error) {
	if len(f.Projects) == 0 {
		return nil, 0, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT project_id, subject_kind, subject_key, state, reason, updated_at, count(*) OVER ()
		FROM conv_subscriptions
		WHERE user_id = $1 AND project_id = ANY($2)
		  AND ($3 = '' OR ($3 = 'subscribed' AND state = 'subscribed') OR ($3 = 'muted' AND state <> 'subscribed'))
		  AND ($4 = '' OR reason = $4)
		  AND NOT (subject_kind = 'discussion' AND NOT (project_id = ANY(coalesce($7::uuid[], '{}'))) AND EXISTS (
		      SELECT 1 FROM discussions d WHERE d.project_id = conv_subscriptions.project_id AND d.number::text = conv_subscriptions.subject_key AND d.hidden))
		ORDER BY updated_at DESC, project_id, subject_kind, subject_key
		LIMIT $5 OFFSET $6`, userID, f.Projects, f.State, f.Reason, limit, offset, f.Moderates)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []MySubscription
	total := 0
	for rows.Next() {
		var m MySubscription
		if err := rows.Scan(&m.Project, &m.Kind, &m.Key, &m.State, &m.Reason, &m.UpdatedAt, &total); err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// SubjectTitle es el título de un sujeto y la forma de nombrarlo y enlazarlo. Vacío si el tipo ya no está registrado.
func (s *Service) SubjectTitle(ctx context.Context, project uuid.UUID, kind, key string) (label, ref, path, title string) {
	k, ok := s.KindOf(kind)
	if !ok {
		return kind, key, "", ""
	}
	if k.Title != nil {
		title = k.Title(ctx, s.q, project, key)
	}
	return k.Label, k.Ref(key), k.Path(key), title
}

// SubjectTitles son los títulos de SubjectTitle para muchas a la vez: una consulta por proyecto y tipo (Kind.Found).
func (s *Service) SubjectTitles(ctx context.Context, refs []SubRef) map[SubRef]string {
	want := asks{}
	for _, r := range refs {
		want.add(ctx, r.Project, r.Kind, r.Key)
	}
	found := s.titles(want)
	out := make(map[SubRef]string, len(refs))
	for _, r := range refs {
		out[r] = found[askKey{r.Project, r.Kind}][r.Key]
	}
	return out
}

func splitRefs(refs []SubRef) (projects []uuid.UUID, kinds, keys []string) {
	for _, r := range refs {
		projects, kinds, keys = append(projects, r.Project), append(kinds, r.Kind), append(keys, r.Key)
	}
	return projects, kinds, keys
}

// RemoveMySubscriptions quita esas filas de la cuenta (seguidas o silenciadas) y dice cuántas había.
func (s *Service) RemoveMySubscriptions(ctx context.Context, userID uuid.UUID, refs []SubRef) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	projects, kinds, keys := splitRefs(refs)
	tag, err := s.pool.Exec(ctx, `DELETE FROM conv_subscriptions WHERE user_id = $1
		AND (project_id, subject_kind, subject_key) IN (SELECT * FROM unnest($2::uuid[], $3::text[], $4::text[]))`,
		userID, projects, kinds, keys)
	return int(tag.RowsAffected()), err
}

// MuteMySubscriptions silencia las que la cuenta seguía; lo ya silenciado se queda como estaba.
func (s *Service) MuteMySubscriptions(ctx context.Context, userID uuid.UUID, refs []SubRef) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	projects, kinds, keys := splitRefs(refs)
	tag, err := s.pool.Exec(ctx, `UPDATE conv_subscriptions SET state = 'muted', reason = 'manual', updated_at = now()
		WHERE user_id = $1 AND state = 'subscribed'
		AND (project_id, subject_kind, subject_key) IN (SELECT * FROM unnest($2::uuid[], $3::text[], $4::text[]))`,
		userID, projects, kinds, keys)
	return int(tag.RowsAffected()), err
}

// RemoveMySubscriptionsIn quita todo lo de la cuenta en esos proyectos.
func (s *Service) RemoveMySubscriptionsIn(ctx context.Context, userID uuid.UUID, projects []uuid.UUID) (int, error) {
	if len(projects) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM conv_subscriptions WHERE user_id = $1 AND project_id = ANY($2)`, userID, projects)
	return int(tag.RowsAffected()), err
}
