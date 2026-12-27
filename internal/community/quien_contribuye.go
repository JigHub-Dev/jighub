package community

// Quién contribuye a un proyecto: personas y agentes, con quién responde por cada agente.
// Además de lo que se ve en el proyecto, sale la ayuda que quien mantiene anotó a mano (reconocidas.go).
// No se cuenta cuánto hizo nadie ni se ordena por eso: van por orden alfabético y de cada uno solo se dice en qué ayudó. Lo que
// se descartó (revertido, oculto, duplicado, «no se hará») no hace aparecer a nadie.

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

const (
	// MaxContributors son las cuentas que se listan como mucho.
	MaxContributors = 500
	// maxContributorLands son los cambios del tronco que se miran, los más nuevos. Con más historia que esta no se sabe quién
	// es nuevo, y no se dice de nadie.
	maxContributorLands = 50000
)

// Lo que una cuenta hizo en el proyecto, en el orden en que se enseña.
const (
	DidChanges     = "cambios"
	DidReviews     = "revisiones"
	DidIssues      = "issues"
	DidDiscussions = "discusiones"
	DidAnswers     = "respuestas"
)

var didOrder = []string{DidChanges, DidReviews, DidIssues, DidDiscussions, DidAnswers}

// Contributor es una cuenta que ayudó en el proyecto.
type Contributor struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"`
	Kind        string `json:"kind"`                     // user | agent
	Model       string `json:"declared_model,omitempty"` // declarado por su responsable, sin comprobar
	// Responsible es quién responde por un agente. Falta si es una persona que no publica su perfil o una organización
	// privada: entonces ResponsibleHidden.
	Responsible       string   `json:"responsible,omitempty"`
	ResponsibleKind   string   `json:"responsible_kind,omitempty"` // user | org
	ResponsibleHidden bool     `json:"responsible_hidden,omitempty"`
	Does              []string `json:"does"`
	Recognized        []string `json:"recognized,omitempty"` // ayuda sin commits que anotó quien mantiene (reconocidas.go)
	New               bool     `json:"new,omitempty"`        // su primera ayuda en este proyecto cae dentro del periodo
	Profile           bool     `json:"has_profile"`          // quien pregunta puede abrir su perfil
}

