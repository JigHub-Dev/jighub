package proposals

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Unir a mano con cambios pedidos, donde el proyecto no exige visto bueno: se puede, pero solo una persona, diciendo por qué
// (WithOverride). El motivo queda en la conversación y se avisa a quienes los pidieron. La regla se mira en reviewGate, por donde
// pasa toda unión; «Unir cuando pase» no la salta nunca (ReviewState.Missing).

// MaxOverrideReason es el largo del motivo para unir por encima de cambios pedidos.
const MaxOverrideReason = 500

type overrideKey struct{}

// WithOverride pone en ctx el motivo con el que quien une pasa por encima de los cambios pedidos.
func WithOverride(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, overrideKey{}, strings.TrimSpace(reason))
}

func overrideReason(ctx context.Context) string {
	r, _ := ctx.Value(overrideKey{}).(string)
	return r
}

// ErrChangesRequested es la unión que no se hizo porque hay cambios pedidos y no vino el motivo.
type ErrChangesRequested struct {
	Who []string // handles de quienes los pidieron
}

func (e *ErrChangesRequested) Error() string {
	return "Hay cambios pedidos por " + handles(e.Who) + ". Para unirla igualmente hace falta decir por qué (en la API, `override_reason`; en jh, --motivo). No se unió."
}

// Unwrap la deja pasar por IsUserError.
func (e *ErrChangesRequested) Unwrap() error { return fail("%s", e.Error()) }

func handles(who []string) string {
	out := make([]string, len(who))
	for i, h := range who {
		out[i] = "@" + h
	}
	return strings.Join(out, ", ")
}

// overridable son los cambios pedidos vigentes por encima de los que merger quiere unir; error si no puede.
func overridable(ctx context.Context, merger store.User, st ReviewState) ([]Verdict, error) {
	var over []Verdict
	var who []string
	for _, v := range st.Standing {
		if v.Counts && v.Verdict == VerdictChanges {
			over, who = append(over, v), append(who, v.Handle)
		}
	}
	if len(over) == 0 {
		return nil, nil
	}
	if merger.Kind == "agent" {
		return nil, fail("Hay cambios pedidos por %s: un agente no puede unir por encima de ellos, tampoco con motivo. No se unió.", handles(who))
	}
	switch n := utf8.RuneCountInString(overrideReason(ctx)); {
	case n == 0:
		return nil, &ErrChangesRequested{Who: who}
	case n > MaxOverrideReason:
		return nil, fail("El motivo no puede pasar de %d caracteres. No se unió.", MaxOverrideReason)
	}
	return over, nil
}

// tellOverride deja el motivo en la conversación y avisa a quienes habían pedido cambios.
func (s *Service) tellOverride(ctx context.Context, p store.Project, pr Proposal, merger store.User, over []Verdict) {
	reason := overrideReason(ctx)
	who := make([]string, len(over))
	for i, v := range over {
		who[i] = v.Handle
	}
	if err := s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), pr.Number), convActor(merger), "proposal_merge_override",
		map[string]any{"who": handles(who), "version": pr.Rev, "reason": reason}); err != nil {
		slog.Error("propuestas: no se pudo apuntar el motivo de unir con cambios pedidos", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
	}
	if s.hub == nil {
		return
	}
	for _, v := range over {
		t := s.answersFor(ctx, v.ReviewerID)
		ev := notify.Event{
			Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: merger.Handle, Subject: subjectOf(int32(pr.Number)),
			Title: "@" + merger.Handle + " unió #" + strconv.Itoa(pr.Number) + " aunque había cambios pedidos", Body: excerpt(reason, 200),
			Href: s.Href(ctx, p, pr.Number), Key: "propuesta:" + p.ID.String() + ":unida-con-cambios-pedidos:" + v.ID.String(),
			Data: map[string]any{"number": pr.Number}, Except: []uuid.UUID{merger.ID}, Mail: notify.CatReview,
		}
		// El motivo es texto suelto de otra persona: va con los mismos límites que un comentario suyo.
		mail, text, err := s.conv.Allowance(ctx, merger.ID, t, p.ID)
		if err != nil {
			continue
		}
		if !mail {
			ev.Mail = ""
		}
		if !text {
			ev.Body = ""
		}
		s.publish(ctx, &merger.ID, ev)
	}
}
