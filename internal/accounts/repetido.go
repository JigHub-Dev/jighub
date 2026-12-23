package accounts

// Antispam: el mismo texto con enlaces pegado una y otra vez. Los topes por hora (escritura.go) dejan pegar un anuncio decenas de
// veces; esto lo corta antes, solo a quien no tiene rol en el proyecto y solo para textos con enlaces, que es como llega el spam
// («+1», «hecho» y demás se repiten sin problema).

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// RepeatedLinksPerDay es cuántas veces en 24 horas puede escribir una cuenta (con sus agentes) el mismo texto con enlaces.
const RepeatedLinksPerDay = 3

var _ conv.Repeater = (*TextLimit)(nil)

func hasLink(body string) bool {
	b := strings.ToLower(body)
	return strings.Contains(b, "http://") || strings.Contains(b, "https://") || strings.Contains(b, "www.")
}

// Repeated niega (KindRate) el texto con enlaces que la cuenta de by ya escribió RepeatedLinksPerDay veces en las últimas 24 horas.
func (l *TextLimit) Repeated(ctx context.Context, q *store.Queries, project, by uuid.UUID, body string) error {
	if project == uuid.Nil || !hasLink(body) {
		return nil
	}
	account, limited, err := quotaSubject(ctx, q, by)
	if err != nil || !limited {
		return err
	}
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return err
	}
	if l.HasRole != nil && l.HasRole(ctx, u, project) {
		return nil
	}
	n, err := q.CountSameCommentsOfAccount(ctx, store.CountSameCommentsOfAccountParams{
		Body: body, Since: pgtype.Timestamptz{Time: l.now().Add(-dailyWindow), Valid: true}, Account: account})
	if err != nil {
		return err
	}
	if n < RepeatedLinksPerDay {
		return nil
	}
	return &Error{Kind: KindRate, Retry: time.Hour, Msg: fmt.Sprintf("Ya escribiste este mismo texto con enlaces %d veces en 24 horas (lo de tus agentes cuenta). "+
		"Cambia el texto para que hable de esta conversación.", RepeatedLinksPerDay)}
}
