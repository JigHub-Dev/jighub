package issues

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Relaciones entre issues de proyectos distintos de la misma organización: «A bloquea a B» y «A es padre de B» (cross_tree.go)
// con A y B en proyectos distintos. Viven en issue_cross_links, aparte de las del proyecto (relations.go). Reglas:
//
//   - Entre organizaciones solo se cita (`otra-org/proyecto#12`): no hay relación.
//   - Quien mira solo ve, y solo cuenta, las que van a proyectos que puede leer (conv.CanRead). Las demás no existen para él: ni
//     hueco, ni recuento, ni evento en la línea de tiempo, ni fecha de cambio del issue.
//   - Crearla o quitarla pide project.land en los dos proyectos con el acceso usado: lo comprueba quien llama (web y API), porque
//     este paquete no decide permisos. Aquí se exige además leer los dos.
//   - Sin ciclos entre lo que quien la crea puede leer. Uno que pasara por un proyecto que no lee no se le dice (lo delataría):
//     se admite, y ningún recorrido de estas tablas depende de que no haya ciclos.

const (
	RelBlockedBy = "blocked_by" // el otro bloquea a este
	RelBlocks    = "blocks"     // este bloquea al otro
	RelParent    = "parent"     // el otro es el padre de este
	RelSubIssue  = "sub_issue"  // el otro es un sub-issue de este
)

const (
	crossBlocks = "blocks"
	// MaxCrossLinks es cuántas relaciones con otros proyectos (de las que se ven) admite un issue.
	MaxCrossLinks = 50
	// maxBlockWalk es cuántos issues recorre como mucho la búsqueda de un ciclo.
	maxBlockWalk = 5000
)

var (
	ErrCrossRel      = idioma.NuevoError(textos.IssuesECruzClase)
	ErrCrossSame     = idioma.NuevoError(textos.IssuesECruzMismo)
	ErrCrossOrg      = idioma.NuevoError(textos.IssuesECruzOrg)
	ErrCrossArchived = idioma.NuevoError(textos.IssuesECruzArchivado)
	ErrCrossLimit    = idioma.NuevoError(textos.IssuesECruzTope)
	ErrCrossRelation = idioma.NuevoError(textos.IssuesECruzNoExiste)
)

// CrossRef es un issue de otro proyecto relacionado con uno.
type CrossRef struct {
	Ref
	Rel       string // RelBlockedBy | RelBlocks | RelParent | RelSubIssue
	Project   string // slug, en la misma organización
	ProjectID uuid.UUID
}

// CrossList son las relaciones con otros proyectos que quien mira puede ver.
type CrossList []CrossRef

// Of son las de un tipo.
func (l CrossList) Of(rel string) CrossList {
	var out CrossList
	for _, r := range l {
		if r.Rel == rel {
			out = append(out, r)
		}
	}
	return out
}

// OpenBlockers cuenta los bloqueadores abiertos de otros proyectos.
func (l CrossList) OpenBlockers() int {
	n := 0
	for _, r := range l {
		if r.Rel == RelBlockedBy && r.Open() {
			n++
		}
	}
	return n
}

// OpenSubIssues cuenta los sub-issues abiertos de otros proyectos.
func (l CrossList) OpenSubIssues() int {
	n := 0
	for _, r := range l {
		if r.Rel == RelSubIssue && r.Open() {
			n++
		}
	}
	return n
}

// crossRel dice la relación vista desde el issue que se mira: `outgoing` es que él es el origen (bloqueador o padre).
func crossRel(kind string, outgoing bool) string {
	switch {
	case kind == crossBlocks && outgoing:
		return RelBlocks
	case kind == crossBlocks:
		return RelBlockedBy
	case kind == crossParent && outgoing:
		return RelSubIssue
	case kind == crossParent:
		return RelParent
	}
	return ""
}

// crossEdge es la fila de una relación vista desde `me`: su tipo y cuál de los dos es el origen. ok, que `rel` existe.
func crossEdge(rel string, me, them Issue) (kind string, from, to Issue, ok bool) {
	switch rel {
	case RelBlocks:
		return crossBlocks, me, them, true
	case RelBlockedBy:
		return crossBlocks, them, me, true
	case RelSubIssue:
		return crossParent, me, them, true
	case RelParent:
		return crossParent, them, me, true
	}
	return "", me, them, false
}

// Cross devuelve las relaciones de un issue con otros proyectos, solo las que quien mira (ctx, conv.WithReadable) puede leer.
func (s *Service) Cross(ctx context.Context, p conv.Project, number int) (CrossList, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	return s.CrossOf(ctx, p, i)
}

