package community

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/fecha"
	"jighub/internal/store"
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

// Badge es una insignia ganada, lista para mostrar.
type Badge struct {
	Key    string
	Name   string
	Detail string    // el hecho concreto: «12 lands siguen en 3 proyectos que no son suyos»
	Since  time.Time // desde cuándo (cero si no aplica)
	Href   string    // enlace del hecho (un proyecto), vacío si no hay
	Rule   string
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
	Name string
	Rule string
	eval func(f BadgeFacts) (Badge, bool)
}

var badgeDefs = []badgeDef{
	{
		Key:  "aporta-a-ajenos",
		Name: "Aporta a proyectos ajenos",
		Rule: "Tiene al menos un land que sigue en el tronco de un proyecto de una organización en la que no es dueña. Cuenta lands que siguen (no los revertidos), de la cuenta y, en una persona, de sus agentes. Lo propio no cuenta.",
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Others.Kept == 0 {
				return Badge{}, false
			}
			return Badge{Detail: fmt.Sprintf("%s en %s que no son suyos", plural(f.Others.Kept, "land sigue", "lands siguen"), plural(f.Others.Projects, "proyecto", "proyectos")), Since: f.Others.First}, true
		},
	},
	{
		Key:  "sin-revertidos",
		Name: "Sin revertidos",
		Rule: fmt.Sprintf("Tiene al menos %d lands ya cubiertos por un verde y ninguno revertido con la cuenta como culpable (en ningún proyecto que se pueda ver). Los lands posteriores al último verde no cuentan.", badgeCleanLands),
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Stats.Judged < badgeCleanLands || f.Stats.Reverted > 0 {
				return Badge{}, false
			}
			return Badge{Detail: fmt.Sprintf("0 revertidos en %d lands verificados", f.Stats.Judged)}, true
		},
	},
	{
		Key:  "verde-sostenido",
		Name: "Verde sostenido",
		Rule: fmt.Sprintf("Tiene al menos %d lands que siguen en los últimos %d días en un proyecto cuyo verificador lleva observándose más de %d días, con al menos %d corridas en ese tiempo, ninguna en rojo y la última de hace menos de 3 días.", badgeSustainedLands, badgeSustainedDays, badgeSustainedDays, badgeSustainedRuns),
		eval: func(f BadgeFacts) (Badge, bool) {
			if len(f.SustainedIDs) == 0 {
				return Badge{}, false
			}
			return Badge{Detail: fmt.Sprintf("%s con %d días en verde", plural(len(f.SustainedIDs), "proyecto", "proyectos"), badgeSustainedDays)}, true
		},
	},
	{
		Key:  "propuesta-unida",
		Name: "Propuestas unidas",
		Rule: "Tiene propuestas suyas que ya se unieron al tronco de un proyecto. Es el registro de jighub al unirlas; una propuesta cerrada o abierta no cuenta.",
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.Merged == 0 {
				return Badge{}, false
			}
			return Badge{Detail: plural(f.Merged, "propuesta unida", "propuestas unidas")}, true
		},
	},
	{
		Key:  "responsable-de-agentes",
		Name: "Responde por agentes",
		Rule: fmt.Sprintf("Es una persona que responde por agentes cuyos lands que siguen en el tronco suman al menos %d. Se cuentan los lands de los agentes de los que la persona responde.", badgeAgentsLands),
		eval: func(f BadgeFacts) (Badge, bool) {
			if !f.Person || f.AgentKept < badgeAgentsLands {
				return Badge{}, false
			}
			return Badge{Detail: fmt.Sprintf("%s con %s que siguen", plural(f.Agents, "agente", "agentes"), plural(f.AgentKept, "land", "lands"))}, true
		},
	},
	{
		Key:  "cuenta-desde",
		Name: "Cuenta desde",
		Rule: "El día en que se creó la cuenta en esta instalación. Es un dato, no un mérito: aparece siempre.",
		eval: func(f BadgeFacts) (Badge, bool) {
			if f.CreatedAt.IsZero() {
				return Badge{}, false
			}
			return Badge{Detail: fecha.Dia(f.CreatedAt.Local()), Since: f.CreatedAt}, true
		},
	},
}

// BadgeRule es una insignia con su regla, para la página «qué significa cada una».
type BadgeRule struct {
	Key  string
	Name string
	Rule string
}

// BadgeRules lista todas las insignias con su regla escrita, en el orden en que se muestran.
func BadgeRules() []BadgeRule {
	out := make([]BadgeRule, len(badgeDefs))
	for i, d := range badgeDefs {
		out[i] = BadgeRule{Key: d.Key, Name: d.Name, Rule: d.Rule}
	}
	return out
}

// EvalBadges convierte los hechos en las insignias que la cuenta tiene. No toca la base de datos.
func EvalBadges(f BadgeFacts) []Badge {
	var out []Badge
	for _, d := range badgeDefs {
		if b, ok := d.eval(f); ok {
			b.Key, b.Name, b.Rule = d.Key, d.Name, d.Rule
			out = append(out, b)
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// BadgeScope dice de quién se calculan las insignias y qué puede ver quien mira.
type BadgeScope struct {
	Who      store.User
	Family   []store.User // la cuenta y, si es persona, sus agentes (como en las cifras del perfil)
	Visible  []uuid.UUID  // proyectos que quien mira puede ver
	Own      []uuid.UUID  // proyectos propios (de organizaciones en las que la cuenta es dueña): no cuentan como aporte
	AsPerson bool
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
	handles := s.JigNames(ctx, sc.Family)
	var err error
	if f.Stats, err = s.Stats(ctx, handles, sc.Visible); err != nil {
		return f, err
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
	if f.Others, err = s.othersLands(ctx, handles, others); err != nil {
		return f, err
	}
	if sc.AsPerson {
		// Solo las de proyectos que quien mira puede ver.
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM reputation_marks WHERE user_id = $1 AND kind = 'propuesta-unida' AND project_id = ANY($2)`,
			sc.Who.ID, sc.Visible).Scan(&f.Merged); err != nil {
			return f, err
		}
		if len(sc.Family) > 1 {
			var agentHandles []string
			for _, a := range sc.Family[1:] {
				agentHandles = append(agentHandles, strings.ToLower(a.Handle))
			}
			if f.Agents, f.AgentKept, err = s.agentLands(ctx, agentHandles, sc.Visible); err != nil {
				return f, err
			}
		}
	}
	f.SustainedIDs, err = s.sustainedGreen(ctx, handles, sc.Visible)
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
	err := s.pool.QueryRow(ctx, `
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
	err = s.pool.QueryRow(ctx, `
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
	rows, err := s.pool.Query(ctx, `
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
