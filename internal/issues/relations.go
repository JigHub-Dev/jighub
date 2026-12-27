package issues

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Sub-issues y dependencias entre issues del mismo proyecto (las de proyectos distintos, en cross.go).
//
//   - Sub-issues: un issue tiene a lo sumo un padre y varios hijos; sin ciclos y hasta MaxDepth niveles (la raíz es el nivel 1).
//   - Dependencias: «A bloquea a B» (B está bloqueado por A); sin ciclos. Un issue abierto con algún bloqueador abierto está
//     «bloqueado». Al cerrarse el último bloqueador, quien tiene asignado el issue desbloqueado recibe un aviso `unblocked`.
//
// La ficha del original lista además sus duplicados (issues.duplicate_of, lo pone el cierre y lo borra la reapertura).
//
// Viven en las tablas issue_parents e issue_blocks; los dos lados de cada cambio dejan su evento en la línea de tiempo
// (`sub_added`/`sub_removed` y `dep_added`/`dep_removed`, con `rel` y `n`). Guía: docs/ISSUES.md, «Sub-issues y dependencias».

// MaxDepth es la profundidad máxima de un árbol de sub-issues.
const MaxDepth = 8

// MaxDuplicates es cuántos duplicados de un issue se listan.
const MaxDuplicates = 100

var (
	ErrSelfRelation = idioma.NuevoError(textos.IssuesERelMismo)
	ErrParentCycle  = idioma.NuevoError(textos.IssuesERelCicloPadre)
	ErrDepth        = idioma.NuevoError(textos.IssuesERelNiveles)
	ErrBlockCycle   = idioma.NuevoError(textos.IssuesERelCicloDep)
	ErrRelation     = idioma.NuevoError(textos.IssuesERelNoExiste)
)

// Ref es un issue citado desde otro: lo justo para listarlo con su estado.
type Ref struct {
	Number      int
	Title       string
	State       string // open | closed
	CloseReason string
}

// Open dice si el issue citado sigue abierto.
func (r Ref) Open() bool { return r.State == "open" }

// Relations son las relaciones de un issue.
type Relations struct {
	Parent    *Ref
	Children  []Ref
	BlockedBy []Ref // los que lo bloquean
	Blocking  []Ref // los que él bloquea
	// Duplicates son los cerrados como duplicado de este, hasta MaxDuplicates; MoreDuplicates, que hay más.
	Duplicates     []Ref
	MoreDuplicates bool
}

// OpenChildren cuenta los hijos abiertos.
func (r Relations) OpenChildren() int { return countOpen(r.Children) }

// OpenBlockers cuenta los bloqueadores abiertos.
func (r Relations) OpenBlockers() int { return countOpen(r.BlockedBy) }

func countOpen(rs []Ref) int {
	n := 0
	for _, r := range rs {
		if r.Open() {
			n++
		}
	}
	return n
}

// SubPercent es el avance de los sub-issues: cerrados sobre el total, sin decimales.
func (i Issue) SubPercent() int {
	if i.SubTotal == 0 {
		return 0
	}
	return i.SubClosed * 100 / i.SubTotal
}

// Blocked dice si el issue está bloqueado: abierto y con algún bloqueador abierto.
func (i Issue) Blocked() bool { return i.Open() && i.OpenBlockers > 0 }

func ref(number int32, title, state string, reason *string) Ref {
	r := Ref{Number: int(number), Title: title, State: state}
	if reason != nil {
		r.CloseReason = *reason
	}
	return r
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// Relations devuelve el padre, los hijos y las dependencias de un issue.
func (s *Service) Relations(ctx context.Context, p conv.Project, number int) (Relations, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return Relations{}, err
	}
	return s.RelationsOf(ctx, p, i)
}

