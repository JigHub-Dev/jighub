package esperapormi

// Las propuestas propias que esperan por quien las subió: le pidieron cambios, chocan con el tronco o no pasan la
// verificación. Sin esto, la persona de fuera a la que le toca mover ficha veía su lista vacía.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

const (
	KindFix    = "pide_cambios" // te pidieron cambios en tu propuesta y no has subido otra versión
	KindClash  = "choca"        // tu propuesta ya no entra limpia en el tronco
	KindFailed = "no_pasa"      // tu propuesta no pasó la verificación
)

// ownMost son las propuestas propias que se miran: cada «pido cambios» cuesta comprobar si pesa.
const ownMost = 50

// mine son las propuestas de actor (o de un agente del que responde) que esperan por él. Cada una sale una vez: primero el
// «pido cambios», que ya pide otra versión.
func (s Service) mine(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project) ([]porrevisar.Item, error) {
	if !actor.IsHuman() || s.Props == nil || len(byID) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	rows, err := s.Q.ListOwnProposalsAsking(ctx, store.ListOwnProposalsAskingParams{Projects: ids, Me: actor.ID, Most: ownMost})
	if err != nil {
		return nil, err
	}
	var out []porrevisar.Item
	for _, r := range rows {
		it := porrevisar.Item{Project: r.ProjectID, Number: int(r.Number), Rev: int(r.Rev), Title: claves.Redact(r.Title), Since: r.UpdatedAt.Time}
		if r.Changes {
			who, err := s.asksChanges(ctx, byID[r.ProjectID], int(r.Number))
			if err != nil {
				return nil, err
			}
			if who != "" {
				it.Kind, it.Author = KindFix, who
			}
		}
		switch {
		case it.Kind != "":
		case r.Clash:
			it.Kind = KindClash
		case r.Failed:
			it.Kind = KindFailed
		default:
			continue // el «pido cambios» no pesa y nada falla
		}
		out = append(out, it)
	}
	return out, nil
}

// asksChanges es quién pide cambios, de los que pesan (como en la página de la propuesta); vacío, nadie.
func (s Service) asksChanges(ctx context.Context, p store.Project, number int) (string, error) {
	pr, err := s.Props.Get(ctx, p, number)
	if err != nil {
		return "", err
	}
	st, err := s.Props.ReviewState(ctx, p, pr)
	if err != nil || len(st.Blocking) == 0 {
		return "", err
	}
	return st.Blocking[0], nil
}