// CrossOf es Cross para quien ya leyó el issue.
func (s *Service) CrossOf(ctx context.Context, p conv.Project, i Issue) (CrossList, error) {
	rows, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: i.ID, OrgID: p.OrgID})
	if err != nil {
		return nil, err
	}
	var out CrossList
	for _, r := range rows {
		rel := crossRel(r.Kind, r.Outgoing)
		if rel == "" || r.IssuesOff || !conv.CanRead(ctx, p.ID, r.ProjectID) {
			continue
		}
		out = append(out, CrossRef{Ref: ref(r.Number, r.Title, r.State, r.CloseReason), Rel: rel, Project: r.ProjectSlug, ProjectID: r.ProjectID})
	}
	return out, nil
}

// crossEnds carga los dos extremos. Todo lo que quien pide no puede ver contesta lo mismo que lo que no existe.
func (s *Service) crossEnds(ctx context.Context, p conv.Project, number int, other conv.Project, otherNumber int) (me, them Issue, err error) {
	switch {
	case other.ID == p.ID:
		return me, them, ErrCrossSame
	case other.OrgID != p.OrgID:
		return me, them, ErrCrossOrg
	case !conv.CanRead(ctx, p.ID, other.ID):
		return me, them, ErrCrossRelation
	}
	if me, err = s.Get(ctx, p, number); err != nil {
		return me, them, err
	}
	them, err = s.Get(ctx, other, otherNumber)
	if errors.Is(err, ErrNotFound) {
		err = ErrCrossRelation
	}
	return me, them, err
}

// lockBoth toma los cierres de relaciones de los dos proyectos, siempre en el mismo orden.
func lockBoth(ctx context.Context, q *store.Queries, a, b uuid.UUID) error {
	keys := []string{a.String(), b.String()}
	slices.Sort(keys)
	for _, k := range keys {
		if err := q.LockIssueRelations(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

// Relate anota que el issue `number` de p tiene la relación `rel` con el issue `otherNumber` del proyecto `other`. Repetirla no
// hace nada.
func (s *Service) Relate(ctx context.Context, p conv.Project, number int, actor conv.Actor, rel string, other conv.Project, otherNumber int) error {
	if _, _, _, ok := crossEdge(rel, Issue{}, Issue{}); !ok {
		return ErrCrossRel
	}
	me, them, err := s.crossEnds(ctx, p, number, other, otherNumber)
	if err != nil {
		return err
	}
	for _, id := range []uuid.UUID{p.ID, other.ID} {
		row, err := s.q.ProjectByID(ctx, id)
		if err != nil {
			return err
		}
		if row.ArchivedAt.Valid {
			return ErrCrossArchived
		}
		if row.IssuesOff {
			return ErrSectionOff
		}
	}
	seen, err := s.Cross(ctx, p, number)
	if err != nil {
		return err
	}
	for _, r := range seen {
		if r.Rel == rel && r.ProjectID == other.ID && r.Number == otherNumber {
			return nil
		}
	}
	// Cambiar de padre no suma una relación.
	if len(seen) >= MaxCrossLinks && !(rel == RelParent && len(seen.Of(RelParent)) > 0) {
		return ErrCrossLimit
	}
	kind, from, to, _ := crossEdge(rel, me, them)
	if kind == crossParent {
		// El proyecto del hijo, para soltar antes su padre de allí.
		child := p
		if rel == RelSubIssue {
			child = other
		}
		if err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
			if err := lockBoth(ctx, q, p.ID, other.ID); err != nil {
				return err
			}
			return fitsUnder(ctx, q, p.ID, to.ID, from.ID)
		}); err != nil {
			return err
		}
		// Con sus eventos: los dos extremos que se sueltan son del mismo proyecto.
		if err := s.ClearParent(ctx, child, to.Number, actor); err != nil {
			return err
		}
	}
	var replaced []uuid.UUID // padres de otro proyecto que este sustituye
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := lockBoth(ctx, q, p.ID, other.ID); err != nil {
			return err
		}
		if kind == crossBlocks {
			// Con A→B ya anotado, B→A cerraría el ciclo: se mira si «to» ya llega a «from».
			cyc, err := blockReaches(ctx, q, p.ID, to.ID, from.ID)
			if err != nil {
				return err
			}
			if cyc {
				return ErrBlockCycle
			}
		} else {
			if err := fitsUnder(ctx, q, p.ID, to.ID, from.ID); err != nil {
				return err
			}
			var err error
			if replaced, err = dropCrossParent(ctx, q, to.ID, from.ID, actor); err != nil {
				return err
			}
		}
		_, err := q.AddCrossLink(ctx, store.AddCrossLinkParams{Kind: kind, FromID: from.ID, ToID: to.ID, CreatedBy: actor.Name})
		return err
	})
	if err != nil || len(replaced) == 0 {
		return err
	}
	child := p
	if rel == RelSubIssue {
		child = other
	}
	s.notifyParentReplaced(ctx, child, to.Number, replaced, actor)
	return nil
}