// RelationsOf es Relations para quien ya leyó el issue.
func (s *Service) RelationsOf(ctx context.Context, p conv.Project, i Issue) (Relations, error) {
	var out Relations
	err := db.Juntas(ctx,
		func(ctx context.Context) error {
			if pr, err := s.q.IssueParentRef(ctx, i.ID); err == nil {
				r := ref(pr.Number, pr.Title, pr.State, pr.CloseReason)
				out.Parent = &r
			} else if !isNoRows(err) {
				return err
			}
			return nil
		},
		func(ctx context.Context) error {
			kids, err := s.q.ListIssueChildren(ctx, i.ID)
			for _, k := range kids {
				out.Children = append(out.Children, ref(k.Number, k.Title, k.State, k.CloseReason))
			}
			return err
		},
		func(ctx context.Context) error {
			by, err := s.q.ListBlockersOf(ctx, i.ID)
			for _, b := range by {
				out.BlockedBy = append(out.BlockedBy, ref(b.Number, b.Title, b.State, b.CloseReason))
			}
			return err
		},
		func(ctx context.Context) error {
			bl, err := s.q.ListBlockedBy(ctx, i.ID)
			for _, b := range bl {
				out.Blocking = append(out.Blocking, ref(b.Number, b.Title, b.State, b.CloseReason))
			}
			return err
		},
		func(ctx context.Context) error {
			dups, err := s.q.ListDuplicatesOf(ctx, store.ListDuplicatesOfParams{ProjectID: p.ID, Number: int32(i.Number)})
			if len(dups) > MaxDuplicates {
				dups, out.MoreDuplicates = dups[:MaxDuplicates], true
			}
			for _, d := range dups {
				out.Duplicates = append(out.Duplicates, ref(d.Number, d.Title, d.State, d.CloseReason))
			}
			return err
		},
	)
	return out, err
}

// withCounts completa en un issue cargado el padre, el progreso de los hijos y los bloqueadores abiertos.
func (s *Service) withCounts(ctx context.Context, i *Issue) error {
	var c store.IssueRelationCountsRow
	var kids []store.CrossChildCountsRow
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { c, err = s.q.IssueRelationCounts(ctx, i.ID); return err },
		func(ctx context.Context) (err error) { kids, err = s.q.CrossChildCounts(ctx, i.ID); return err },
	); err != nil {
		return err
	}
	i.Parent, i.SubTotal, i.SubClosed, i.OpenBlockers = int(c.ParentNumber), int(c.SubTotal), int(c.SubClosed), int(c.OpenBlockers)
	// Los sub-issues de otros proyectos: solo los que quien mira puede leer (cross_tree.go).
	for _, k := range kids {
		if conv.CanRead(ctx, i.ProjectID, k.ProjectID) {
			i.SubTotal += int(k.Total)
			i.SubClosed += int(k.Closed)
		}
	}
	return nil
}

func (s *Service) pair(ctx context.Context, p conv.Project, a, b int) (Issue, Issue, error) {
	if a == b {
		return Issue{}, Issue{}, ErrSelfRelation
	}
	ia, err := s.Get(ctx, p, a)
	if err != nil {
		return ia, ia, err
	}
	ib, err := s.Get(ctx, p, b)
	if errors.Is(err, ErrNotFound) {
		return ia, ib, ErrRelation
	}
	return ia, ib, err
}

// SetParent cuelga el issue `number` del issue `parent`. Si ya tenía otro padre, lo cambia (los dos padres lo registran).
func (s *Service) SetParent(ctx context.Context, p conv.Project, number int, actor conv.Actor, parent int) error {
	child, par, err := s.pair(ctx, p, number, parent)
	if err != nil {
		return err
	}
	var oldParent int
	var replaced []uuid.UUID // padres de otro proyecto que este sustituye (cross_history.go)
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
			return err
		}
		if pr, err := q.IssueParentRef(ctx, child.ID); err == nil {
			if pr.ID == par.ID {
				oldParent = -1
				return nil
			}
			oldParent = int(pr.Number)
		} else if !isNoRows(err) {
			return err
		}
		if err := checkParent(ctx, q, p.ID, child.ID, par.ID); err != nil {
			return err
		}
		if replaced, err = dropCrossParent(ctx, q, child.ID, par.ID, actor); err != nil { // un solo padre
			return err
		}
		return q.SetIssueParent(ctx, store.SetIssueParentParams{ChildID: child.ID, ParentID: par.ID, CreatedBy: actor.Name})
	})
	if err != nil || oldParent == -1 {
		return err
	}
	s.notifyParentReplaced(ctx, p, number, replaced, actor)
	if oldParent > 0 {
		if err := s.relEvent(ctx, p, oldParent, actor, "sub_removed", "child", number); err != nil {
			return err
		}
	}
	if err := s.relEvent(ctx, p, number, actor, "sub_added", "parent", parent); err != nil {
		return err
	}
	return s.relEvent(ctx, p, parent, actor, "sub_added", "child", number)
}

// checkParent dice si child puede colgar de parent: sin ciclos y sin pasar de MaxDepth.
func checkParent(ctx context.Context, q *store.Queries, project, child, parent uuid.UUID) error {
	chain, err := q.IssueAncestors(ctx, parent) // el padre y sus ancestros
	if err != nil {
		return err
	}
	for _, a := range chain {
		if a.ID == child {
			return ErrParentCycle
		}
	}
	h, err := q.IssueSubtreeHeight(ctx, child)
	if err != nil {
		return err
	}
	if len(chain)+int(h) > MaxDepth {
		return ErrDepth
	}
	// El árbol puede seguir en otro proyecto (cross_tree.go).
	out, err := q.HasCrossTreeIn(ctx, project)
	if err != nil || !out {
		return err
	}
	return fitsUnder(ctx, q, project, child, parent)
}

