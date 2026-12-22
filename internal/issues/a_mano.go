package issues

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// CierraAMano es el vínculo cuyo issue cerró una persona: sin esperar las pruebas, o porque el `fixes` no lo cerró solo.
const CierraAMano = "a_mano"

// Por qué un `fixes` se quedó en mención (issue_land_links.not_closed).
const (
	SinCuenta  = "sin_cuenta"  // no consta de qué cuenta es el cambio
	SinPermiso = "sin_permiso" // quien lo entró no puede cerrar ese issue
	DeGit      = "de_git"      // commit de git sin quien lo una: el correo del autor lo escribe cualquiera
)

// CloseForChange es «Cerrar como resuelto por @N»: quien puede cerrar el issue da por bueno un `fixes` que no lo cerró solo. Ata
// el cierre a ese cambio: si se revierte, el issue se reabre.
func (s *Service) CloseForChange(ctx context.Context, p conv.Project, number int, actor conv.Actor, landProject uuid.UUID, tx uint64) error {
	if err := s.Close(ctx, p, number, actor, Resolved, 0); err != nil {
		return err
	}
	i, err := s.Get(ctx, p, number)
	if err != nil || i.ClosedAt == nil {
		return err
	}
	return s.q.CloseNotClosedFix(ctx, store.CloseNotClosedFixParams{ProjectID: landProject, IssueProjectID: p.ID, IssueNumber: int32(number),
		Tx: int64(tx), AppliedAt: pgtype.Timestamptz{Time: *i.ClosedAt, Valid: true}})
}

// CloseWithoutTests es «Cerrar sin esperar las pruebas»: lo cierra actor como resuelto (para D36 es un cierre suyo) y ata ese
// cierre a los cambios que esperaban @verde: si uno se revierte, el issue se reabre. El vínculo guarda la hora del cierre, así que
// si después alguien lo reabre y lo vuelve a cerrar a mano, la reversión ya no lo toca.
func (s *Service) CloseWithoutTests(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	if err := s.Close(ctx, p, number, actor, Resolved, 0); err != nil {
		return err
	}
	i, err := s.Get(ctx, p, number)
	if err != nil || i.ClosedAt == nil {
		return err
	}
	links, err := s.q.ListIssueLandLinks(ctx, store.ListIssueLandLinksParams{IssueProjectID: p.ID, IssueNumber: int32(number)})
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.Rel != "fixes" || l.State != "pending" || l.RevertedBy != 0 || !EsperaVerde(l.CloseWhen) {
			continue
		}
		if err := s.q.MarkFixClosedByHand(ctx, store.MarkFixClosedByHandParams{ProjectID: l.ProjectID, IssueProjectID: l.IssueProjectID,
			IssueNumber: l.IssueNumber, Tx: l.Tx, Rel: l.Rel, AppliedAt: pgtype.Timestamptz{Time: *i.ClosedAt, Valid: true}}); err != nil {
			return err
		}
	}
	return nil
}
