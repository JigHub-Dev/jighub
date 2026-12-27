package community

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Insignias de logros sobrias (docs/diseno/COMUNIDAD.md: «reputación con datos que solo jig tiene, no vanidad»).
//
// Cada insignia es un hecho verificable calculado de lo que jig sabe (lands que siguen en el tronco, revertidos con la cuenta
// como culpable, corridas del verificador) o de lo que jighub registra (propuestas unidas, cuándo se creó la cuenta). Sin
// niveles de juego, sin puntos, sin rachas de días en la plataforma y sin ranking. No son inflables: lo que habla de aportar
// cuenta solo lands en proyectos que no son propios, y lo que habla de calidad cuenta solo lands ya cubiertos por un verde.
//
// TODA la definición está en este archivo: el nombre, la regla escrita (la que se muestra en «Qué significa cada insignia») y
// la condición. Para añadir o cambiar una se toca solo badgeDefs y su prueba.

// Umbrales de las insignias. Están aquí, junto a su regla escrita, para que cambiar uno obligue a cambiar la regla.
const (
	badgeCleanLands     = 100 // lands verificados sin ningún revertido
	badgeSustainedDays  = 30  // días de verde sostenido
	badgeSustainedLands = 5   // lands que siguen, en esos días, para decir que mantiene el proyecto
	badgeSustainedRuns  = 5   // corridas del verificador observadas en esos días
	badgeAgentsLands    = 10  // lands que siguen entre todos sus agentes
)

// Badge es una insignia ganada, lista para mostrar. Name, Detail y Rule van en español (los lee la API); la web los pinta con
// NameIn, DetailIn y RuleIn.
type Badge struct {
	Key    string
	Name   string
	Detail string    // el hecho concreto: «12 lands siguen en 3 proyectos que no son suyos»
	Since  time.Time // desde cuándo (cero si no aplica)
	Href   string    // enlace del hecho (un proyecto), vacío si no hay
	Rule   string
	detail func(context.Context) string
}

// NameIn es el nombre de la insignia en el idioma de ctx.
func (b Badge) NameIn(ctx context.Context) string {
	return BadgeRule{Key: b.Key, Name: b.Name}.NameIn(ctx)
}

// RuleIn es la regla escrita en el idioma de ctx.
func (b Badge) RuleIn(ctx context.Context) string {
	return BadgeRule{Key: b.Key, Rule: b.Rule}.RuleIn(ctx)
}

// DetailIn es el hecho concreto en el idioma de ctx.
func (b Badge) DetailIn(ctx context.Context) string {
	if b.detail == nil {
		return b.Detail
	}
	return b.detail(ctx)
}

// BadgeFacts son los hechos de los que se calculan las insignias de una cuenta. Los reúne Service.BadgeFacts; EvalBadges los
// convierte en insignias sin tocar la base de datos (así cada regla se prueba sola).
type BadgeFacts struct {
	Person       bool // persona (los agentes no responden por agentes)
	CreatedAt    time.Time
	Stats        PersonStats // sobre los proyectos que quien mira puede ver, sumando los agentes de una persona
	Others       OthersLands // lands que siguen en proyectos que no son propios
	Merged       int         // propuestas unidas
	Agents       int         // agentes de la persona con al menos un land que sigue
	AgentKept    int         // lands que siguen entre todos sus agentes
	SustainedIDs []uuid.UUID // proyectos donde mantiene un verde sostenido
}

// OthersLands son los lands que siguen en proyectos ajenos.
type OthersLands struct {
	Kept     int
	Projects int
	First    time.Time
	FirstIn  uuid.UUID // proyecto del primer land
	FirstTx  int64
}

// badgeDef es la definición de una insignia: su regla escrita y su condición.
type badgeDef struct {
	Key  string
	Name idioma.Texto
	Rule func(context.Context) string
	eval func(f BadgeFacts) (Badge, bool)
}

