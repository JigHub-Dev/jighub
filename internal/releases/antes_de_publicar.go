package releases

// Antes de publicar: lo que conviene mirar de un borrador (verde, incidente, lo revertido que lleva, el hito de la versión y
// las notas) y, de una publicada, si su hito sigue abierto; de las dos, si salen del tronco de una versión, lo que hace falta
// para seguir arreglándolas (mantener.go). Solo avisa: nada de esto impide publicar. El hito de una versión es
// el que se llama como su etiqueta, con o sin la «v».

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// Los estados de un punto de la lista.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckInfo = "info"
)

// maxReverted son los cambios revertidos que se nombran.
const maxReverted = 5

// ReadyCheck es un punto de la lista.
type ReadyCheck struct {
	Code  string `json:"code"`  // green | incident | reverted | milestone | proposals | notes | trunk | unreleased | pending
	State string `json:"state"` // ok | warn | info
	Text  string `json:"text"`
}

// ReadyMilestone es el hito de la versión.
type ReadyMilestone struct {
	ID            uuid.UUID `json:"id"`
	Title         string    `json:"title"`
	State         string    `json:"state"` // open | closed
	Open          int       `json:"open_issues"`
	Closed        int       `json:"closed_issues"`
	OpenProposals int       `json:"open_proposals"`
}

// Readiness es la lista de una versión.
type Readiness struct {
	Checks    []ReadyCheck    `json:"checks"`
	Milestone *ReadyMilestone `json:"milestone,omitempty"`
}

// ReadyLine es lo que se sabe del tronco del que sale la versión. Known falso: jig no contestó.
type ReadyLine struct {
	Known     bool
	Green     uint64
	GreenFull uint64
	Incident  bool
	Reverts   map[uint64]uint64 // @N revertido -> @N de la reversión (solo principal)
	// Solo de un tronco de versión: su punta, si está cerrado, cuándo lo cerrará jig si no entra nada (cero: nunca o no se sabe)
	// y si después de la versión salió otra publicada de él.
	Tip      uint64
	Closed   bool
	ClosesAt time.Time
	Newer    bool
	// Pending son los tramos del tronco que aún no se han llevado a PendingTo, el tronco del que nació.
	Pending   []jigd.GraftRange
	PendingTo string
}

// LineOfTrunk es la ReadyLine de un tronco de versión.
func LineOfTrunk(t jigd.TrunkInfo) ReadyLine {
	l := ReadyLine{Known: true, Incident: t.Incident != nil, Tip: t.Tip, Closed: t.IsClosed()}
	if t.ClosesAtMs != nil && !l.Closed {
		l.ClosesAt = time.UnixMilli(*t.ClosesAtMs)
	}
	if g := t.PendingGraft; g != nil {
		l.Pending, l.PendingTo = g.Ranges, g.To
	}
	if t.Green != nil {
		l.Green = *t.Green
	}
	if t.GreenFull != nil {
		l.GreenFull = *t.GreenFull
	}
	return l
}

// MilestoneSource son los hitos del proyecto (issues.Service).
type MilestoneSource interface {
	Milestones(ctx context.Context, p conv.Project) ([]issues.Milestone, error)
	MilestoneProposals(ctx context.Context, p conv.Project, id uuid.UUID) (issues.MilestoneProposals, error)
}

// MilestoneFor busca el hito de una etiqueta: el que se llama igual o, si no, igual quitando o poniendo la «v».
func MilestoneFor(list []issues.Milestone, tag string) (issues.Milestone, bool) {
	bare := tag
	if len(tag) > 1 && (tag[0] == 'v' || tag[0] == 'V') && tag[1] >= '0' && tag[1] <= '9' {
		bare = tag[1:]
	}
	names := []string{tag, bare}
	if len(bare) > 0 && bare[0] >= '0' && bare[0] <= '9' {
		names = append(names, "v"+bare)
	}
	for _, name := range names {
		for _, m := range list {
			if strings.EqualFold(m.Title, name) {
				return m, true
			}
		}
	}
	return issues.Milestone{}, false
}

