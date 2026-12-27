package proposals

// Dependencias entre propuestas («depende de #N») sin ser cadena: esta no está hecha sobre la otra, solo no entra antes que ella.
// Se miran al unir (depsMet, dentro de mergeable: el mismo sitio para «Unir», «Unir cuando pase», la web, la API, MCP, `jh` y lo
// que aprueba una zona) y en la lista de lo que falta (falta.go). Son del mismo proyecto y van en proposals.depends_on.
// Una que entró y hoy está revertida no cuenta como dentro (markReverted).

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxDependencies es de cuántas puede depender una propuesta (el mismo tope que la columna).
const MaxDependencies = 10

const (
	eventDependsOn  = "proposal_depends_on"  // {on}
	eventDependsOff = "proposal_depends_off" // {on}
)

// StateReverted es el State de una dependencia que entró y hoy está revertida. Solo lo tiene Dependency: la propuesta sigue unida.
const StateReverted = "reverted"

// Dependency es la propuesta de la otra punta. State es como Proposal.Visible, o StateReverted.
type Dependency struct {
	Number int
	Title  string
	State  string
	// Protected: la puso quien puede unir, o no consta quién: solo la quita quien puede unir. Agent: la cuenta de agente que la
	// puso, la única de agente que la quita; uuid.Nil si la puso (o la repitió) una persona u otro agente, o no consta.
	Protected bool
	Agent     uuid.UUID
	// Para saber si lo que entró sigue dentro: su proyecto, el tronco al que entró y su @N allí.
	project  uuid.UUID
	trunk    string
	mergedTx uint64
}

// RemovableBy dice si una persona, pudiendo unir (canLand) o no, puede quitarla: es lo que la web mira para ofrecer «Quitar».
func (d Dependency) RemovableBy(canLand bool) bool {
	return removalStop(0, d, canLand, uuid.Nil) == nil
}

// removalStop es la única regla de quién quita una dependencia, entre quienes pueden tocarlas (mayDepend): quitarla afloja una
// protección. La aplica RemoveDependency, por donde pasan la web, la API, MCP y `jh`. agent es la cuenta del agente que pide
// quitarla (uuid.Nil: una persona).
func removalStop(number int, d Dependency, canLand bool, agent uuid.UUID) error {
	switch {
	case agent != uuid.Nil && d.Agent != agent:
		return forbidSaid(func(c context.Context) string { return textos.RevisionCompararPropDepNoTuya.T(c, number, d.Number) })
	case d.Protected && !canLand:
		return forbidSaid(func(c context.Context) string { return textos.RevisionCompararPropDepDeQuienUne.T(c, number, d.Number) })
	}
	return nil
}

func forbid(format string, a ...any) error {
	return &Error{Msg: fmt.Sprintf(format, a...), Forbidden: true}
}

// forbidSaid es forbid con el texto en el idioma de quien lo lee.
func forbidSaid(say func(context.Context) string) error {
	e := decir(say)
	e.Forbidden = true
	return e
}

// Dependencies es lo que ve una propuesta: DependsOn, las que tienen que entrar antes (también las que ya entraron); Blocks, las
// abiertas que la esperan.
type Dependencies struct {
	DependsOn []Dependency
	Blocks    []Dependency
}

// Unmet son las de DependsOn que no están dentro: no entraron, o entraron y se revirtieron.
func (d Dependencies) Unmet() []Dependency {
	var out []Dependency
	for _, x := range d.DependsOn {
		if x.State != StateMerged {
			out = append(out, x)
		}
	}
	return out
}

const (
	dependsOnQuery = `SELECT d.number, d.title, d.state, d.draft,
	NOT (d.number = ANY(p.depends_free)), (p.depends_agent_by->>d.number::text)::uuid, d.project_id, d.trunk, d.merged_tx FROM proposals p
JOIN proposals d ON d.project_id = p.project_id AND d.number = ANY(p.depends_on)
WHERE p.id = $1 ORDER BY d.number`
	blocksQuery = `SELECT d.number, d.title, d.state, d.draft, false, NULL::uuid, d.project_id, d.trunk, d.merged_tx FROM proposals p
JOIN proposals d ON d.project_id = p.project_id AND p.number = ANY(d.depends_on)
WHERE p.id = $1 AND d.state = 'open' ORDER BY d.number LIMIT 100`
	// Desde $2, siguiendo «depende de» y «va encima de», ¿se llega a $3? Lo que ya entró no espera a nadie.
	dependsCycleQuery = `WITH RECURSIVE reach(number) AS (
	SELECT $2::int
	UNION
	SELECT e.n FROM reach r
	JOIN proposals p ON p.project_id = $1 AND p.number = r.number AND p.state <> 'merged'
	CROSS JOIN LATERAL unnest(array_append(p.depends_on, p.below_number)) AS e(n)
	WHERE e.n IS NOT NULL
)
SELECT EXISTS (SELECT 1 FROM reach WHERE number = $3::int)`
)

