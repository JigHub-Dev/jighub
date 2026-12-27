package community

// «Esta semana» (docs/diseno/QUE-SE-MUEVE.md): proyectos donde en los últimos 7 días entró algo que sigue en el tronco y que un
// verde ya cubre. El orden lo dan las personas distintas que hay detrás, nunca cuántos cambios o comentarios hubo: un agente
// cuenta como quien responde por él, así que diez agentes de una persona son una persona.

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/rls"
)

// SortWeek es el orden «Esta semana». A diferencia de los demás también filtra: sin nada verificado en la semana no se sale.
const SortWeek = "semana"

// WeekDays es la ventana de «Esta semana».
const WeekDays = 7

// Week es por qué un proyecto sale esta semana. Cuenta solo lo que sigue en el tronco y ya está en verde.
type Week struct {
	People   int  `json:"people"`   // personas distintas detrás: quienes lo escribieron (o responden por el agente) y quienes lo revisaron
	Reviewed bool `json:"reviewed"` // una persona que no lo escribió revisó alguno de esos cambios
	Clean    bool `json:"clean"`    // no se revirtió nada de lo que entró en la semana
}

// Before dice si a va antes que b.
func (a Week) Before(b Week) bool {
	if a.People != b.People {
		return a.People > b.People
	}
	if a.Reviewed != b.Reviewed {
		return a.Reviewed
	}
	return a.Clean && !b.Clean
}

// El autor de cada cambio sale de change_authors (con prueba), no del nombre que declara jig: inventar nombres no suma gente.
const weekSQL = `
WITH vivos AS (
	SELECT t.project_id, t.tx,
	       EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS revertido,
	       coalesce(t.tx <= v.tip, false) AS verde
	FROM trunk_index t
	LEFT JOIN (SELECT project_id, max(tip) AS tip FROM verify_runs WHERE ok AND project_id = ANY($1) GROUP BY project_id) v
	     ON v.project_id = t.project_id
	WHERE t.project_id = ANY($1) AND t.kind = 'land' AND t.landed_at > $2
), buenos AS (
	SELECT project_id, tx FROM vivos WHERE verde AND NOT revertido
), autores AS (
	SELECT b.project_id, b.tx, coalesce(u.responsible_user_id, u.responsible_org_id, u.id) AS quien
	FROM buenos b
	JOIN change_authors ca ON ca.project_id = b.project_id AND ca.tx = b.tx
	JOIN users u ON u.id = ca.author_id AND u.disabled_at IS NULL
), revisores AS (
	SELECT b.project_id, b.tx, u.id AS quien
	FROM buenos b
	JOIN land_reviews lr ON lr.project_id = b.project_id AND lr.tx = b.tx AND lr.state = 'ok' AND lr.reviewer_kind = 'user' AND lr.withdrawn_at IS NULL
	JOIN users u ON u.id = lr.reviewer_id AND u.disabled_at IS NULL
), ajenos AS (
	SELECT DISTINCT r.project_id FROM revisores r
	WHERE NOT EXISTS (SELECT 1 FROM autores a WHERE a.project_id = r.project_id AND a.tx = r.tx AND a.quien = r.quien)
), gente AS (
	SELECT project_id, count(*) AS n
	FROM (SELECT project_id, quien FROM autores UNION SELECT project_id, quien FROM revisores) g
	GROUP BY project_id
)
SELECT b.project_id, coalesce(g.n, 0)::int, a.project_id IS NOT NULL,
       NOT EXISTS (SELECT 1 FROM vivos x WHERE x.project_id = b.project_id AND x.revertido)
FROM (SELECT DISTINCT project_id FROM buenos) b
LEFT JOIN gente g ON g.project_id = b.project_id
LEFT JOIN ajenos a ON a.project_id = b.project_id`

// WeekOf da lo de la semana de esos proyectos; los que no tienen nada verificado no están en el mapa. Quien llama ya decidió
// que se pueden enseñar: aquí no se mira la visibilidad.
func (s *Service) WeekOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Week, error) {
	return s.behind(ctx, ids, time.Now().AddDate(0, 0, -WeekDays))
}

// behind es WeekOf desde otra fecha: «En movimiento» cuenta así la gente de sus 14 días.
func (s *Service) behind(ctx context.Context, ids []uuid.UUID, since time.Time) (map[uuid.UUID]Week, error) {
	out := map[uuid.UUID]Week{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(rls.Maintenance(ctx, "gente detrás de lo verificado: cifras de proyectos que quien mira ya puede ver"), weekSQL, // idioma: no
		ids, since)
	if err != nil {
		return nil, err
	}
	var (
		id uuid.UUID
		w  Week
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &w.People, &w.Reviewed, &w.Clean}, func() error {
		out[id] = w
		return nil
	})
	return out, err
}

// byWeek deja de ids solo los que tienen algo verificado esta semana, en su orden. ids llega ya en el orden de desempate.
func (s *Service) byWeek(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, map[uuid.UUID]Week, error) {
	week, err := s.WeekOf(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	var out []uuid.UUID
	for _, id := range ids {
		if _, ok := week[id]; ok {
			out = append(out, id)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return week[out[i]].Before(week[out[j]]) })
	return out, week, nil
}

// weekRefs es byWeek sobre las referencias de Explorar.
func (s *Service) weekRefs(ctx context.Context, refs []ExploreRef) ([]ExploreRef, error) {
	ids := make([]uuid.UUID, len(refs))
	byID := make(map[uuid.UUID]ExploreRef, len(refs))
	for i, r := range refs {
		ids[i], byID[r.ID] = r.ID, r
	}
	kept, _, err := s.byWeek(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ExploreRef, len(kept))
	for i, id := range kept {
		out[i] = byID[id]
	}
	return out, nil
}
