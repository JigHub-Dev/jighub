package accounts

// Dos políticas de organización, apagadas por omisión y en manos de una persona dueña:
//   - Duración máxima de la sesión para abrir lo de la organización. La hace cumplir internal/authz (duracion_sesion.go).
//   - Avisos por correo solo a direcciones de sus dominios verificados. La hace cumplir internal/notify
//     (correo_de_dominio.go) al enviar.
// Ninguna deja fuera a quien la enciende.

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los límites de la duración de la sesión, en horas. El mínimo es lo que vale «Confirma que eres tú» (auth.ConfirmTTL): con
// uno menor la pantalla de confirmar no volvería a preguntar y la persona no podría entrar.
const (
	MinSessionHours = 2
	MaxSessionHours = 720
)

// SetSessionMaxHours pone el límite (0 lo quita). Solo una persona dueña, con su sesión, y la suya tiene que cumplirlo.
func (s *Service) SetSessionMaxHours(ctx context.Context, c Caller, org store.Organization, hours int) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	if hours != 0 && (hours < MinSessionHours || hours > MaxSessionHours) {
		return invalid("La duración va de %d a %d horas, o 0 para no poner límite.", MinSessionHours, MaxSessionHours)
	}
	recent := hours == 0
	if !recent {
		var err error
		if recent, err = s.az.SessionProvedWithin(ctx, c.Actor, org.ID, hours); err != nil {
			return err
		}
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return notFound("Esa organización no existe.")
		}
		if int(cur.SessionMaxHours) == hours {
			return nil
		}
		if !recent {
			return invalid("Tu sesión ya supera ese límite y te quedarías fuera: confirma que eres tú y vuelve a enviarlo.")
		}
		if err := q.SetOrgSessionMaxHours(ctx, store.SetOrgSessionMaxHoursParams{OrgID: org.ID, Hours: int32(hours)}); err != nil {
			return err
		}
		action := audit.OrgSessionLimitSet
		if hours == 0 {
			action = audit.OrgSessionLimitOff
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"antes": cur.SessionMaxHours, "después": hours}}.By(c.Actor))
	})
}

// SetMailVerifiedDomainsOnly enciende o apaga «correo solo a tus dominios». Solo una persona dueña. Encenderla exige un
// dominio verificado y que su propio correo de avisos sea de uno.
func (s *Service) SetMailVerifiedDomainsOnly(ctx context.Context, c Caller, org store.Organization, on bool) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return notFound("Esa organización no existe.")
		}
		if cur.MailVerifiedDomainsOnly == on {
			return nil
		}
		if on {
			domains, err := q.ListVerifiedOrgDomains(ctx, org.ID)
			if err != nil {
				return err
			}
			if len(domains) == 0 {
				return invalid("Verifica antes un dominio de la organización.")
			}
			address, err := q.GetNoticeAddress(ctx, c.Actor.ID)
			if err != nil {
				return err
			}
			if address != "" {
				inside, err := q.AddressInOrgDomain(ctx, store.AddressInOrgDomainParams{OrgID: org.ID, Address: address})
				if err != nil {
					return err
				}
				if !inside {
					return invalid("Tu correo de avisos no es de un dominio verificado y dejarías de recibir los de la organización: cámbialo en Ajustes, Avisos, y vuelve a encenderlo.")
				}
			}
		}
		if err := q.SetOrgMailVerifiedDomainsOnly(ctx, store.SetOrgMailVerifiedDomainsOnlyParams{OrgID: org.ID, Activa: on}); err != nil {
			return err
		}
		action := audit.OrgMailDomainOn
		if !on {
			action = audit.OrgMailDomainOff
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
}