var badgeDefs = []badgeDef{
	{
		Key:  "aporta-a-ajenos",
		Name: textos.ComunidadDominioInsigniaAjenos,
		Rule: textos.ComunidadDominioInsigniaAjenosRegla.T,
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Others.Kept == 0 {
				return Badge{}, false
			}
			kept, projects := f.Others.Kept, f.Others.Projects
			return Badge{detail: func(ctx context.Context) string {
				return textos.ComunidadDominioInsigniaAjenosDetalle.T(ctx, textos.ComunidadDominioInsigniaLandsSiguen.T(ctx, kept), textos.ComunidadDominioInsigniaProyectos.T(ctx, projects))
			}, Since: f.Others.First}, true
		},
	},
	{
		Key:  "sin-revertidos",
		Name: textos.ComunidadDominioInsigniaSinRevertidos,
		Rule: func(ctx context.Context) string {
			return textos.ComunidadDominioInsigniaSinRevertidosRegla.T(ctx, badgeCleanLands)
		},
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Stats.Judged < badgeCleanLands || f.Stats.Reverted > 0 {
				return Badge{}, false
			}
			judged := f.Stats.Judged
			return Badge{detail: func(ctx context.Context) string {
				return textos.ComunidadDominioInsigniaSinRevertidosDetalle.T(ctx, judged)
			}}, true
		},
	},
	{
		Key:  "verde-sostenido",
		Name: textos.ComunidadDominioInsigniaVerde,
		Rule: func(ctx context.Context) string {
			return textos.ComunidadDominioInsigniaVerdeRegla.T(ctx, badgeSustainedLands, badgeSustainedDays) +
				textos.ComunidadDominioInsigniaVerdeReglaProyecto.T(ctx, badgeSustainedDays, badgeSustainedRuns)
		},
		eval: func(f BadgeFacts) (Badge, bool) {
			if len(f.SustainedIDs) == 0 {
				return Badge{}, false
			}
			n := len(f.SustainedIDs)
			return Badge{detail: func(ctx context.Context) string {
				return textos.ComunidadDominioInsigniaVerdeDetalle.T(ctx, textos.ComunidadDominioInsigniaProyectos.T(ctx, n), badgeSustainedDays)
			}}, true
		},
	},
	{
		Key:  "propuesta-unida",
		Name: textos.ComunidadDominioInsigniaPropuestas,
		Rule: textos.ComunidadDominioInsigniaPropuestasRegla.T,
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Merged == 0 {
				return Badge{}, false
			}
			n := f.Merged
			return Badge{detail: func(ctx context.Context) string { return textos.ComunidadDominioInsigniaPropuestasDetalle.T(ctx, n) }}, true
		},
	},
	{
		Key:  "responsable-de-agentes",
		Name: textos.ComunidadDominioInsigniaResponsable,
		Rule: func(ctx context.Context) string {
			return textos.ComunidadDominioInsigniaResponsableRegla.T(ctx, badgeAgentsLands)
		},
		eval: func(f BadgeFacts) (Badge, bool) {
			if !f.Person || f.AgentKept < badgeAgentsLands {
				return Badge{}, false
			}
			agents, kept := f.Agents, f.AgentKept
			return Badge{detail: func(ctx context.Context) string {
				return textos.ComunidadDominioInsigniaResponsableDetalle.T(ctx, textos.ComunidadDominioInsigniaAgentes.T(ctx, agents), textos.ComunidadDominioInsigniaLands.T(ctx, kept))
			}}, true
		},
	},
	{
		Key:  "cuenta-desde",
		Name: textos.ComunidadDominioInsigniaCuentaDesde,
		Rule: textos.ComunidadDominioInsigniaCuentaDesdeRegla.T,
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.CreatedAt.IsZero() {
				return Badge{}, false
			}
			at := f.CreatedAt
			return Badge{detail: func(ctx context.Context) string { return idioma.Dia(ctx, at.Local()) }, Since: at}, true
		},
	},
}

// BadgeRule es una insignia con su regla, para la página «qué significa cada una». Name y Rule van en español; la web los
// pinta con NameIn y RuleIn.
type BadgeRule struct {
	Key  string
	Name string
	Rule string
}

