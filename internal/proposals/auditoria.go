package proposals

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// mergeEvent es la línea de auditoría de una propuesta que entró en el tronco: quién la unió, cuál y con qué @N. Nunca el
// título ni el contenido. approval es la aprobación de zona que la retuvo; vacía si entró en la petición de quien unió.
func mergeEvent(ctx context.Context, action string, p store.Project, merger store.User, number int, tx uint64, approval string) audit.Event {
	who, ip := authz.ActorOf(merger), ""
	// Con aprobación anota Reconcile: el actor y la dirección de ctx, si los hay, son de quien disparó la pasada.
	if approval == "" {
		ip = audit.IPFrom(ctx)
		if a, ok := authz.ActorFrom(ctx); ok && a.ID == merger.ID { // con el token con el que vino
			who = a
		}
	}
	return audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.Slug, IP: ip,
		Detail: map[string]any{"proyecto": p.Slug, "propuesta": number, "tx": tx}}.By(who)
}

// markMerged marca la propuesta como unida y escribe ev en la misma transacción: no hay marca sin su línea. MergeProposal solo
// toca la propuesta abierta, así que repetir la marca (Reconcile) no la anota dos veces.
func (s *Service) markMerged(ctx context.Context, p store.Project, arg store.MergeProposalParams, ev audit.Event) (row store.Proposal, err error) {
	err = s.inTx(rls.WithOrg(ctx, p.OrgID), func(in context.Context, q store.Querier) error {
		if row, err = q.MergeProposal(in, arg); err != nil {
			return err
		}
		if err := audit.Write(in, q, ev); err != nil {
			return err
		}
		return s.queueRestack(in, q, p, int(arg.Number)) // puesta_al_dia.go
	})
	return row, err
}

// auditUnmarked anota la unión que jig hizo y cuya marca falló (markErr), sin dar la propuesta por unida. La unión directa y la
// del injerto no tienen quien repita la marca: esta línea es la única que queda de ellas.
func (s *Service) auditUnmarked(ctx context.Context, p store.Project, merger store.User, number int, tx uint64, approval string, markErr error) {
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err == nil && row.MergedTx != nil && *row.MergedTx == int64(tx) {
		return // marcada con este @N: su línea entró con la marca
	}
	if approval != "" && !errors.Is(markErr, pgx.ErrNoRows) {
		return // sigue pendiente: Reconcile repite la marca, con su línea
	}
	audit.New(s.q).Log(rls.WithOrg(ctx, p.OrgID), mergeEvent(ctx, audit.ProposalLandedUnmarked, p, merger, number, tx, approval))
}
