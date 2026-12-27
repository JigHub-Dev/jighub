package conv

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/store"
)

// originHops es cuántos traslados hacia atrás se siguen buscando las conversiones de un issue.
const originHops = 8

// IssueDiscussions son las discusiones ligadas al issue o a los issues de los que llegó por traslado: became, en la que se
// convirtió; born, de la que salió. nil si no hay. Cada traslado crea otro issue con el mismo texto, así que una conversión
// hecha antes de trasladarlo sigue contando.
func IssueDiscussions(ctx context.Context, q store.Querier, project uuid.UUID, number int32) (became, born *store.Discussion, err error) {
	for hop := 0; hop <= originHops; hop++ {
		var from store.GetIssueTransferToRow
		moved := false
		err := db.Juntas(ctx,
			func(ctx context.Context) error {
				if became != nil {
					return nil
				}
				d, err := q.DiscussionFromIssue(ctx, store.DiscussionFromIssueParams{ProjectID: project, Issue: number})
				if err == nil {
					became = &d
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				return nil
			},
			func(ctx context.Context) error {
				if born != nil {
					return nil
				}
				d, err := q.DiscussionByConvertedIssue(ctx, store.DiscussionByConvertedIssueParams{ProjectID: project, Issue: number})
				if err == nil {
					born = &d
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				return nil
			},
			func(ctx context.Context) (err error) {
				from, err = q.GetIssueTransferTo(ctx, store.GetIssueTransferToParams{ToProjectID: project, ToNumber: number})
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				moved = err == nil
				return err
			},
		)
		if err != nil {
			return nil, nil, err
		}
		if !moved {
			break
		}
		project, number = from.FromProjectID, from.FromNumber
	}
	return became, born, nil
}

// OpenCopyIn es OpenIn para un texto que ya estaba escrito en otro sujeto (un issue convertido en discusión): a quien estaba
// mencionado ya se le avisó allí y no recibe otro aviso.
func (s *Service) OpenCopyIn(ctx context.Context, q *store.Queries, sub Subject, actor Actor, o Opening) error {
	prev := map[string]bool{}
	if o.body != "" {
		var err error
		if prev, err = o.refs.set(o.body); err != nil {
			return err
		}
	}
	return s.openIn(ctx, q, sub, actor, o, prev)
}
