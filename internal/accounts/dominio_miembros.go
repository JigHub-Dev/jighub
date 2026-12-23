package accounts

// «Solo miembros con correo de un dominio verificado». La regla la hace cumplir la base en toda alta de miembro
// (disparador jighub_dominio), así que ningún camino se la salta; aquí se enciende, se consulta y se traduce el rechazo.
// No saca a nadie: quien ya es miembro sigue. Los colaboradores externos no son miembros.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// ErrMemberDomain es el rechazo de un alta de miembro por la regla de dominios.
var ErrMemberDomain = forbidden("Esta organización solo admite miembros con un correo de sus dominios verificados, y esa cuenta no tiene ninguno demostrado. Se añade en Ajustes, Correo.")

// asMemberDomain traduce el rechazo de la base (disparador jighub_dominio) a ErrMemberDomain.
func asMemberDomain(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.ConstraintName == "jighub_dominio_de_miembro" {
		return ErrMemberDomain
	}
	return err
}

// MemberDomainStatus es la regla de dominios de una organización.
type MemberDomainStatus struct {
	Required bool
	Domains  []string // verificados
	// Outsiders son los miembros que hoy no podrían entrar; solo se miran con la regla puesta o con algún dominio.
	Outsiders []string
}

// MemberDomainOf lee la regla. Quien llama ya comprobó que puede verla.
func MemberDomainOf(ctx context.Context, q *store.Queries, org store.Organization) (out MemberDomainStatus, err error) {
	if out.Required, err = q.GetOrgMemberDomainOnly(ctx, org.ID); err != nil {
		return out, err
	}
	if out.Domains, err = q.ListVerifiedOrgDomains(ctx, org.ID); err != nil {
		return out, err
	}
	if len(out.Domains) > 0 {
		out.Outsiders, err = q.ListMembersOutsideDomain(ctx, org.ID)
	}
	return out, err
}

// MemberDomain es lo que ven los dueños en la pestaña Seguridad.
func (s *Service) MemberDomain(ctx context.Context, c Caller, org store.Organization) (out MemberDomainStatus, err error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	err = s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		out, err = MemberDomainOf(ctx, q, org)
		return err
	})
	return out, err
}

// SetMemberDomain enciende o apaga la regla. Solo una persona dueña, con su sesión. Encenderla exige un dominio verificado.
func (s *Service) SetMemberDomain(ctx context.Context, c Caller, org store.Organization, on bool) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		was, err := q.GetOrgMemberDomainOnly(ctx, org.ID)
		if err != nil || was == on {
			return err
		}
		if on {
			domains, err := q.ListVerifiedOrgDomains(ctx, org.ID)
			if err != nil {
				return err
			}
			if len(domains) == 0 {
				return invalid("Verifica antes un dominio de la organización.")
			}
		}
		if err := q.SetOrgMemberDomainOnly(ctx, store.SetOrgMemberDomainOnlyParams{OrgID: org.ID, Activa: on, UpdatedBy: c.Actor.ID}); err != nil {
			return err
		}
		action := audit.OrgMemberDomainOn
		if !on {
			action = audit.OrgMemberDomainOff
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
}
