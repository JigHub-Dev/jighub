package web

import (
	"context"
	"log/slog"

	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// trunkByReview aplica al Tronco «revisión:x»: qué cambios siguen sin revisar, con reparos o revisados. Devuelve la búsqueda
// sin eso, los @N que cumplen (cruzados con only; nil si no hay filtro), por qué no se entiende y, si hay más de los que se
// miraron, el @N hasta el que no se llegó.
func (s *Server) trunkByReview(ctx context.Context, ref vbase.ProjectRef, st vbase.Status, to uint64, text string, only []int64) (rest string, txs []int64, problem string, cut uint64, err error) {
	rest, value, found := review.SplitQuery(text)
	if !found {
		return text, only, "", 0, nil
	}
	state, ok := review.FilterState(value)
	if !ok {
		return rest, []int64{}, "«revisión:» admite sin-revisar, con-reparos, revisado o reparos-resueltos.", 0, nil
	}
	s.refreshInline(ctx, ref.Project, st.Tip)
	if to == 0 || to > st.Tip {
		to = st.Tip
	}
	set, err := s.q.TrunkTxsByReview(ctx, store.TrunkTxsByReviewParams{ProjectID: ref.Project.ID, Upto: int64(to), Want: state, N: review.FilterWindow})
	if err != nil {
		return rest, nil, "", 0, err
	}
	if len(set) == review.FilterWindow {
		cut = uint64(set[len(set)-1]) - 1
	}
	in := append([]int64{}, set...) // vacío no es nil: ninguno cumple
	return rest, intersectTxs(only, in), "", cut, nil
}

// nextUnreviewed es el primer cambio anterior a tx sin ninguna revisión: por dónde seguir al acabar con este. Un fallo se
// anota y la página sale sin el enlace.
func (s *Server) nextUnreviewed(ctx context.Context, ref vbase.ProjectRef, tx uint64) uint64 {
	set, err := s.q.TrunkTxsByReview(ctx, store.TrunkTxsByReviewParams{ProjectID: ref.Project.ID, Upto: int64(tx) - 1, Want: "sin-revisar", N: 1})
	if err != nil {
		slog.WarnContext(ctx, "revisión: no se pudo buscar el siguiente sin revisar", "error", err)
		return 0
	}
	if len(set) == 0 {
		return 0
	}
	return uint64(set[0])
}