// Unrelate quita la relación; si no la había no hace nada. Lo quitado queda anotado en el hijo (o en el bloqueado) y se avisa a
// quien sigue el otro extremo (cross_history.go).
func (s *Service) Unrelate(ctx context.Context, p conv.Project, number int, actor conv.Actor, rel string, other conv.Project, otherNumber int) error {
	if _, _, _, ok := crossEdge(rel, Issue{}, Issue{}); !ok {
		return ErrCrossRel
	}
	me, them, err := s.crossEnds(ctx, p, number, other, otherNumber)
	if err != nil {
		return err
	}
	kind, from, to, _ := crossEdge(rel, me, them)
	removed := false
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := q.RemoveCrossLink(ctx, store.RemoveCrossLinkParams{Kind: kind, FromID: from.ID, ToID: to.ID})
		if err != nil || n == 0 {
			return err
		}
		removed = true
		return q.AddParentHistory(ctx, store.AddParentHistoryParams{ChildID: to.ID, ParentID: from.ID, ActorKind: actor.Kind, ActorName: actor.Name,
			WasBlock: kind == crossBlocks, Removed: true})
	})
	if err != nil || !removed {
		return err
	}
	// El hijo (o el bloqueado) es el extremo de llegada: este issue o el otro según desde dónde se quitó.
	child := p
	if rel == RelSubIssue || rel == RelBlocks {
		child = other
	}
	if err := s.tellDropped(ctx, child, to.Number, from.ID, kind == crossBlocks, actor); err != nil {
		slog.ErrorContext(ctx, "issues: no se pudo avisar de la relación quitada", "issue", to.Number, "error", err)
	}
	return nil
}

