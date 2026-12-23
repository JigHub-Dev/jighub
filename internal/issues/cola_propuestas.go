package issues

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Un reclamo vencido cuya propuesta está en revisión no caduca (docs/diseno/COLA-DE-AGENTES.md): quien lo tiene ya entregó y
// espera a otra persona, y repartirlo otra vez sería hacer el mismo trabajo dos veces.

// ProposalStaleDays son los días sin actividad tras los que una propuesta está parada, si el proyecto no dice otra cosa
// (proposals.DefaultStaleDays).
const ProposalStaleDays = 30

// queueMergeGrace es lo que se espera, tras unirse la propuesta, a que su `fixes` quede apuntado o el issue se cierre.
const queueMergeGrace = 10 * time.Minute

// queueProposal mira las propuestas con «fixes» de quien tiene el reclamo vencido r. keep es hasta cuándo sigue siendo suyo,
// como mucho otro plazo (cero: caduca); why, qué pasó con la más nueva, para el intento que queda ("" si no tiene ninguna).
func (s *Service) queueProposal(ctx context.Context, q *store.Queries, p conv.Project, r store.QueueExpiredRow, now time.Time, lease time.Duration) (keep time.Time, why string, err error) {
	if r.HolderUser == nil {
		return keep, "", nil
	}
	rows, err := q.QueueHolderProposals(ctx, store.QueueHolderProposalsParams{ProjectID: p.ID, HolderUser: *r.HolderUser, Holder: r.Holder, TakenAt: r.TakenAt})
	if err != nil || len(rows) == 0 {
		return keep, "", err
	}
	days := ProposalStaleDays
	switch set, err := q.GetProposalSettings(ctx, p.ID); {
	case err == nil:
		days = int(set.StaleDays)
	case !errors.Is(err, pgx.ErrNoRows):
		return keep, "", err
	}
	for _, pr := range rows {
		fixes, err := s.proposalFixes(ctx, q, p, int(pr.Number), pr.Title, int(r.Number))
		if err != nil {
			return time.Time{}, "", err
		}
		if !fixes {
			continue
		}
		var until time.Time
		var lost string
		switch pr.State {
		case "open":
			until = pr.AliveAt.Time.Add(time.Duration(days) * 24 * time.Hour)
			lost = fmt.Sprintf("caducó: su propuesta #%d lleva %d días sin que otra persona la mire", pr.Number, days)
		case "merged":
			until = pr.MergedAt.Time.Add(queueMergeGrace)
			lost = fmt.Sprintf("caducó: su propuesta #%d entró sin cerrar el issue", pr.Number)
		default:
			lost = fmt.Sprintf("caducó: su propuesta #%d se cerró sin entrar", pr.Number)
		}
		if why == "" {
			why = lost
		}
		if until.After(now) && until.After(keep) {
			keep = until
		}
	}
	if keep.After(now.Add(lease)) {
		keep = now.Add(lease)
	}
	return keep, why, nil
}

// proposalFixes dice si el título o la descripción de la propuesta piden cerrar el issue `issue` de su mismo proyecto: lo mismo
// que se le enseña a quien une (proposals.MergeText y Cierres).
func (s *Service) proposalFixes(ctx context.Context, q *store.Queries, p conv.Project, number int, title string, issue int) (bool, error) {
	sub := proposalSubject(p, number)
	body, err := q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	text := title + "\n\n" + body
	old, err := s.formerNames(ctx, p, text)
	if err != nil {
		return false, fmt.Errorf("cola: propuesta #%d: %w", number, err)
	}
	for _, m := range Mentions(text, p.Slug, p.OrgSlug, old) {
		if m.Fixes && m.Project == "" && m.Number == issue {
			return true, nil
		}
	}
	return false, nil
}
