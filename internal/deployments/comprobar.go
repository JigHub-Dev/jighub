package deployments

// Preguntar antes de pedir: qué pasaría si se pidiera @N en un entorno. No apunta nada ni avisa a nadie; las condiciones son
// las de pedir (deployments.go) y las de empezar (espera.go).

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Check es la respuesta.
type Check struct {
	Environment string
	Tx          uint64
	Refused     []string // por qué el pedido se negaría; vacío si se admitiría
	Approvals   int      // vistos buenos que haría falta; 0 si ninguno
	Waiting     string   // por qué no podría empezar todavía, aun autorizado
	ReadyAt     time.Time
	Retires     bool // es anterior a lo puesto: lo decide una persona
}

// Check mira qué pasaría al pedir tx en ese entorno.
func (s *Service) Check(ctx context.Context, p store.Project, who Who, name string, tx uint64) (Check, error) {
	env, err := s.Environment(ctx, p, name)
	if err != nil {
		return Check{}, err
	}
	out := Check{Environment: env.Name, Tx: tx, Refused: []string{}}
	if tx == 0 || tx > 1<<62 {
		return Check{}, atField(textos.EntregaAConTexto(invalid("%s", textos.EntregaAIndicaTx.En(idioma.ES)), textos.EntregaAIndicaTx), badTx)
	}
	// refuse anota una negativa de las reglas; un fallo de verdad se devuelve.
	refuse := func(err error) error {
		var e *Error
		if errors.As(err, &e) {
			out.Refused = append(out.Refused, e.Msg)
			return nil
		}
		return err
	}
	if err := refuse(s.canDeploy(ctx, p, env, who)); err != nil {
		return Check{}, err
	}
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); errors.Is(err, pgx.ErrNoRows) {
		return Check{}, atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaANoEnPrincipal.T(ctx, tx) }), badTx)
	} else if err != nil {
		return Check{}, err
	}
	if env.VerifiedOnly {
		if err := refuse(s.checkVerified(ctx, p, env.Name, tx)); err != nil {
			return Check{}, err
		}
	}
	if err := refuse(s.checkPromotion(ctx, p, env, who, tx)); err != nil {
		return Check{}, err
	}
	floor, err := floorOf(ctx, s.q, p, env.Name)
	if err != nil {
		return Check{}, err
	}
	out.Retires = tx < floor
	if env.NeedsApproval || out.Retires && !withSession(who) {
		out.Approvals = env.Required()
	}
	virtual := Deployment{State: StateAuthorized, Tx: tx}
	if env.WaitMinutes > 0 && !out.Retires {
		virtual.NotBefore = s.now().Add(time.Duration(env.WaitMinutes) * time.Minute)
	}
	if !out.Retires {
		h, err := s.Holding(ctx, p, env, virtual)
		if err != nil {
			return Check{}, err
		}
		if h != nil {
			out.Waiting, out.ReadyAt = h.Reason, h.Until
		}
	}
	return out, nil
}