// NameIn es el nombre de la insignia en el idioma de ctx.
func (r BadgeRule) NameIn(ctx context.Context) string {
	for _, d := range badgeDefs {
		if d.Key == r.Key {
			return d.Name.T(ctx)
		}
	}
	return r.Name
}

// RuleIn es la regla escrita en el idioma de ctx.
func (r BadgeRule) RuleIn(ctx context.Context) string {
	for _, d := range badgeDefs {
		if d.Key == r.Key {
			return d.Rule(ctx)
		}
	}
	return r.Rule
}

// BadgeRules lista todas las insignias con su regla escrita, en el orden en que se muestran.
func BadgeRules() []BadgeRule {
	out := make([]BadgeRule, len(badgeDefs))
	for i, d := range badgeDefs {
		out[i] = BadgeRule{Key: d.Key, Name: d.Name.En(idioma.ES), Rule: d.Rule(enEspanol)}
	}
	return out
}

// EvalBadges convierte los hechos en las insignias que la cuenta tiene. No toca la base de datos.
func EvalBadges(f BadgeFacts) []Badge {
	var out []Badge
	for _, d := range badgeDefs {
		if b, ok := d.eval(f); ok {
			b.Key, b.Name, b.Rule, b.Detail = d.Key, d.Name.En(idioma.ES), d.Rule(enEspanol), b.detail(enEspanol)
			out = append(out, b)
		}
	}
	return out
}

// BadgeScope dice de quién se calculan las insignias y qué puede ver quien mira.
type BadgeScope struct {
	Who      store.User
	Family   []store.User // la cuenta y, si es persona, sus agentes (como en las cifras del perfil)
	Visible  []uuid.UUID  // proyectos que quien mira puede ver
	Own      []uuid.UUID  // proyectos propios (de organizaciones en las que la cuenta es dueña): no cuentan como aporte
	AsPerson bool
	Stats    *PersonStats // las cifras de Family sobre Visible, si quien llama ya las contó
	// Handles son los JigNames de Family, si quien llama ya los leyó; nil: se leen aquí.
	Handles []string
}

// Badges reúne los hechos de una cuenta y devuelve sus insignias.
func (s *Service) Badges(ctx context.Context, sc BadgeScope) ([]Badge, error) {
	f, err := s.BadgeFacts(ctx, sc)
	if err != nil {
		return nil, err
	}
	return EvalBadges(f), nil
}

