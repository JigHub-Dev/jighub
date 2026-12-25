package accounts

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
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
			return conflict("Ya existe una organización llamada «%s». Elige otro nombre.", slug)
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
			// Cuenta aunque ya no sea suya: sin decirlo, quien la traspasó lee que tiene una que no ve.
			return conflict("Ya creaste una organización gratis, que es el máximo por persona además de tu espacio personal; sigue contando aunque ahora la lleve otra persona. No es cuestión de esperar: para crear otra, un dueño tiene que borrarla (en la web, pestaña Nombre) o quien administra esta instalación, pasarla a un plan de pago.")
		}
		return conflict("Ya creaste %d organizaciones gratis, que es el máximo por persona además de tu espacio personal; siguen contando aunque ahora las lleve otra persona. No es cuestión de esperar: para crear otra, un dueño tiene que borrar una (en la web, pestaña Nombre) o quien administra esta instalación, pasarla a un plan de pago.", s.FreeOrgs)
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

// ErrSpaceNameTaken: la persona no puede tener espacio personal porque su nombre ya es el de una organización. Esa no se toca.
var ErrSpaceNameTaken = errors.New("ya hay una organización con el nombre de la cuenta")

// EnsurePersonalSpace da a una persona su espacio personal si todavía no lo tiene: la primera cuenta de la instalación, las
// que nacieron antes de que existiera y las que no se dieron de alta ellas mismas.
func (s *Service) EnsurePersonalSpace(ctx context.Context, u store.User, ip string) error {
	if !s.OpenOrgCreation || u.Kind != "person" || u.DisabledAt.Valid || u.DeletedAt.Valid || u.QuarantinedAt.Valid {
		return nil
	}
	ctx = rls.Maintenance(ctx, "espacio personal de una cuenta que no lo tenía")
	if _, err := s.q.PersonalSpaceOf(ctx, u.ID); !errors.Is(err, pgx.ErrNoRows) {
		return err // ya lo tiene, o no se pudo saber
	}
	if _, err := s.q.GetOrgBySlug(ctx, u.Handle); err == nil {
		return ErrSpaceNameTaken
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return s.CreatePersonalSpace(ctx, u, ip)
}

// EnsurePersonalSpaces es EnsurePersonalSpace para toda la que no lo tiene, al arrancar.
func (s *Service) EnsurePersonalSpaces(ctx context.Context) {
	if !s.OpenOrgCreation {
		return
	}
	people, err := s.q.ListPeopleWithoutSpace(rls.Maintenance(ctx, "espacios personales que faltan"))
	if err != nil {
		slog.ErrorContext(ctx, "espacios personales: no se pudo ver a quién le falta", "error", err)
		return
	}
	for _, u := range people {
		if err := s.EnsurePersonalSpace(ctx, u, ""); err != nil {
			slog.WarnContext(ctx, "espacios personales: queda sin el suyo", "usuario", u.Handle, "error", err)
		}
	}
}

// OpenOwnSpace deja publicar en el espacio propio sin pasos previos: si org es el espacio personal de quien actúa y pide
// «Público», el espacio pasa a público; sus demás proyectos siguen como estaban. Devuelve la organización como queda. A una
// organización de equipo no la toca: la hacen pública sus dueños.
func (s *Service) OpenOwnSpace(ctx context.Context, c Caller, org store.Organization, visibility string) (store.Organization, error) {
	if visibility != authz.VisPublic || !org.Private {
		return org, nil
	}
	// El de un agente es el de quien responde por él.
	who := c.Actor.ID
	if t := c.Actor.Token; t != nil && t.Responsible != nil {
		who = *t.Responsible
	}
	mine, err := s.q.PersonalSpaceOf(rls.Maintenance(ctx, "publicar en el espacio propio"), who)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && mine != org.ID {
		return org, nil
	}
	if err != nil {
		return org, err
	}
	ctx = rls.WithOrg(ctx, org.ID)
	if err := CheckVisibilityRule(ctx, s.q, org.ID, visibility); err != nil { // antes de abrir nada
		return org, err
	}
	// Ningún token toca los ajustes de una organización. Con uno, publicar vale si la persona le marcó project.visibility, y
	// el permiso sobre el espacio se le pide a ella; la auditoría sigue apuntando el token.
	asPerson := c
	if t := c.Actor.Token; t != nil {
		if !t.Permissions[authz.ProjectVisibility] || t.DenyOrgs[org.ID] {
			return org, nil
		}
		asPerson.Actor.Token = nil
		if who != c.Actor.ID {
			u, err := s.q.GetUser(ctx, who)
			if err != nil {
				return org, err
			}
			asPerson.Actor = authz.ActorOf(u)
		}
	}
	if err := s.must(ctx, asPerson, authz.OrgSettings, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return org, err
	}
	if _, err := s.setOrgPrivate(ctx, c, org, false); err != nil {
		return org, err
	}
	org.Private = false
	return org, nil
}

// CloseOwnSpace deshace OpenOwnSpace cuando lo que se iba a publicar no llegó a existir: el espacio vuelve a ser privado. Si
// entretanto hay en él algo público, no cambia nada.
func (s *Service) CloseOwnSpace(ctx context.Context, c Caller, org store.Organization) error {
	_, err := s.setOrgPrivate(rls.WithOrg(ctx, org.ID), c, org, true)
	return err
}