// BeforePublishing junta la lista de rel. Sin hitos (nil) el hito se deja fuera.
func BeforePublishing(ctx context.Context, hitos MilestoneSource, cp conv.Project, rel Release, line ReadyLine) (Readiness, error) {
	var ms *ReadyMilestone
	if hitos != nil {
		list, err := hitos.Milestones(ctx, cp)
		if err != nil {
			return Readiness{}, err
		}
		if m, ok := MilestoneFor(list, rel.Tag); ok {
			props, err := hitos.MilestoneProposals(ctx, cp, m.ID)
			if err != nil {
				return Readiness{}, err
			}
			ms = &ReadyMilestone{ID: m.ID, Title: m.Title, State: m.State, Open: m.Open, Closed: m.Closed, OpenProposals: props.Open}
		}
	}
	return readiness(rel, line, ms), nil
}

func readiness(rel Release, line ReadyLine, ms *ReadyMilestone) Readiness {
	out := Readiness{Checks: []ReadyCheck{}, Milestone: ms}
	add := func(code, state, format string, a ...any) {
		out.Checks = append(out.Checks, ReadyCheck{Code: code, State: state, Text: fmt.Sprintf(format, a...)})
	}
	if !rel.Draft {
		maintenance(add, rel, line)
		if ms != nil && ms.State == "open" {
			add("milestone", CheckWarn, "El hito «%s» sigue abierto (%s).", ms.Title, countText(ms.Open, "issue abierta", "issues abiertas"))
		}
		return out
	}
	ref, at := rel.Ref(), func(tx uint64) string { return TxRef(rel.Trunk, tx) }
	switch {
	case !line.Known:
		add("green", CheckInfo, "No se pudo preguntar a jig si %s está en verde.", ref)
	case line.GreenFull > 0 && rel.Tx <= line.GreenFull:
		add("green", CheckOK, "El verde completo va por %s: llega hasta %s.", at(line.GreenFull), ref)
	case line.Green > 0 && rel.Tx <= line.Green:
		add("green", CheckOK, "El verde va por %s: llega hasta %s. El verde completo todavía no.", at(line.Green), ref)
	case line.Green > 0:
		add("green", CheckWarn, "%s todavía no está verificado: el último verde es %s.", ref, at(line.Green))
	default:
		add("green", CheckWarn, "%s no está verificado: el tronco %s todavía no tiene ningún verde.", ref, TrunkName(rel.Trunk))
	}
	if line.Incident {
		add("incident", CheckWarn, "Hay un incidente abierto en %s.", TrunkName(rel.Trunk))
	}
	var bad []uint64
	for tx, by := range line.Reverts {
		if tx <= rel.Tx && by > rel.Tx {
			bad = append(bad, tx)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		names := make([]string, 0, maxReverted)
		for _, tx := range bad[max(0, len(bad)-maxReverted):] {
			names = append(names, "@"+strconv.FormatUint(tx, 10)+" (se revirtió en @"+strconv.FormatUint(line.Reverts[tx], 10)+")")
		}
		add("reverted", CheckWarn, "Lleva %s que se revirtió después de %s: %s.", countText(len(bad), "cambio", "cambios"), ref, strings.Join(names, ", "))
	}
	maintenance(add, rel, line)
	if ms != nil {
		switch {
		case ms.Open > 0:
			add("milestone", CheckWarn, "El hito «%s» tiene %s (%d cerradas).", ms.Title, countText(ms.Open, "issue abierta", "issues abiertas"), ms.Closed)
		default:
			add("milestone", CheckOK, "El hito «%s» no tiene issues abiertas (%d cerradas).", ms.Title, ms.Closed)
		}
		if ms.OpenProposals > 0 {
			add("proposals", CheckWarn, "El hito «%s» tiene %s sin unir.", ms.Title, countText(ms.OpenProposals, "propuesta abierta", "propuestas abiertas"))
		}
	}
	if strings.TrimSpace(rel.NotesMD) == "" {
		add("notes", CheckWarn, "No tiene notas escritas.")
	}
	return out
}

func countText(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
