package proposals

// Liberar el sitio de lo que uno paga en propuestas, también en proyectos ajenos: se borra el contenido subido, no la
// conversación. De una unida se borra lo que no entró (las versiones anteriores) y, si se pide aparte, la copia de lo que entró,
// que ya está en el tronco (purgadas.go); una abierta se retira primero. Nada se borra solo.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func crossPayer(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "propuestas: quien paga el contenido lo ve y lo libera aunque sea de un proyecto ajeno")
}

// Charged son las propuestas cuyo contenido pagan esa persona (nil: ninguna) o esas organizaciones.
func (s *Service) Charged(ctx context.Context, person *uuid.UUID, orgs []uuid.UUID) ([]store.ListChargedProposalsRow, error) {
	return s.q.ListChargedProposals(crossPayer(ctx), store.ListChargedProposalsParams{PersonID: person, OrgIds: orgs})
}

// ownedOrgs son las organizaciones de las que esa cuenta es dueña.
func (s *Service) ownedOrgs(ctx context.Context, user uuid.UUID) ([]uuid.UUID, error) {
	mine, err := s.q.ListOrgsForUser(ctx, user)
	var orgs []uuid.UUID
	for _, o := range mine {
		if o.Role == string(authz.RoleOwner) {
			orgs = append(orgs, o.ID)
		}
	}
	return orgs, err
}

// Purge borra el contenido que u paga (él o una organización suya) en esa propuesta. Lo que paga otro no se toca.
//
// Borra solo de una propuesta cerrada o unida, y lo comprueba con los dos cerrojos con los que se une y con la fila tomada:
// borrar mientras se une dejaría el código en el tronco y la propuesta vacía y sin autoría. De una unida no toca la versión que
// entró.
func (s *Service) Purge(ctx context.Context, u store.User, id uuid.UUID) error {
	return s.purge(ctx, u, id, false)
}

// PurgeEntered es Purge de una unida más la copia de la versión que entró: se quedan la conversación, las versiones, quién
// aprobó y unió, la lista de archivos y el @N, y el diff se rearma desde el tronco. Solo quien paga esa versión.
func (s *Service) PurgeEntered(ctx context.Context, u store.User, id uuid.UUID) error {
	return s.purge(ctx, u, id, true)
}

