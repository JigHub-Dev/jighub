package community

// «Para ti»: proyectos que quien mira no tiene todavía y que tocan lo que sigue, destaca u observa. Cada uno dice por qué
// sale; las estrellas totales y el número de cambios no cuentan. Quién ve qué lo decide quien llama, igual que en la
// galería (`only`).

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// ForYouMax acota la lista: es para mirar de un vistazo, no un catálogo.
const ForYouMax = 30

// Suggestion es un proyecto sugerido y las razones, de la más fuerte a la más débil.
type Suggestion struct {
	ID      uuid.UUID
	Reasons []string
}

// ForYou sugiere proyectos a `user`. Con `only` nil salen los públicos que piden aparecer; si no, los de esa lista. No
// salen los archivados, los que ya destaca u observa ni los de sus organizaciones.
func (s *Service) ForYou(ctx context.Context, user uuid.UUID, only []uuid.UUID, limit int) ([]Suggestion, error) {
	if limit <= 0 || limit > ForYouMax {
		limit = ForYouMax
	}
	// Los puntos: tema seguido 3, cuenta seguida que lo destacó 2 (hasta tres), organización seguida 2, tema en común con lo
	// destacado u observado 1 (hasta tres). Lo sin cambios o en rojo va al final, como en la galería.
	rows, err := s.pool.Query(ctx, `
		WITH seguidas AS (SELECT followee_user_id AS id FROM follows WHERE follower_id = $2 AND followee_user_id IS NOT NULL),
		orgs AS (SELECT followee_org_id AS id FROM follows WHERE follower_id = $2 AND followee_org_id IS NOT NULL),
		temas AS (SELECT topic FROM topic_follows WHERE user_id = $2),
		mios AS (SELECT project_id AS id FROM stars WHERE user_id = $2
		         UNION SELECT project_id FROM project_subscriptions WHERE user_id = $2 AND explicit),
		afines AS (SELECT DISTINCT t FROM projects m, unnest(m.topics) AS t
		           WHERE m.id IN (SELECT id FROM mios) AND m.visibility = 'public' AND t NOT IN (SELECT topic FROM temas)),
		destacados AS (
		    SELECT s.project_id, array_agg(u.handle ORDER BY s.created_at DESC, u.handle) AS quienes
		    FROM stars s JOIN users u ON u.id = s.user_id LEFT JOIN organizations ro ON ro.id = u.responsible_org_id
		    WHERE s.user_id IN (SELECT id FROM seguidas) AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
		      AND ((u.kind = 'person' AND NOT u.profile_hidden) OR (u.kind = 'agent' AND u.agent_public AND NOT coalesce(ro.private, false)))
		    GROUP BY s.project_id),
		candidatos AS (
		    SELECT p.id, coalesce(g.sunk, true) AS hundido, coalesce(g.score, 0) AS puntuacion,
		           ARRAY(SELECT t FROM unnest(p.topics) AS t WHERE t IN (SELECT topic FROM temas) ORDER BY t) AS seguidos,
		           ARRAY(SELECT t FROM unnest(p.topics) AS t WHERE t IN (SELECT t FROM afines) ORDER BY t) AS comunes,
		           coalesce(d.quienes, '{}'::text[]) AS quienes,
		           p.org_id IN (SELECT id FROM orgs) AS de_org
		    FROM projects p
		    LEFT JOIN project_gallery g ON g.project_id = p.id
		    LEFT JOIN destacados d ON d.project_id = p.id
		    WHERE (`+galleryScope+`)
		      AND p.archived_at IS NULL
		      AND p.id NOT IN (SELECT id FROM mios)
		      AND NOT EXISTS (SELECT 1 FROM org_members om WHERE om.org_id = p.org_id AND om.user_id = $2))
		SELECT id, seguidos, comunes, quienes, de_org FROM candidatos
		WHERE cardinality(seguidos) > 0 OR cardinality(comunes) > 0 OR cardinality(quienes) > 0 OR de_org
		ORDER BY hundido,
		         3 * cardinality(seguidos) + 2 * least(cardinality(quienes), 3) + least(cardinality(comunes), 3) + (CASE WHEN de_org THEN 2 ELSE 0 END) DESC,
		         puntuacion DESC, id
		LIMIT $3`, only, user, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Suggestion
	for rows.Next() {
		var it Suggestion
		var followed, shared, starrers []string
		var fromOrg bool
		if err := rows.Scan(&it.ID, &followed, &shared, &starrers, &fromOrg); err != nil {
			return nil, err
		}
		it.Reasons = forYouReasons(followed, shared, starrers, fromOrg)
		out = append(out, it)
	}
	return out, rows.Err()
}

// forYouReasons escribe en frases por qué sale un proyecto.
func forYouReasons(followed, shared, starrers []string, fromOrg bool) []string {
	var out []string
	if len(followed) > 0 {
		word := "Del tema "
		if len(followed) > 1 {
			word = "De los temas "
		}
		out = append(out, word+namesList(followed, "")+", que sigues")
	}
	switch {
	case len(starrers) == 1:
		out = append(out, "Lo destacó @"+starrers[0]+", a quien sigues")
	case len(starrers) > 1:
		out = append(out, "Lo destacaron "+namesList(starrers, "@")+", a quienes sigues")
	}
	if fromOrg {
		out = append(out, "De una organización que sigues")
	}
	if len(shared) > 0 {
		out = append(out, "Comparte temas con lo que destacas u observas: "+namesList(shared, ""))
	}
	return out
}

// namesList une hasta tres nombres («a, b y c») y cuenta los demás.
func namesList(names []string, prefix string) string {
	const shown = 3
	list := make([]string, 0, shown)
	for _, n := range names[:min(len(names), shown)] {
		list = append(list, prefix+n)
	}
	if rest := len(names) - shown; rest > 0 {
		return strings.Join(list, ", ") + " y " + strconv.Itoa(rest) + " más"
	}
	if len(list) == 1 {
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " y " + list[len(list)-1]
}