func (s *Service) depRows(ctx context.Context, query string, id uuid.UUID) ([]Dependency, error) {
	rows, err := s.pool.Query(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dependency{}
	for rows.Next() {
		var number int32
		var title, state string
		var draft, protected bool
		var agent *uuid.UUID
		var project uuid.UUID
		var trunk string
		var mergedTx *int64
		if err := rows.Scan(&number, &title, &state, &draft, &protected, &agent, &project, &trunk, &mergedTx); err != nil {
			return nil, err
		}
		d := Dependency{Number: int(number), Title: title, State: state, Protected: protected,
			project: project, trunk: cmp.Or(trunk, trunks.Principal)}
		if agent != nil {
			d.Agent = *agent
		}
		if mergedTx != nil {
			d.mergedTx = uint64(*mergedTx)
		}
		if state == StateOpen && draft {
			d.State = StateDraft
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// revertLog es lo que hace falta de jig para saber lo revertido, también lo que revirtió el verificador.
type revertLog interface {
	LogQuery(ctx context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error)
}

// noRevertLog deja solo lo que sabe el índice.
type noRevertLog struct{}

func (noRevertLog) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	return jigd.LogPage{}, nil
}

func (s *Service) jigReverts() revertLog {
	if lq, ok := s.jig.(revertLog); ok { // *jigd.Client siempre lo cumple
		return lq
	}
	return noRevertLog{}
}

// markReverted pasa a StateReverted lo que entró y hoy está revertido. Es la misma cuenta que «dónde está» (trunks.Chain sobre
// trunks.ProjectReverts: el log de jig y las «Deshacer #N» unidas), así que revertir la reversión lo vuelve a contar.
func (s *Service) markReverted(ctx context.Context, list []Dependency, lq revertLog) error {
	var p store.Project
	chains := map[string]*trunks.Chain{}
	for i, d := range list {
		if d.State != StateMerged || d.mergedTx == 0 {
			continue
		}
		if p.ID == uuid.Nil {
			var err error
			if p, err = s.q.GetProjectByID(ctx, d.project); err != nil {
				return err
			}
		}
		chain := chains[d.trunk]
		if chain == nil {
			all, trunk := trunks.ProjectReverts(lq, s.q, p), d.trunk
			// Chain pregunta por un @N de principal: aquí es el del tronco al que entró, con las reversiones de ese tronco.
			chain = trunks.NewChain(nil, func(ctx context.Context, _ string) (map[uint64][]uint64, error) { return all(ctx, trunk) })
			chains[d.trunk] = chain
		}
		in, err := chain.In(ctx, trunks.Principal, d.mergedTx)
		if err != nil {
			return err
		}
		if !in.Has() {
			list[i].State = StateReverted
		}
	}
	return nil
}

// dependsOn es de qué depende la propuesta, sabiendo lo revertido; si no se puede saber, es un error.
func (s *Service) dependsOn(ctx context.Context, id uuid.UUID) ([]Dependency, error) {
	list, err := s.depRows(ctx, dependsOnQuery, id)
	if err != nil {
		return nil, err
	}
	return list, s.markReverted(ctx, list, s.jigReverts())
}

// Dependencies lee las dependencias de pr. No autoriza nada: quien puede leer pr puede leer las demás, que son del mismo proyecto.
func (s *Service) Dependencies(ctx context.Context, pr Proposal) (Dependencies, error) {
	var out Dependencies
	var err error
	if out.DependsOn, err = s.depRows(ctx, dependsOnQuery, pr.ID); err != nil {
		return out, err
	}
	if err := s.markReverted(ctx, out.DependsOn, s.jigReverts()); err != nil {
		// Para enseñarlo vale lo que sabe el índice; «Unir» no se fía de esto (depsMet).
		slog.WarnContext(ctx, "propuestas: no se pudo leer de jig lo revertido", "propuesta", pr.Number, "error", err)
		if err := s.markReverted(ctx, out.DependsOn, noRevertLog{}); err != nil {
			return out, err
		}
	}
	out.Blocks, err = s.depRows(ctx, blocksQuery, pr.ID)
	return out, err
}

// depNumbers es «#3, #5».
func depNumbers(list []Dependency) string {
	out := make([]string, len(list))
	for i, d := range list {
		out[i] = "#" + strconv.Itoa(d.Number)
	}
	return strings.Join(out, ", ")
}

// dependencyStop es la negativa por lo que no está dentro; nil si está todo.
func dependencyStop(number int, unmet []Dependency) error {
	if len(unmet) == 0 {
		return nil
	}
	for _, d := range unmet {
		switch d.State {
		case StateClosed:
			return decir(func(c context.Context) string {
				return textos.RevisionCompararPropDepCerrada.T(c, number, d.Number, d.Number)
			})
		case StateReverted:
			return decir(func(c context.Context) string {
				return textos.RevisionCompararPropDepRevertida.T(c, number, d.Number, d.Number)
			})
		}
	}
	return diTexto3(textos.RevisionCompararPropDepFalta, number, depNumbers(unmet), depNumbers(unmet))
}

// depsMet: no entra antes que aquello de lo que depende. Lo llama mergeable.
func (s *Service) depsMet(ctx context.Context, pr Proposal) error {
	list, err := s.dependsOn(ctx, pr.ID)
	if err != nil {
		return err // ante la duda, no se une
	}
	return dependencyStop(pr.Number, Dependencies{DependsOn: list}.Unmet())
}

// mayDepend: las dependencias las pone y las quita quien propuso (o responde por su agente) o quien puede unir.
func (s *Service) mayDepend(ctx context.Context, p store.Project, account store.User, pr Proposal) error {
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.ID != account.ID {
		actor = authz.ActorOf(account)
	}
	if s.ActsForAuthor(ctx, account.ID, pr) || s.access != nil && s.access.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		return nil
	}
	return diTexto1(textos.RevisionCompararPropDepQuienCambia, pr.Number)
}

// agentID es la cuenta de agente que pide; uuid.Nil si es una persona.
func agentID(ctx context.Context, u store.User) uuid.UUID {
	if a := actorFor(ctx, u); a.Kind == "agent" {
		return a.ID
	}
	return uuid.Nil
}

// dependable lee la propuesta, comprueba quién pide y toma el cerrojo de versión (con «Unir» en marcha no se cambia).
func (s *Service) dependable(ctx context.Context, p store.Project, u store.User, number int) (Proposal, func(), error) {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, nil, err
	}
	if err := s.mayDepend(ctx, p, u, pr); err != nil {
		return Proposal{}, nil, err
	}
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(2 * time.Second) {
		return Proposal{}, nil, ver.ocupada(diTexto(textos.RevisionCompararPropOcupada))
	}
	if pr, err = s.Get(ctx, p, number); err != nil {
		ver.Unlock()
		return Proposal{}, nil, err
	}
	return pr, ver.Unlock, nil
}

// AddDependency deja dicho que #number no entra antes que #on. Repetirlo no cambia la lista: solo puede dejarla más protegida
// (la repite quien puede unir, o una persona u otro agente la que puso un agente).
func (s *Service) AddDependency(ctx context.Context, p store.Project, u store.User, number, on int) error {
	if on == number {
		return diTexto(textos.RevisionCompararPropDepDeSi)
	}
	pr, unlock, err := s.dependable(ctx, p, u, number)
	if err != nil {
		return err
	}
	defer unlock()
	other, err := s.Get(ctx, p, on)
	if errors.Is(err, ErrNotFound) {
		return diTexto1(textos.RevisionCompararPropDepNoExiste, on)
	} else if err != nil {
		return err
	}
	switch {
	case pr.State != StateOpen:
		return decir(func(c context.Context) string {
			return textos.RevisionCompararPropYaEsta.T(c, number, StateText(pr.State).T(c))
		})
	case pr.PendingApproval != "":
		return pendingStop(pr)
	case other.State == StateMerged:
		return diTexto1(textos.RevisionCompararPropDepYaEntro, on)
	case other.State == StateClosed:
		return diTexto1(textos.RevisionCompararPropDepSeCerro, on)
	case pr.Below == on:
		return diTexto2(textos.RevisionCompararPropDepEncima, number, on)
	}
	added, err := s.writeDependency(ctx, p, pr, on, s.canLand(ctx, p, u), agentID(ctx, u))
	if err != nil || !added {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), eventDependsOn, map[string]any{"on": on})
	s.autoOff(ctx, p, pr.ID, says1(textos.UnionAutoMotivoDependeDe, fmt.Sprintf("#%d", on)), &u.ID)
	return nil
}