// CheckParent dice, sin escribir, si SetParent entraría.
func (s *Service) CheckParent(ctx context.Context, p conv.Project, number, parent int) error {
	child, par, err := s.pair(ctx, p, number, parent)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return checkParent(ctx, q, p.ID, child.ID, par.ID)
	})
}

// checkBlock dice si «blocker bloquea a blocked» se puede anotar sin ciclo.
func checkBlock(ctx context.Context, q *store.Queries, project, blocker, blocked uuid.UUID) error {
	// Con A→B ya anotado, B→A cerraría el ciclo: se mira si «blocked» ya llega a «blocker».
	cyc, err := q.IssueBlockReaches(ctx, store.IssueBlockReachesParams{Column1: blocked, Column2: blocker})
	if err != nil {
		return err
	}
	if cyc {
		return ErrBlockCycle
	}
	// El ciclo puede cerrarse pasando por otro proyecto (cross.go).
	out, err := q.HasCrossBlocksFrom(ctx, project)
	if err != nil || !out {
		return err
	}
	if cyc, err = blockReaches(ctx, q, project, blocked, blocker); err == nil && cyc {
		return ErrBlockCycle
	}
	return err
}

// CheckBlock dice, sin escribir, si se puede anotar que `blocker` bloquea a `number`.
func (s *Service) CheckBlock(ctx context.Context, p conv.Project, number, blocker int) error {
	blocked, by, err := s.pair(ctx, p, number, blocker)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return checkBlock(ctx, q, p.ID, by.ID, blocked.ID)
	})
}

// ClearParent saca el issue de su padre (sin padre no hace nada).
func (s *Service) ClearParent(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	child, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	parent := 0
	// Bajo el mismo cierre que SetParent: el padre que se anota es el que se quita.
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
			return err
		}
		pr, err := q.IssueParentRef(ctx, child.ID)
		if isNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		n, err := q.ClearIssueParent(ctx, child.ID)
		if err != nil || n == 0 {
			return err
		}
		parent = int(pr.Number)
		return nil
	})
	if err != nil || parent == 0 {
		return err
	}
	if err := s.relEvent(ctx, p, number, actor, "sub_removed", "parent", parent); err != nil {
		return err
	}
	return s.relEvent(ctx, p, parent, actor, "sub_removed", "child", number)
}

// ClearParentOf saca a `child` de su padre `number`; si no cuelga de él no hace nada.
func (s *Service) ClearParentOf(ctx context.Context, p conv.Project, number int, actor conv.Actor, child int) error {
	c, err := s.Get(ctx, p, child)
	if errors.Is(err, ErrNotFound) {
		return ErrRelation
	} else if err != nil {
		return err
	}
	pr, err := s.q.IssueParentRef(ctx, c.ID)
	if isNoRows(err) || (err == nil && int(pr.Number) != number) {
		return nil
	} else if err != nil {
		return err
	}
	return s.ClearParent(ctx, p, child, actor)
}

// CreateChild abre un issue nuevo ya colgado de `parent`.
func (s *Service) CreateChild(ctx context.Context, p conv.Project, parent int, actor conv.Actor, in CreateInput) (Issue, error) {
	par, err := s.Get(ctx, p, parent)
	if err != nil {
		return Issue{}, err
	}
	// Antes de crear: SetParent lo rechazaría con el issue ya abierto y suelto.
	chain, err := s.q.IssueAncestors(ctx, par.ID)
	if err != nil {
		return Issue{}, err
	}
	if len(chain)+1 > MaxDepth {
		return Issue{}, ErrDepth
	}
	out, err := s.q.HasCrossTreeIn(ctx, p.ID)
	if err != nil {
		return Issue{}, err
	}
	if out {
		up, _, err := walkUpTo(ctx, p.ID, par.ID, uuid.Nil, parentSteps(s.q))
		if err != nil {
			return Issue{}, err
		}
		if up+1 > MaxDepth {
			return Issue{}, ErrDepth
		}
	}
	i, err := s.Create(ctx, p, actor, in)
	if err != nil {
		return i, err
	}
	return i, s.SetParent(ctx, p, i.Number, actor, parent)
}

// AddBlocker anota que `blocker` bloquea a `number`.
func (s *Service) AddBlocker(ctx context.Context, p conv.Project, number int, actor conv.Actor, blocker int) error {
	blocked, by, err := s.pair(ctx, p, number, blocker)
	if err != nil {
		return err
	}
	return s.addBlock(ctx, p, by, blocked, actor)
}