// notifyCrossUnblocked avisa a quien tiene asignado un issue de otro proyecto al que `closed` bloqueaba, si ya no le queda
// ningún bloqueador abierto que pueda ver. Solo a cuentas que leen el proyecto de `closed`; el aviso no lo nombra (lo puede leer
// un token que no llegue a él) y no deja evento en la línea de tiempo (la leen otros).
func (s *Service) notifyCrossUnblocked(ctx context.Context, p conv.Project, closed Issue, actor conv.Actor) error {
	rows, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: closed.ID, OrgID: p.OrgID})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.Kind != crossBlocks || !r.Outgoing || r.State != "open" || r.IssuesOff {
			continue
		}
		counts, err := s.q.IssueRelationCounts(ctx, r.OtherID)
		if err != nil {
			return err
		}
		if counts.OpenBlockers > 0 {
			continue
		}
		others, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: r.OtherID, OrgID: p.OrgID})
		if err != nil {
			return err
		}
		as, err := s.q.ListAssignees(ctx, r.OtherID)
		if err != nil {
			return err
		}
		sub := Subject(conv.Project{ID: r.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: r.ProjectSlug}, int(r.Number))
		for _, a := range as {
			if a.UserID == nil || !s.userReads(ctx, *a.UserID, r.ProjectID, p.ID) || s.stillBlockedAway(ctx, others, *a.UserID, r.ProjectID) {
				continue
			}
			text := r.Title + " (ya no está bloqueado)"
			switch {
			case a.Kind == "person":
				if actor.UserID != nil && *actor.UserID == *a.UserID {
					continue
				}
				if muted, merr := s.conv.Muted(ctx, sub, *a.UserID); merr != nil {
					return merr
				} else if muted {
					continue
				}
				err = s.conv.Notify(ctx, sub, a.UserID, "", "unblocked", actor, text)
			case a.Kind == "agent":
				if actor.Kind == "agent" && actor.Name == a.Name {
					continue
				}
				err = s.conv.Notify(ctx, sub, nil, a.Name, "unblocked", actor, text)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// stillBlockedAway dice si entre las relaciones de un issue de `own` queda un bloqueador abierto de otro proyecto que la cuenta
// puede leer: para ella sigue bloqueado.
func (s *Service) stillBlockedAway(ctx context.Context, links []store.ListCrossLinksRow, user, own uuid.UUID) bool {
	return slices.ContainsFunc(links, func(o store.ListCrossLinksRow) bool {
		return o.Kind == crossBlocks && !o.Outgoing && o.State == "open" && !o.IssuesOff && s.userReads(ctx, user, own, o.ProjectID)
	})
}

// crossReadable da los proyectos del otro extremo de las dependencias y sub-issues de `own` que quien mira puede leer. Listas,
// filtros y cola solo cuentan lo que pasa por ellos.
func (s *Service) crossReadable(ctx context.Context, own []uuid.UUID) ([]uuid.UUID, error) {
	peers, err := s.q.CrossPeers(ctx, own)
	if err != nil {
		return nil, err
	}
	out := []uuid.UUID{}
	for _, id := range peers {
		if slices.Contains(own, id) || conv.CanRead(ctx, own[0], id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// blockReaches dice si `from` llega a `to` siguiendo «bloquea», pasando solo por proyectos que quien pide puede leer estando en
// `own`.
func blockReaches(ctx context.Context, q *store.Queries, own, from, to uuid.UUID) (bool, error) {
	seen := map[uuid.UUID]bool{from: true}
	for next := []uuid.UUID{from}; len(next) > 0 && len(seen) <= maxBlockWalk; {
		rows, err := q.BlockSuccessors(ctx, next)
		if err != nil {
			return false, err
		}
		next = nil
		for _, r := range rows {
			if seen[r.NextID] || !conv.CanRead(ctx, own, r.ProjectID) {
				continue
			}
			if r.NextID == to {
				return true, nil
			}
			seen[r.NextID] = true
			next = append(next, r.NextID)
		}
	}
	return false, nil
}

// moveCross lleva al issue transferido sus relaciones con otros proyectos. Las que eran con un issue del proyecto de destino
// pasan a ser dependencias o sub-issues de los de siempre. La transferencia es dentro de la organización, así que ninguna la cruza.
func (s *Service) moveCross(ctx context.Context, from conv.Project, number int, to conv.Project, newNumber int, actor conv.Actor) error {
	old, err := s.Get(ctx, from, number)
	if err != nil {
		return err
	}
	neu, err := s.Get(ctx, to, newNumber)
	if err != nil {
		return err
	}
	if err := s.q.MoveParentHistory(ctx, store.MoveParentHistoryParams{OldID: old.ID, NewID: neu.ID}); err != nil {
		return err
	}
	rows, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: old.ID, OrgID: from.OrgID})
	if err != nil {
		return err
	}
	for _, r := range rows {
		was := store.RemoveCrossLinkParams{Kind: r.Kind, FromID: old.ID, ToID: r.OtherID}
		now := store.AddCrossLinkParams{Kind: r.Kind, FromID: neu.ID, ToID: r.OtherID, CreatedBy: r.CreatedBy}
		if !r.Outgoing {
			was.FromID, was.ToID = r.OtherID, old.ID
			now.FromID, now.ToID = r.OtherID, neu.ID
		}
		if _, err := s.q.RemoveCrossLink(ctx, was); err != nil {
			return err
		}
		// El padre que tiene ahora manda sobre uno antiguo que la transferencia hubiera rehecho.
		if r.Kind == crossParent && !r.Outgoing {
			if err := s.ClearParent(ctx, to, newNumber, actor); err != nil {
				return err
			}
		}
		if r.ProjectID != to.ID {
			if _, err := s.q.AddCrossLink(ctx, now); err != nil {
				return err
			}
			continue
		}
		them, err := s.Get(ctx, to, int(r.Number))
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		a, b := neu, them // el origen y el destino de la fila
		if !r.Outgoing {
			a, b = them, neu
		}
		if r.Kind == crossParent {
			err = s.SetParent(ctx, to, b.Number, actor, a.Number)
		} else {
			err = s.addBlock(ctx, to, a, b, actor)
		}
		for _, rule := range []error{ErrBlockCycle, ErrParentCycle, ErrDepth} {
			if errors.Is(err, rule) {
				// No cabe entre los de siempre: se suelta, pero queda en la historia de los dos.
				err = s.noteDropped(ctx, to, r.Kind == crossParent, a.Number, b.Number, actor)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// noteDropped anota en los dos issues que la relación entre a y b (a es el padre o quien bloquea) no se pudo rehacer al
// transferir.
func (s *Service) noteDropped(ctx context.Context, p conv.Project, parent bool, a, b int, actor conv.Actor) error {
	kind, ofA, ofB := "dep_removed", "blocks", "blocked_by"
	if parent {
		kind, ofA, ofB = "sub_removed", "child", "parent"
	}
	for _, side := range []struct {
		on, other int
		rel       string
	}{{a, b, ofA}, {b, a, ofB}} {
		if err := s.conv.RecordEvent(ctx, Subject(p, side.on), actor, kind, map[string]any{"rel": side.rel, "n": side.other, "transfer": true}); err != nil {
			return err
		}
	}
	return nil
}
