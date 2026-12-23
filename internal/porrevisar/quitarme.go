package porrevisar

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Decline quita a actor de la revisión que le pidieron y no le toca: de la propuesta number o, con number en 0, del cambio @tx.
// Solo toca su propia petición: no hace falta más permiso que participar en el proyecto, que comprueba quien llama. removed es
// false si no tenía ninguna.
func Decline(ctx context.Context, q store.Querier, props *proposals.Service, reviews *review.Service, p store.Project, cp conv.Project,
	actor authz.Actor, by conv.Actor, number int, tx uint64) (removed bool, err error) {
	if number > 0 {
		return props.DropReview(ctx, p, number, actor.ID, actor)
	}
	rows, err := q.ListReviewRequests(ctx, store.ListReviewRequestsParams{ProjectID: p.ID, Tx: int64(tx)})
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		mine := r.RequestedUserID != nil && *r.RequestedUserID == actor.ID
		if r.State != "pending" || !mine {
			continue
		}
		if err := reviews.Withdraw(ctx, cp, r.ID, by); err != nil {
			return false, err
		}
		removed = true
	}
	return removed, nil
}