func (s *Service) purge(ctx context.Context, u store.User, id uuid.UUID, alsoEntered bool) error {
	orgs, err := s.ownedOrgs(ctx, u.ID)
	if err != nil {
		return err
	}
	all := crossPayer(ctx)
	mineHere := store.ListChargedRevisionsParams{ProposalID: id, PersonID: &u.ID, OrgIds: orgs}
	revs, err := s.q.ListChargedRevisions(all, mineHere)
	if err != nil {
		return err
	}
	if len(revs) == 0 {
		return ErrNotFound
	}
	row, err := s.q.GetProposalRow(all, id)
	if err != nil {
		return err
	}
	if alsoEntered && row.State != StateMerged { // lo confirmado era de una unida: aquí no se retira ni se borra nada
		return fail("La propuesta #%d no está unida: no se borró nada.", row.Number)
	}
	switch row.State {
	case StateMerged, StateClosed:
	default:
		p, err := s.q.GetProjectByID(all, row.ProjectID)
		if err != nil {
			return err
		}
		if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto, o ninguno
			return fail("La propuesta #%d sigue abierta y el enlace de su proyecto con jig está sin resolver: no se borró nada.", row.Number)
		}
		pctx := rls.WithOrg(ctx, p.OrgID)
		cur, err := s.Get(pctx, p, int(row.Number))
		if err != nil {
			return err
		}
		if !s.ActsForAuthor(pctx, u.ID, cur) {
			return fail("La propuesta #%d sigue abierta: ciérrala antes de borrar su contenido.", row.Number)
		}
		if err := s.Close(pctx, p, u, int(row.Number), ReasonAuthor, "Retirada para borrar su contenido y liberar espacio"); err != nil {
			return err
		}
	}
	// Después de Close, que toma el de la versión: en el mismo orden que Merge.
	mu := s.lockFor(id)
	mu.Lock()
	defer mu.Unlock()
	ver := s.versionLock(id)
	ver.Lock()
	defer ver.Unlock()
	// Esperar los cerrojos pudo tardar minutos y lo borrado no vuelve: sigue activa, y se relee de qué organizaciones es dueña.
	if err := s.still(ctx, u.ID, authz.UserRead, authz.UserRes(u.ID)); err != nil {
		return err
	}
	if mineHere.OrgIds, err = s.ownedOrgs(ctx, u.ID); err != nil {
		return err
	}
	var deleted, emptied int64
	err = s.inTx(all, func(all context.Context, q store.Querier) error {
		cur, err := q.GetProposalForUpdate(all, store.GetProposalForUpdateParams{ProjectID: row.ProjectID, Number: row.Number})
		if err != nil {
			return err
		}
		merged := cur.State == StateMerged
		var gone []purgados.Entry
		switch {
		case merged && row.State != StateMerged: // se unió mientras se pedía borrar: lo confirmado era otra cosa
			return fail("La propuesta #%d se unió mientras pedías borrar: no se borró nada. Míralo otra vez en Ajustes → Espacio.", cur.Number)
		case !merged && (cur.State != StateClosed || cur.PendingApproval != nil):
			return fail("La propuesta #%d no está cerrada: no se borró nada. Ciérrala y vuelve a borrar su contenido.", cur.Number)
		}
		revs, err := q.ListChargedRevisions(all, mineHere)
		if err != nil {
			return err
		}
		if len(revs) == 0 { // dejó de pagarlo mientras esperaba: sin esto se contestaba «borrado» sin borrar nada
			return fail("Ya no pagas nada de la propuesta #%d: no se borró su contenido. Míralo otra vez en Ajustes → Espacio.", cur.Number)
		}
		if merged {
			entered, err := q.GetProposalRevision(all, store.GetProposalRevisionParams{ProposalID: id, Rev: cur.Rev})
			if err != nil {
				return err
			}
			mineEntered := slices.Contains(revs, entered.ID)
			revs = slices.DeleteFunc(revs, func(r uuid.UUID) bool { return r == entered.ID })
			switch {
			case alsoEntered && !mineEntered:
				return fail("La versión de #%d que entró la paga otra cuenta: no se borró nada.", cur.Number)
			case !alsoEntered && len(revs) == 0:
				return fail("La propuesta #%d ya está unida: no queda nada de antes que borrar. La copia de lo que entró se borra aparte.", cur.Number)
			}
			if mineEntered {
				if err := q.ChargeEnteredChanges(all, entered.ID); err != nil {
					return err
				}
			}
			if alsoEntered {
				if emptied, err = q.PurgeEnteredContent(all, entered.ID); err != nil {
					return err
				}
				gone = append(gone, purgados.NewRow(purgados.Entered, row.ProjectID, entered.ID))
			}
		}
		if deleted, err = q.DeleteProposalContent(all, revs); err != nil {
			return err
		}
		if err := q.EmptyProposalRevisions(all, revs); err != nil {
			return err
		}
		for _, rev := range revs {
			gone = append(gone, purgados.NewRow(purgados.Content, row.ProjectID, rev))
		}
		return s.conv.Purged.Record(all, q, gone...) // lo último antes de confirmar
	})
	if err != nil || deleted+emptied == 0 { // repetir la petición no llena una conversación, que puede ser de un proyecto ajeno
		return err
	}
	// Queda en la conversación que ya no está, también en una unida.
	p, err := s.q.GetProjectByID(all, row.ProjectID)
	if err != nil {
		return err
	}
	pctx := rls.WithOrg(ctx, p.OrgID)
	_ = s.conv.RecordEvent(pctx, Subject(s.cp(pctx, p), int(row.Number)), convActor(u), "proposal_purged", map[string]any{"merged": row.State == StateMerged, "entered": emptied > 0})
	return nil
}