// Contributors es quién ayudó en un periodo.
type Contributors struct {
	People []Contributor `json:"people"`
	Agents []Contributor `json:"agents"`
	// Unnamed son las cuentas que no publican su perfil: se cuentan, no se nombran.
	Unnamed int `json:"unnamed"`
	// Unlinked dice que hay cambios sin cuenta vinculada (solo se dice a los miembros).
	Unlinked  bool `json:"unlinked_changes,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
}

// ContributorDays ajusta los días que se piden: 0 es desde siempre; sin decir nada o fuera de rango, 90.
func ContributorDays(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 || n > 3650 {
		return 90
	}
	return n
}

// ContributorWindow es el periodo de los últimos days días (0: desde siempre). El final va un poco por delante: el reloj de jig
// puede no ser el de jighub.
func ContributorWindow(days int, now time.Time) (from, to time.Time) {
	if days > 0 {
		from = now.AddDate(0, 0, -days)
	}
	return from, now.Add(time.Hour)
}

// Newcomers son los que ayudan por primera vez, personas y agentes, en orden.
func (c Contributors) Newcomers() []Contributor {
	var out []Contributor
	for _, list := range [][]Contributor{c.People, c.Agents} {
		for _, x := range list {
			if x.New {
				out = append(out, x)
			}
		}
	}
	return out
}

// $1 proyecto, $2 y $3 el periodo, $4 issues encendidos, $5 discusiones encendidas, $6 organización, $7 raíz de quien mira,
// $8 tope de cuentas, $9 tope de cambios. Quien está bloqueado (en el proyecto o en la organización) o tiene un bloqueo con
// quien mira no sale.
const contributorsSQL = `
WITH hechos AS (
	SELECT ca.author_id AS quien, 'cambios'::text AS clase, t.landed_at AS cuando
	FROM (SELECT project_id, tx, landed_at FROM trunk_index WHERE project_id = $1 AND kind = 'land' ORDER BY tx DESC LIMIT $9) t
	JOIN change_authors ca ON ca.project_id = t.project_id AND ca.tx = t.tx
	WHERE NOT EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx)
	UNION ALL
	SELECT reviewer_id, 'revisiones', created_at FROM land_reviews WHERE project_id = $1
	UNION ALL
	SELECT reviewer_id, 'revisiones', created_at FROM proposal_verdicts WHERE project_id = $1
	UNION ALL
	SELECT i.author_id, 'issues', i.created_at FROM issues i
	WHERE i.project_id = $1 AND $4 AND i.imported_at IS NULL AND (i.state = 'open' OR i.close_reason = 'resolved')
	  AND NOT EXISTS (SELECT 1 FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
	                  WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = i.number::text AND c.role = 'description')
	UNION ALL
	SELECT author_id, 'discusiones', created_at FROM discussions WHERE project_id = $1 AND $5 AND NOT hidden
	UNION ALL
	SELECT c.author_id, 'respuestas', c.created_at FROM discussions d JOIN conv_comments c ON c.id = d.answer_comment_id
	WHERE d.project_id = $1 AND $5 AND NOT d.hidden AND c.deleted_at IS NULL AND c.pending_by IS NULL
	  AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
	UNION ALL
	SELECT user_id, 'mano:' || kind, created_at FROM help_credits WHERE project_id = $1 AND declined_at IS NULL
)
SELECT h.quien, min(h.cuando), array_agg(DISTINCT h.clase) FILTER (WHERE h.cuando >= $2 AND h.cuando < $3)
FROM hechos h
JOIN users u ON u.id = h.quien AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
CROSS JOIN LATERAL (SELECT CASE WHEN u.kind = 'agent' AND u.responsible_user_id IS NOT NULL THEN u.responsible_user_id ELSE u.id END AS id) raiz
WHERE NOT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = $1 AND b.user_id IN (u.id, raiz.id) AND (b.expires_at IS NULL OR b.expires_at > now()))
  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = $6 AND b.user_id IN (u.id, raiz.id))
  AND NOT EXISTS (SELECT 1 FROM user_blocks b WHERE (b.blocker_id = $7 AND b.blocked_id = raiz.id) OR (b.blocker_id = raiz.id AND b.blocked_id = $7))
