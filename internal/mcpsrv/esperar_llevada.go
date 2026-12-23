package mcpsrv

// wait_for con for=backport es «jh esperar llevada»: aguarda a que lo que se pidió llevar a troncos de versión entre o falle. Lo
// decide internal/espera y se lee con los permisos de la propuesta.

import (
	"context"
	"time"

	"jighub/internal/espera"
)

// lentoLlevada es cada cuánto se vuelve a mirar lo que no depende de un trabajo en marcha.
const lentoLlevada = time.Minute

func (s *session) watchBackport(path, trunk string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x espera.Llevada
		if err := s.read(ctx, path+"/backports", &x); err != nil {
			return sight{}, err
		}
		if x.Proposal == 0 {
			return sight{}, errNotUnderstood
		}
		var pr espera.PropuestaAbierta
		if x.MergedTx == 0 {
			if err := s.read(ctx, path, &pr); err != nil {
				return sight{}, err
			}
		}
		r, why := espera.Llevado(x, trunk, pr.State == "closed")
		// Sin unir y atascada, lo pedido se quedaría esperando.
		if r.Falta != "" && x.MergedTx == 0 {
			var missing struct {
				Items []espera.Punto `json:"items"`
			}
			if err := s.read(ctx, path+"/missing", &missing); err != nil {
				return sight{}, err
			}
			var reviews struct {
				Verdicts []espera.Opinion `json:"verdicts"`
			}
			if err := s.read(ctx, path+"/verdicts", &reviews); err != nil {
				return sight{}, err
			}
			if stuck := espera.Atasco(pr, missing.Items, reviews.Verdicts); stuck.Imposible != "" {
				r, why = stuck, stuck.Motivo
			}
		}
		v := sight{done: r.Hecho, failed: r.Imposible, pending: r.Falta, reason: why}
		if r.Ajeno != "" {
			v.detail = []string{r.Ajeno}
		}
		if r.Falta != "" && (x.MergedTx == 0 || r.Ajeno != "") {
			v.pace = lentoLlevada
		}
		return v, nil
	}
}
