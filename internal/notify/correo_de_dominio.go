package notify

// «Los avisos por correo de la organización solo salen a direcciones de sus dominios verificados»
// (organizations.mail_verified_domains_only). Se decide al enviar, con la dirección a la que iría el correo; lo retenido se
// queda en la web. A quien es miembro o tiene un rol allí se le retiene todo lo de la organización; a quien no, solo lo de
// sus proyectos que no son públicos.
//
// No se retiene lo que es de la cuenta y no de la organización: los avisos de seguridad (van por otro camino), sanciones,
// bloqueos, cambios de acceso, invitaciones por contestar y la petición de eliminar para siempre un texto propio.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// mailFence son las organizaciones cuyos avisos no pueden ir a una dirección.
type mailFence struct {
	orgs map[uuid.UUID]bool // valor: la cuenta es miembro o tiene un rol allí
	tied map[string]bool    // por nombre corto, solo aquellas con las que tiene ese vínculo
}

func (f mailFence) holds(org uuid.UUID, visibility string) bool {
	tied, ok := f.orgs[org]
	return ok && (tied || visibility != authz.VisPublic)
}

type mailFenceKey struct{}

// MailFenced dice si ctx lleva organizaciones retenidas: lo que se arme con él va a un correo.
func MailFenced(ctx context.Context) bool {
	_, ok := ctx.Value(mailFenceKey{}).(mailFence)
	return ok
}

// HeldFromMail dice si, en ese ctx, un proyecto de esa organización y visibilidad no puede salir por correo. Lo mira quien
// arma un resumen con varios proyectos (Resummarize), para dejar fuera solo lo retenido.
func HeldFromMail(ctx context.Context, org uuid.UUID, visibility string) bool {
	f, ok := ctx.Value(mailFenceKey{}).(mailFence)
	return ok && f.holds(org, visibility)
}

func (m *Mailer) fenceFor(ctx context.Context, user uuid.UUID, address string) (f mailFence, err error) {
	rows, err := m.Q.ListOrgsHoldingMail(ctx, store.ListOrgsHoldingMailParams{UserID: user, Address: address})
	if err != nil || len(rows) == 0 {
		return f, err
	}
	f.orgs, f.tied = map[uuid.UUID]bool{}, map[string]bool{}
	for _, r := range rows {
		f.orgs[r.ID] = r.Tied
		if r.Tied {
			f.tied[r.Slug] = true
		}
	}
	return f, nil
}

// heldByDomain dice si ese aviso no puede ir por correo a la dirección de f.
func (m *Mailer) heldByDomain(ctx context.Context, f mailFence, e entry) (bool, error) {
	if len(f.orgs) == 0 || e.account {
		return false, nil
	}
	if f.tied[e.orgSlug] {
		return true, nil
	}
	for _, id := range e.needs {
		p, err := m.Q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // lo descarta la comprobación del permiso
		} else if err != nil {
			return false, err
		}
		if f.holds(p.OrgID, p.Visibility) {
			return true, nil
		}
	}
	return false, nil
}