GROUP BY h.quien, u.handle
HAVING bool_or(h.cuando >= $2 AND h.cuando < $3)
ORDER BY lower(u.handle)
LIMIT $8`

// accountsByID son las cuentas de ids, en una sola lectura.
func (s *Service) accountsByID(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]store.User, error) {
	out := make(map[uuid.UUID]store.User, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	users, err := s.q.UsersByIDs(ctx, ids)
	for _, u := range users {
		out[u.ID] = u
	}
	return out, err
}

// Contributors dice quién ayudó en p entre from (incluido; cero: desde siempre, y entonces nadie es «nuevo») y to (excluido).
// Quien llama ya comprobó que actor puede leer p.
func (s *Service) Contributors(ctx context.Context, actor authz.Actor, p store.Project, from, to time.Time) (Contributors, error) {
	out := Contributors{People: []Contributor{}, Agents: []Contributor{}}
	member := s.authorizer().Member(ctx, actor, authz.ProjectRes(p))
	root := uuid.Nil
	if !actor.IsAnonymous() {
		u, err := s.q.GetUser(ctx, actor.ID)
		if err != nil {
			return out, err
		}
		root = Root(u)
	}

	var older bool // hay más historia de la que se mira
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM trunk_index WHERE project_id = $1 AND kind = 'land' ORDER BY tx DESC OFFSET $2)`,
		p.ID, maxContributorLands).Scan(&older); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, contributorsSQL, p.ID, from, to, !secciones.Off(p, secciones.Issues), !secciones.Off(p, secciones.Discussions),
		p.OrgID, root, MaxContributors+1, maxContributorLands)
	if err != nil {
		return out, err
	}
	type found struct {
		id    uuid.UUID
		first time.Time
		did   []string
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (found, error) {
		var f found
		err := row.Scan(&f.id, &f.first, &f.did)
		return f, err
	})
	if err != nil {
		return out, err
	}
	if len(list) > MaxContributors {
		list, out.Truncated = list[:MaxContributors], true
	}

	// Las cuentas y quienes responden por los agentes, en dos lecturas para toda la lista.
	ids := make([]uuid.UUID, len(list))
	for i, f := range list {
		ids[i] = f.id
	}
	people, err := s.accountsByID(ctx, ids)
	if err != nil {
		return out, err
	}
	ids = ids[:0]
	for _, f := range list {
		if who := people[f.id]; who.Kind == "agent" && who.ResponsibleUserID != nil {
			if _, ok := people[*who.ResponsibleUserID]; !ok {
				ids = append(ids, *who.ResponsibleUserID)
			}
		}
	}
	responsibles, err := s.accountsByID(ctx, ids)
	if err != nil {
		return out, err
	}
	maps.Copy(people, responsibles)

	shown := map[uuid.UUID]bool{} // organizaciones que quien mira ve
	slugs := map[uuid.UUID]string{}
	for _, f := range list {
		who, found := people[f.id]
		if !found {
			return out, pgx.ErrNoRows
		}
		profile := s.CanSeeProfile(ctx, actor, who)
		// Los miembros ven a los agentes del proyecto aunque no tengan perfil público (como en el enjambre); un perfil de
		// persona oculto no se nombra a nadie más que a ella.
		if !profile && !(member && who.Kind == "agent") {
			out.Unnamed++
			continue
		}
		c := Contributor{Handle: who.Handle, DisplayName: who.DisplayName, Kind: who.Kind, Profile: profile,
			New: !from.IsZero() && !older && !f.first.Before(from), Does: []string{}}
		for _, k := range CreditKinds {
			if slices.Contains(f.did, creditPrefix+k) {
				c.Recognized = append(c.Recognized, k)
			}
		}
		for _, k := range didOrder {
			for _, d := range f.did {
				if d == k {
					c.Does = append(c.Does, k)
				}
			}
		}
		if who.Kind != "agent" {
			out.People = append(out.People, c)
			continue
		}
		c.Model = who.DeclaredModel
		switch {
		case who.ResponsibleUserID != nil:
			r, ok := people[*who.ResponsibleUserID]
			if !ok {
				return out, pgx.ErrNoRows
			}
			if s.CanSeeProfile(ctx, actor, r) {
				c.Responsible, c.ResponsibleKind = r.Handle, "user"
			} else {
				c.ResponsibleKind, c.ResponsibleHidden = "user", true
			}
		case who.ResponsibleOrgID != nil:
			id := *who.ResponsibleOrgID
			see, ok := shown[id]
			if !ok {
				if see, err = s.OrgShown(ctx, actor, id); err != nil {
					return out, err
				}
				shown[id] = see
			}
			c.ResponsibleKind, c.ResponsibleHidden = "org", !see
			if see {
				slug, ok := slugs[id]
				if !ok {
					org, err := s.q.GetOrg(ctx, id)
					if err != nil {
						return out, err
					}
					slug, slugs[id] = org.Slug, org.Slug
				}
				c.Responsible = slug
			}
		}
		out.Agents = append(out.Agents, c)
	}

	if member {
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM trunk_index t WHERE t.project_id = $1 AND t.kind = 'land'
			AND t.landed_at >= $2 AND t.landed_at < $3
			AND NOT EXISTS (SELECT 1 FROM change_authors ca WHERE ca.project_id = t.project_id AND ca.tx = t.tx))`,
			p.ID, from, to).Scan(&out.Unlinked); err != nil {
			return out, err
		}
	}
	return out, nil
}