// BadgeFacts reúne los hechos de los que salen las insignias.
func (s *Service) BadgeFacts(ctx context.Context, sc BadgeScope) (BadgeFacts, error) {
	f := BadgeFacts{Person: sc.AsPerson, CreatedAt: sc.Who.CreatedAt.Time}
	handles := sc.Handles
	if handles == nil {
		handles = s.JigNames(ctx, sc.Family)
	}
	own := map[uuid.UUID]bool{}
	for _, id := range sc.Own {
		own[id] = true
	}
	var others []uuid.UUID
	for _, id := range sc.Visible {
		if !own[id] {
			others = append(others, id)
		}
	}
	reads := []func(context.Context) error{
		func(ctx context.Context) (err error) { f.Others, err = s.othersLands(ctx, handles, others); return },
		func(ctx context.Context) (err error) {
			f.SustainedIDs, err = s.sustainedGreen(ctx, handles, sc.Visible)
			return
		},
	}
	if sc.Stats != nil {
		f.Stats = *sc.Stats
	} else {
		reads = append(reads, func(ctx context.Context) (err error) { f.Stats, err = s.Stats(ctx, handles, sc.Visible); return })
	}
	if sc.AsPerson {
		// Solo las de proyectos que quien mira puede ver.
		reads = append(reads, func(ctx context.Context) error {
			return db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT count(*) FROM reputation_marks WHERE user_id = $1 AND kind = 'propuesta-unida' AND project_id = ANY($2)`,
				sc.Who.ID, sc.Visible).Scan(&f.Merged)
		})
		if len(sc.Family) > 1 {
			var agentHandles []string
			for _, a := range sc.Family[1:] {
				agentHandles = append(agentHandles, strings.ToLower(a.Handle))
			}
			reads = append(reads, func(ctx context.Context) (err error) {
				f.Agents, f.AgentKept, err = s.agentLands(ctx, agentHandles, sc.Visible)
				return
			})
		}
	}
	err := db.Juntas(ctx, reads...)
	return f, err
}

// othersLands cuenta los lands que siguen en los proyectos dados y cuál fue el primero.
func (s *Service) othersLands(ctx context.Context, handles []string, projects []uuid.UUID) (OthersLands, error) {
	var o OthersLands
	if len(handles) == 0 || len(projects) == 0 {
		return o, nil
	}
	var first *time.Time
	var in *uuid.UUID
	var tx *int64
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `
		WITH mine AS (`+landsOf+`)
		SELECT count(*), count(DISTINCT project_id),
		       min(landed_at), (array_agg(project_id ORDER BY landed_at, tx))[1], (array_agg(tx ORDER BY landed_at, tx))[1]
		FROM mine WHERE NOT rv`, handles, projects).Scan(&o.Kept, &o.Projects, &first, &in, &tx)
	if err != nil {
		return o, err
	}
	if first != nil {
		o.First = *first
	}
	if in != nil {
		o.FirstIn = *in
	}
	if tx != nil {
		o.FirstTx = *tx
	}
	return o, nil
}

// agentLands cuenta, entre los agentes dados, cuántos tienen lands que siguen y cuántos lands suman.
func (s *Service) agentLands(ctx context.Context, agents []string, projects []uuid.UUID) (n, kept int, err error) {
	if len(agents) == 0 || len(projects) == 0 {
		return 0, 0, nil
	}
	err = db.Joined{Pool: s.pool}.QueryRow(ctx, `
		WITH mine AS (
		    SELECT cu.handle AS a,
		           EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
		    FROM trunk_index t
		    JOIN change_authors ca ON ca.project_id = t.project_id AND ca.tx = t.tx
		    JOIN users cu ON cu.id = ca.author_id
		    WHERE t.kind = 'land' AND t.project_id = ANY($2) AND cu.handle = ANY($1)
		)
		SELECT count(DISTINCT a), count(*) FROM mine WHERE NOT rv`, agents, projects).Scan(&n, &kept)
	return n, kept, err
}

// sustainedGreen lista los proyectos donde la cuenta tiene lands recientes y el verificador lleva más de 30 días observándose
// sin una sola corrida en rojo en ese tiempo (ver la regla de «verde-sostenido»).
func (s *Service) sustainedGreen(ctx context.Context, handles []string, projects []uuid.UUID) ([]uuid.UUID, error) {
	if len(handles) == 0 || len(projects) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		WITH mine AS (`+landsOf+`  AND t.landed_at > now() - make_interval(days => $3))
		SELECT m.project_id FROM mine m
		WHERE NOT m.rv
		GROUP BY m.project_id
		HAVING count(*) >= $4
		   AND (SELECT min(run_ms) FROM verify_runs v WHERE v.project_id = m.project_id) < (extract(epoch FROM now() - make_interval(days => $3)) * 1000)::bigint
		   AND (SELECT count(*) FROM verify_runs v WHERE v.project_id = m.project_id AND v.run_ms >= (extract(epoch FROM now() - make_interval(days => $3)) * 1000)::bigint) >= $5
		   AND NOT EXISTS (SELECT 1 FROM verify_runs v WHERE v.project_id = m.project_id AND NOT v.ok AND v.run_ms >= (extract(epoch FROM now() - make_interval(days => $3)) * 1000)::bigint)
		   AND (SELECT max(run_ms) FROM verify_runs v WHERE v.project_id = m.project_id) > (extract(epoch FROM now() - interval '3 days') * 1000)::bigint
		ORDER BY m.project_id`, handles, projects, badgeSustainedDays, badgeSustainedLands, badgeSustainedRuns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
