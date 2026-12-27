package notify

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// CatAccount es lo que afecta a la propia cuenta (una sanción, su apelación, un bloqueo, un acceso dado, la propuesta de ser
// dueña): sale por correo siempre y no tiene baja. La asigna ListPendingEmail.
const CatAccount = "cuenta"

// sigueEnPie dice, al enviar, si un aviso sin proyecto todavía es cierto: el acceso que anuncia sigue dado, la propuesta sigue
// por contestar o quien lo recibe sigue siendo dueña de la organización donde se pide una aplicación. Los de un proyecto se
// comprueban por el permiso de lectura (entry.needs). Las invitaciones por contestar no se miran aquí.
func (m *Mailer) sigueEnPie(ctx context.Context, readers *Reader, user uuid.UUID, e entry) (bool, error) {
	var kind, rest string
	switch Kind(e.kind) {
	case KindAccess:
		dest, _ := strings.CutPrefix(e.subject, "acceso ")
		kind, rest, _ = strings.Cut(dest, ":")
	case KindAppRequest, KindVisibility:
		kind, rest, _ = strings.Cut(e.subject, ":")
	default:
		return true, nil
	}
	head, _, _ := strings.Cut(rest, ":")
	id, err := uuid.Parse(head)
	if err != nil {
		return true, nil
	}
	switch kind {
	case "proyecto":
		return readers.User(ctx, user, id)
	case "organizacion":
		_, err = m.Q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: id, UserID: user})
	case "duenos":
		_, err = m.Q.GetOwnerOffer(ctx, store.GetOwnerOfferParams{OrgID: id, UserID: user})
	case "tablero": // de antes: ya no hay a dónde llevar, así que no sale por correo
		return false, nil
	case "solicitud-app":
		role, rerr := m.Q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: id, UserID: user})
		if rerr == nil {
			return role == "owner", nil
		}
		err = rerr
	default:
		return true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