// writeDependency apunta la dependencia. El candado del proyecto evita que dos a la vez cierren un círculo.
func (s *Service) writeDependency(ctx context.Context, p store.Project, pr Proposal, on int, canLand bool, agent uuid.UUID) (bool, error) {
	by := "" // una persona: no queda a nombre de ningún agente
	if agent != uuid.Nil {
		by = agent.String()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := lockDependencies(ctx, tx, p.ID); err != nil {
		return false, err
	}
	var has bool
	var count int32
	if err := tx.QueryRow(ctx, `SELECT $2::int = ANY(depends_on), cardinality(depends_on) FROM proposals WHERE id = $1 FOR UPDATE`, pr.ID, on).Scan(&has, &count); err != nil {
		return false, err
	}
	if has {
		if _, err := tx.Exec(ctx, `UPDATE proposals SET
depends_free = CASE WHEN $3::boolean THEN array_remove(depends_free, $2::int) ELSE depends_free END,
depends_agent_by = CASE WHEN depends_agent_by->>($2::int::text) = $4::text THEN depends_agent_by ELSE depends_agent_by - $2::int::text END
WHERE id = $1`, pr.ID, on, canLand, by); err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	}
	if count >= MaxDependencies {
		return false, diTexto1(textos.RevisionCompararPropDepTope, MaxDependencies)
	}
	var cycle bool
	if err := tx.QueryRow(ctx, dependsCycleQuery, p.ID, on, pr.Number).Scan(&cycle); err != nil {
		return false, err
	}
	if cycle {
		return false, diTexto2(textos.RevisionCompararPropDepCirculo, on, pr.Number)
	}
	if _, err := tx.Exec(ctx, `UPDATE proposals SET depends_on = array_append(depends_on, $2::int),
depends_free = CASE WHEN $3::boolean THEN array_remove(depends_free, $2::int) ELSE array_append(array_remove(depends_free, $2::int), $2::int) END,
depends_agent_by = CASE WHEN $4::text = '' THEN depends_agent_by - $2::int::text
	ELSE jsonb_set(depends_agent_by, ARRAY[$2::int::text], to_jsonb($4::text)) END,
updated_at = now() WHERE id = $1`, pr.ID, on, canLand, by); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// RemoveDependency quita «#number depende de #on», si removalStop deja.
func (s *Service) RemoveDependency(ctx context.Context, p store.Project, u store.User, number, on int) error {
	pr, unlock, err := s.dependable(ctx, p, u, number)
	if err != nil {
		return err
	}
	defer unlock()
	if pr.State == StateMerged {
		return decir(func(c context.Context) string {
			return textos.RevisionCompararPropYaEsta.T(c, number, StateText(pr.State).T(c))
		})
	}
	if err := s.dropDependency(ctx, pr, on, s.canLand(ctx, p, u), agentID(ctx, u)); err != nil {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), eventDependsOff, map[string]any{"on": on})
	return nil
}

// dropDependency mira quién la puso y la quita en la misma transacción.
func (s *Service) dropDependency(ctx context.Context, pr Proposal, on int, canLand bool, agent uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var has bool
	var by *uuid.UUID
	d := Dependency{Number: on}
	if err := tx.QueryRow(ctx, `SELECT $2::int = ANY(depends_on), NOT ($2::int = ANY(depends_free)), (depends_agent_by->>($2::int::text))::uuid
FROM proposals WHERE id = $1 FOR UPDATE`, pr.ID, on).Scan(&has, &d.Protected, &by); err != nil {
		return err
	}
	if !has {
		return diTexto2(textos.RevisionCompararPropDepNoDepende, pr.Number, on)
	}
	if by != nil {
		d.Agent = *by
	}
	if err := removalStop(pr.Number, d, canLand, agent); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE proposals SET depends_on = array_remove(depends_on, $2::int),
depends_free = array_remove(depends_free, $2::int), depends_agent_by = depends_agent_by - $2::int::text, updated_at = now()
WHERE id = $1`, pr.ID, on); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// tellDependents avisa a quienes proponen algo que espera a la #number de que ya entró o se cerró.
func (s *Service) tellDependents(ctx context.Context, p store.Project, number int, by *uuid.UUID, who string, what idioma.Texto) {
	if s.hub == nil {
		return
	}
	rows, err := s.pool.Query(ctx, `SELECT number FROM proposals WHERE project_id = $1 AND $2::int = ANY(depends_on) AND state = 'open'
ORDER BY number LIMIT 100`, p.ID, number)
	if err != nil {
		slog.Warn("propuestas: no se pudo avisar a las que dependen", "proyecto", p.Slug, "propuesta", number, "error", err)
		return
	}
	var waiting []int32
	for rows.Next() {
		var n int32
		if err := rows.Scan(&n); err == nil {
			waiting = append(waiting, n)
		}
	}
	rows.Close()
	for _, n := range waiting {
		r, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: n})
		if err != nil {
			slog.Warn("propuestas: no se pudo avisar a una que depende", "proyecto", p.Slug, "propuesta", n, "error", err)
			continue
		}
		if to, ok := recipientOf(r); ok && (by == nil || to != *by) {
			s.notifyAuthorIn(ctx, p, r, by, who, what.T, "depende")
		}
	}
}
