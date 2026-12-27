package releases

// Antes de publicar: lo que conviene mirar de un borrador (verde, incidente, lo revertido que lleva, el hito de la versión y
// las notas) y, de una publicada, si su hito sigue abierto; de las dos, si salen del tronco de una versión, lo que hace falta
// para seguir arreglándolas (mantener.go). Solo avisa: nada de esto impide publicar. El hito de una versión es
// el que se llama como su etiqueta, con o sin la «v».

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/textos"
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
	Text  string `json:"text"`  // en español, como lo da la API
	dice  textos.EntregaAFrase
}

// TextIn es Text en el idioma de ctx, para la web. Los puntos sin traducción salen como están.
func (c ReadyCheck) TextIn(ctx context.Context) string {
	if c.dice == nil {
		return c.Text
	}
	return c.dice(ctx)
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
	say := func(code, state string, f textos.EntregaAFrase) {
		out.Checks = append(out.Checks, ReadyCheck{Code: code, State: state, Text: f.ES(), dice: f})
	}
	if !rel.Draft {
		maintenance(say, rel, line)
		if ms != nil && ms.State == "open" {
			say("milestone", CheckWarn, func(ctx context.Context) string {
				return textos.EntregaAHitoSigueAbierto.T(ctx, ms.Title, textos.EntregaAIssuesAbiertas.T(ctx, ms.Open))
			})
		}
		return out
	}
	ref, at := rel.Ref(), func(tx uint64) string { return TxRef(rel.Trunk, tx) }
	switch {
	case !line.Known:
		say("green", CheckInfo, func(ctx context.Context) string { return textos.EntregaANoSePreguntoJig.T(ctx, ref) })
	case line.GreenFull > 0 && rel.Tx <= line.GreenFull:
		say("green", CheckOK, func(ctx context.Context) string { return textos.EntregaAVerdeCompleto.T(ctx, at(line.GreenFull), ref) })
	case line.Green > 0 && rel.Tx <= line.Green:
		say("green", CheckOK, func(ctx context.Context) string { return textos.EntregaAVerdeRapido.T(ctx, at(line.Green), ref) })
	case line.Green > 0:
		say("green", CheckWarn, func(ctx context.Context) string { return textos.EntregaAAunNoVerificado.T(ctx, ref, at(line.Green)) })
	default:
		say("green", CheckWarn, func(ctx context.Context) string { return textos.EntregaASinVerde.T(ctx, ref, TrunkName(rel.Trunk)) })
	}
	if line.Incident {
		say("incident", CheckWarn, func(ctx context.Context) string { return textos.EntregaAIncidenteAbierto.T(ctx, TrunkName(rel.Trunk)) })
	}
	var bad []uint64
	for tx, by := range line.Reverts {
		if tx <= rel.Tx && by > rel.Tx {
			bad = append(bad, tx)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		say("reverted", CheckWarn, func(ctx context.Context) string {
			names := make([]string, 0, maxReverted)
			for _, tx := range bad[max(0, len(bad)-maxReverted):] {
				names = append(names, textos.EntregaARevertidoEn.T(ctx, tx, line.Reverts[tx]))
			}
			return textos.EntregaALlevaRevertidos.T(ctx, textos.EntregaACambiosN.T(ctx, len(bad)), ref, strings.Join(names, ", "))
		})
	}
	maintenance(say, rel, line)
	if ms != nil {
		switch {
		case ms.Open > 0:
			say("milestone", CheckWarn, func(ctx context.Context) string {
				return textos.EntregaAHitoConAbiertas.T(ctx, ms.Title, textos.EntregaAIssuesAbiertas.T(ctx, ms.Open), ms.Closed)
			})
		default:
			say("milestone", CheckOK, func(ctx context.Context) string { return textos.EntregaAHitoSinAbiertas.T(ctx, ms.Title, ms.Closed) })
		}
		if ms.OpenProposals > 0 {
			say("proposals", CheckWarn, func(ctx context.Context) string {
				return textos.EntregaAHitoSinUnir.T(ctx, ms.Title, textos.EntregaAPropuestasN.T(ctx, ms.OpenProposals))
			})
		}
	}
	if strings.TrimSpace(rel.NotesMD) == "" {
		say("notes", CheckWarn, textos.EntregaASinNotas.T)
	}
	return out
}
