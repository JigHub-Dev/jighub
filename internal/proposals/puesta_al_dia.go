package proposals

// Las cadenas al día solas. Cuando la de abajo entra o cambia, un trabajo de la cola (encolado en la misma transacción que lo
// guarda) recorre de abajo arriba todo lo que va encima. Decide por cómo está cada una, no por lo que pasó: repetirlo, o
// recuperarlo con el barrido, no hace nada de más. La que no se puede poner al día lo dice, y las de encima de ella también.
// Lo que la frena puede cambiar sin que cambie ella (le devuelven el permiso, se desarchiva el proyecto): se vuelve a probar
// con una espera que se dobla, hasta restackRetries veces, y solo se vuelve a avisar si el motivo es otro.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// RestackQueue deja encolada, dentro de tx, la puesta al día de lo que va encima de la #number.
type RestackQueue func(ctx context.Context, tx pgx.Tx, project uuid.UUID, number int) error

// SetRestackQueue dice cómo se encola. Sin cola no se pone nada al día solo.
func (s *Service) SetRestackQueue(f RestackQueue) { s.restacks = f }

// queueRestack encola en la transacción de ctx, la que guarda que la #number entró o cambió, si tiene algo encima.
func (s *Service) queueRestack(ctx context.Context, q store.Querier, p store.Project, number int) error {
	if s.restacks == nil {
		return nil
	}
	above, err := q.ListProposalsAbove(ctx, store.ListProposalsAboveParams{ProjectID: p.ID, BelowNumber: int32(number)})
	if err != nil || len(above) == 0 {
		return err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return errors.New("proposals: la puesta al día se encola dentro de una transacción") // idioma: no (interno)
	}
	return s.restacks(ctx, tx, p.ID, number)
}

// behind dice si la abierta pr se quedó atrás respecto a la de justo debajo.
func behind(pr, low Proposal) bool {
	switch low.State {
	case StateMerged:
		return pr.BaseTx < low.MergedTx
	case StateOpen:
		return low.Rev != pr.BelowRev
	}
	return false
}

// restackKey es la situación en la que no se pudo: su versión, la de la de abajo y su @N. ListChainsBehind la escribe igual.
func restackKey(pr, low Proposal) string {
	return fmt.Sprintf("%d/%d/%d", pr.Rev, low.Rev, low.MergedTx)
}

const (
	restackRetries  = 10 // intentos en una misma situación; después, solo si algo cambia
	restackFirstGap = 10 * time.Minute
	restackMaxGap   = 12 * time.Hour
)

// restackGap es lo que se espera tras el intento número tries, que falló.
func restackGap(tries int) time.Duration {
	return min(restackFirstGap<<min(max(tries-1, 0), restackRetries), restackMaxGap)
}

// restackFailed es por qué no se pudo poner pr al día tal como está ahora ("" si no consta).
func restackFailed(pr, low Proposal) string {
	if pr.restackFor != restackKey(pr, low) {
		return ""
	}
	return pr.restackWhy
}

// ChainsBehind son las propuestas con algo encima que se quedó atrás y que toca intentar: sin motivo apuntado, o con uno
// cuyo reintento ya venció. Es lo que mira el barrido.
func (s *Service) ChainsBehind(ctx context.Context) ([]store.ListChainsBehindRow, error) {
	return s.q.ListChainsBehind(ctx)
}

// RestackChain pone al día, de abajo arriba, todo lo que va encima de la #number. El error es pasajero y la cola lo reintenta;
// en el último intento (last) se deja dicho que no se pudo.
func (s *Service) RestackChain(ctx context.Context, p store.Project, number int, last bool) error {
	var retry []error
	// Cada una va sobre un número menor (proposals_cadena): no hay vueltas.
	for next := []int{number}; len(next) > 0; next = next[1:] {
		rows, err := s.q.ListProposalsAbove(ctx, store.ListProposalsAboveParams{ProjectID: p.ID, BelowNumber: int32(next[0])})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := s.restack(ctx, p, int(r.Number), last); err != nil {
				retry = append(retry, fmt.Errorf("#%d: %w", r.Number, err))
			}
			next = append(next, int(r.Number))
		}
	}
	return errors.Join(retry...)
}