// AddBlocking anota que `number` bloquea a `blocked`.
func (s *Service) AddBlocking(ctx context.Context, p conv.Project, number int, actor conv.Actor, blocked int) error {
	by, bl, err := s.pair(ctx, p, number, blocked)
	if err != nil {
		return err
	}
	return s.addBlock(ctx, p, by, bl, actor)
}

func (s *Service) addBlock(ctx context.Context, p conv.Project, blocker, blocked Issue, actor conv.Actor) error {
	added := false
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
			return err
		}
		if err := checkBlock(ctx, q, p.ID, blocker.ID, blocked.ID); err != nil {
			return err
		}
		n, err := q.AddIssueBlock(ctx, store.AddIssueBlockParams{BlockerID: blocker.ID, BlockedID: blocked.ID, CreatedBy: actor.Name})
		added = n > 0
		return err
	})
	if err != nil || !added {
		return err
	}
	if err := s.relEvent(ctx, p, blocked.Number, actor, "dep_added", "blocked_by", blocker.Number); err != nil {
		return err
	}
	return s.relEvent(ctx, p, blocker.Number, actor, "dep_added", "blocks", blocked.Number)
}

// RemoveBlocker quita «`blocker` bloquea a `number`».
func (s *Service) RemoveBlocker(ctx context.Context, p conv.Project, number int, actor conv.Actor, blocker int) error {
	blocked, by, err := s.pair(ctx, p, number, blocker)
	if err != nil {
		return err
	}
	return s.removeBlock(ctx, p, by, blocked, actor)
}

// RemoveBlocking quita «`number` bloquea a `blocked`».
func (s *Service) RemoveBlocking(ctx context.Context, p conv.Project, number int, actor conv.Actor, blocked int) error {
	by, bl, err := s.pair(ctx, p, number, blocked)
	if err != nil {
		return err
	}
	return s.removeBlock(ctx, p, by, bl, actor)
}

func (s *Service) removeBlock(ctx context.Context, p conv.Project, blocker, blocked Issue, actor conv.Actor) error {
	n, err := s.q.RemoveIssueBlock(ctx, store.RemoveIssueBlockParams{BlockerID: blocker.ID, BlockedID: blocked.ID})
	if err != nil || n == 0 {
		return err
	}
	if err := s.relEvent(ctx, p, blocked.Number, actor, "dep_removed", "blocked_by", blocker.Number); err != nil {
		return err
	}
	return s.relEvent(ctx, p, blocker.Number, actor, "dep_removed", "blocks", blocked.Number)
}

// relEvent deja el evento en el issue `number` y lo marca como actualizado.
func (s *Service) relEvent(ctx context.Context, p conv.Project, number int, actor conv.Actor, kind, rel string, other int) error {
	if err := s.q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(number)}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, kind, map[string]any{"rel": rel, "n": other})
}

// notifyUnblocked avisa a quien tiene asignados los issues que quedan sin bloqueadores abiertos al cerrarse `closed`.
// Una persona recibe el aviso por su cuenta; un agente, por su nombre. Quien cerró no se avisa a sí mismo.
func (s *Service) notifyUnblocked(ctx context.Context, p conv.Project, closed Issue, actor conv.Actor) error {
	freed, err := s.q.IssuesUnblockedBy(ctx, closed.ID)
	if err != nil {
		return err
	}
	for _, f := range freed {
		sub := Subject(p, int(f.Number))
		if err := s.conv.RecordEvent(ctx, sub, actor, "unblocked", map[string]any{"by": closed.Number}); err != nil {
			return err
		}
		as, err := s.q.ListAssignees(ctx, f.ID)
		if err != nil {
			return err
		}
		// El evento habla solo de los bloqueos del proyecto, que es lo que ve cualquiera que lee la historia. El aviso es de
		// cada cuenta: a quien lee un bloqueador abierto de fuera no se le da por libre.
		away, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: f.ID, OrgID: p.OrgID})
		if err != nil {
			return err
		}
		text := f.Title + " (ya no lo bloquea #" + strconv.Itoa(closed.Number) + ")"
		for _, a := range as {
			if a.UserID != nil && s.stillBlockedAway(ctx, away, *a.UserID, p.ID) {
				continue
			}
			switch {
			case a.Kind == "person" && a.UserID != nil:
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
	if err := s.notifyCrossUnblocked(ctx, p, closed, actor); err != nil {
		return err
	}
	s.notifyParentReady(ctx, p, closed, actor)
	return nil
}
