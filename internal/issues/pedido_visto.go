package issues

// «Dar por visto» un pedido: quién vio qué cambios. Es personal y no es una revisión (sobre lo propio no hay visto bueno, pero sí
// se puede dar por visto). Lo que entra después, también una reversión, no tiene marca y vuelve a quedar por ver.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// fillSeen pone Seen según lo que viewer (uuid.Nil: nadie) dio por visto. Una reversión posterior a lo visto es nueva: el
// cambio vuelve a quedar por ver. Todos los grupos se preguntan de una vez.
func (s *Service) fillSeen(ctx context.Context, viewer uuid.UUID, groups ...[]PedidoChange) error {
	var ids []uuid.UUID
	var txs []int64
	for _, changes := range groups {
		for _, c := range changes {
			if !slices.Contains(ids, c.Project.ID) {
				ids = append(ids, c.Project.ID)
			}
			txs = append(txs, int64(c.Tx))
			if c.RevertedBy != 0 {
				txs = append(txs, int64(c.RevertedBy))
			}
		}
	}
	if viewer == uuid.Nil || len(txs) == 0 {
		return nil
	}
	rows, err := s.q.SeenChanges(ctx, store.SeenChangesParams{UserID: viewer, ProjectIds: ids, Txs: txs})
	if err != nil {
		return err
	}
	seen := map[costChange]bool{}
	for _, r := range rows {
		seen[costChange{r.ProjectID, r.Tx}] = true
	}
	for _, changes := range groups {
		for i := range changes {
			c := &changes[i]
			c.Seen = seen[costChange{c.Project.ID, int64(c.Tx)}] && (c.RevertedBy == 0 || seen[costChange{c.Project.ID, int64(c.RevertedBy)}])
		}
	}
	return nil
}

// CountUnseen son cuántos de changes no dio viewer por vistos.
func (s *Service) CountUnseen(ctx context.Context, viewer uuid.UUID, changes []PedidoChange) (n int, err error) {
	changes = slices.Clone(changes)
	if err := s.fillSeen(ctx, viewer, changes); err != nil {
		return 0, err
	}
	for _, c := range changes {
		if !c.Seen {
			n++
		}
	}
	return n, nil
}

// MarkChangesSeen da por vistos, con sus reversiones, los changes que se leen desde el proyecto own (los demás ni se marcan ni se
// cuentan) y devuelve cuántos estaban por ver. Vale para cualquier selección de cambios: de cada uno bastan Project.ID, Tx y
// RevertedBy. No es un visto bueno. Que viewer pueda dar por visto en own lo comprueba quien llama.
func (s *Service) MarkChangesSeen(ctx context.Context, own, viewer uuid.UUID, changes []PedidoChange) (marked int, err error) {
	changes = slices.DeleteFunc(slices.Clone(changes), func(c PedidoChange) bool { return !conv.CanRead(ctx, own, c.Project.ID) })
	if err := s.fillSeen(ctx, viewer, changes); err != nil {
		return 0, err
	}
	unseen := map[costChange]bool{}
	byProject := map[uuid.UUID][]int64{}
	for _, c := range changes {
		if c.Seen {
			continue
		}
		unseen[costChange{c.Project.ID, int64(c.Tx)}] = true
		byProject[c.Project.ID] = append(byProject[c.Project.ID], int64(c.Tx))
		if c.RevertedBy != 0 {
			byProject[c.Project.ID] = append(byProject[c.Project.ID], int64(c.RevertedBy))
		}
	}
	if len(unseen) == 0 {
		return 0, nil
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for project, txs := range byProject {
			if err := q.MarkChangesSeen(ctx, store.MarkChangesSeenParams{UserID: viewer, ProjectID: project, Txs: txs}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(unseen), nil
}

// Cómo quedó verificado un cambio.
const (
	VerifiedGreen    = "green"
	VerifiedPending  = "pending"
	VerifiedSuspect  = "suspect"
	VerifiedReverted = "reverted"
	VerifiedOff      = "off"      // el proyecto no prueba
	VerifiedDeclared = "declared" // subido desde otro jig: ni probado aquí ni pendiente
)

// ChangeVerification dice cómo quedó el @N @tx según el verificador de jig. revertTx es la reversión que sigue puesta (0: ninguna).
func ChangeVerification(v jigd.VerifyFull, tx, revertTx uint64, declared bool) string {
	switch {
	case revertTx > 0:
		return VerifiedReverted
	case declared: // antes que el verde: lo declarado nunca sale como probado
		return VerifiedDeclared
	case !v.Enabled:
		return VerifiedOff
	case v.Green != nil && v.Green.Tx >= tx:
		return VerifiedGreen
	}
	if in := v.Incident; in != nil {
		for _, s := range in.Suspects {
			if s == tx {
				return VerifiedSuspect
			}
		}
	}
	for _, h := range v.Held {
		if h.Tx == tx && h.StillRed {
			return VerifiedSuspect
		}
	}
	return VerifiedPending
}
