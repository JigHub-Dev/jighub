package accounts

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Espacio personal y límite de organizaciones gratis (docs/CUENTAS-Y-PERMISOS.md, «Espacio personal y límite»). Los topes
// del plan gratis son por organización: sin un límite por persona se multiplican creando organizaciones.

// checkNewOrg decide, dentro de la transacción del alta, si la persona puede crear una organización más con ese nombre.
// Quien administra la instalación no tiene límite.
func (s *Service) checkNewOrg(ctx context.Context, q *store.Queries, actor authz.Actor, slug string) error {
	if actor.Admin {
		return nil
	}
	// El nombre propio vale; uno ajeno, reservado o que se le parezca, no.
	if slug != actor.Handle {
		if _, err := q.GetOrgBySlug(ctx, slug); err == nil {
			return conflict("Ya existe una organización llamada «%s».", slug)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := CheckNewHandle(ctx, q, slug); err != nil {
			return err
		}
	}
	if s.FreeOrgs <= 0 {
		return nil
	}
	if err := q.LockOrgCreator(ctx, actor.ID); err != nil {
		return err
	}
	n, err := q.CountFreeOrgsCreatedBy(ctx, actor.ID)
	if err != nil {
		return err
	}
	if int(n) >= s.FreeOrgs {
		if s.FreeOrgs == 1 {
			return conflict("Ya tienes una organización gratis, que es el máximo por persona además de tu espacio personal. No es cuestión de esperar; las de pago no cuentan.")
		}
		return conflict("Ya tienes %d organizaciones gratis, que es el máximo por persona además de tu espacio personal. No es cuestión de esperar; las de pago no cuentan.", s.FreeOrgs)
	}
	return nil
}

// CreatePersonalSpace crea el espacio de una cuenta nueva: una organización privada con su mismo nombre, de la que es la
// única dueña. No hace nada si las personas no pueden crear organizaciones en esta instalación.
func (s *Service) CreatePersonalSpace(ctx context.Context, u store.User, ip string) error {
	if !s.OpenOrgCreation || u.Kind == "agent" {
		return nil
	}
	name := u.DisplayName
	if name == "" {
		name = u.Handle
	}
	_, err := s.newOrg(ctx, authz.ActorOf(u), ip, u.Handle, name, true, true)
	return err
}