// restack pone al día una que se quedó atrás, a nombre de quien la propuso, con su cuenta y nada más: lo que no podría subir
// hoy no se sube. Es «Poner al día» (rebase): si choca no se toca. La versión nueva pasa por las reglas de siempre.
func (s *Service) restack(ctx context.Context, p store.Project, number int, last bool) error {
	pr, err := s.Get(ctx, p, number)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || pr.State != StateOpen || pr.Below == 0 {
		return err
	}
	low, err := s.Get(ctx, p, pr.Below)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || !behind(pr, low) {
		return err
	}
	// Ya falló tal como está: solo se repite cuando toca.
	if restackFailed(pr, low) != "" && (pr.restackAgain.IsZero() || s.now().Before(pr.restackAgain)) {
		return nil
	}
	// En un proyecto que solo recibe no se sube nada ni se avisa de que falló: al desenlazarlo se vuelve a intentar.
	if s.TakesNew(ctx, p) != nil {
		return nil
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return err
	}
	verb := "cambió" // idioma: no (se guarda con la versión y el aviso)
	if low.State == StateMerged {
		verb = "entró" // idioma: no (se guarda con la versión y el aviso)
	}
	u, err := s.authorNow(ctx, p, row)
	if err == nil {
		actor := authz.ActorOf(u)
		_, err = s.rebase(authz.WithActor(ctx, func() authz.Actor { return actor }), p, u, number, pr.Rev,
			rebaseOpts{note: fmt.Sprintf("Puesta al día sola: %s #%d", verb, low.Number)}) // idioma: no (se guarda con la versión)
	}
	var moved *ErrVersionChanged
	var clash *ErrNeedsUpdate
	before := restackFailed(pr, low) // lo que ya consta de esta misma situación
	why := ""
	switch {
	case err == nil:
		return nil
	case errors.As(err, &moved): // cambió mientras se calculaba: se vuelve a mirar
		return err
	case transient(err) && !last:
		return err
	case errors.As(err, &clash), IsUserError(err):
		why = err.Error()
	case !last:
		return err
	default:
		slog.Warn("propuestas: no se pudo poner al día sola", "proyecto", p.Slug, "propuesta", number, "error", err)
		if why = before; why == "" { // un tropiezo al reintentar no es un motivo nuevo
			why = "no se pudo comprobar." // idioma: no (se guarda con la propuesta)
		}
	}
	now, err := s.Get(ctx, p, number)
	if err != nil || now.State != StateOpen || now.Rev != pr.Rev { // otro la movió entretanto
		return err
	}
	key := restackKey(pr, low)
	tries := 1
	if before != "" {
		tries = pr.restackTries + 1
	}
	var again pgtype.Timestamptz
	if tries < restackRetries {
		again = pgtype.Timestamptz{Time: s.now().Add(restackGap(tries)), Valid: true}
	}
	if err := s.q.SetProposalRestack(ctx, store.SetProposalRestackParams{ID: pr.ID, RestackFor: key, RestackWhy: why,
		RestackTries: int32(tries), RestackAgainAt: again}); err != nil {
		return err
	}
	if why == before { // ya está dicho en la conversación y avisado
		return nil
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), systemActor, "proposal_restack_failed", map[string]any{"below": low.Number, "reason": why})
	s.notifyAuthorIn(ctx, p, row, nil, systemActor.Name, func(ctx context.Context) string {
		what := textos.RevisionAvisoAbajoCambio
		if low.State == StateMerged {
			what = textos.RevisionAvisoAbajoEntro
		}
		return textos.RevisionPropuestasNoPudoPonerAlDia.T(ctx, low.Number, what.T(ctx))
	}, "cadena-"+key)
	s.changed(p, number)
	return nil
}

// stuckBelow dice qué frena por debajo de la de justo debajo: una que no se pudo poner al día, que va sobre una cerrada o que
// tiene cambios pedidos. lows va de la de justo debajo hacia abajo.
func (s *Service) stuckBelow(ctx context.Context, p store.Project, lows []Proposal) (string, error) {
	marks, err := s.ReviewMarks(ctx, p, lows)
	if err != nil {
		return "", err
	}
	var out []string
	for i, x := range lows {
		if x.State != StateOpen {
			continue
		}
		if i+1 < len(lows) {
			under := lows[i+1]
			if under.State == StateClosed {
				out = append(out, textos.RevisionPropuestasVaEncimaDeCerrada.T(ctx, x.Number, under.Number))
			} else if why := restackFailed(x, under); why != "" && behind(x, under) {
				out = append(out, textos.RevisionPropuestasNoSePusoAlDia.T(ctx, x.Number, why))
			}
		}
		if marks[x.ID] == VerdictChanges {
			out = append(out, textos.RevisionPropuestasTieneCambiosPedidos.T(ctx, x.Number))
		}
	}
	return strings.Join(out, " "), nil
}
