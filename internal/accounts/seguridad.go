package accounts

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// MemberFactor es el estado de segundo factor de una persona de la organización.
type MemberFactor struct {
	User       store.User
	Role       authz.Role
	HasPasskey bool
	HasTOTP    bool
	// Unknown: la sumaron por su nombre sin que lo aceptara (la nube): la organización no ve cómo protege su cuenta.
	Unknown bool
}

// Complies dice si cumple la política: una passkey o un TOTP confirmado.
func (m MemberFactor) Complies() bool { return m.HasPasskey || m.HasTOTP }

// StrongAuthReport es lo que ven los dueños en la pestaña Seguridad de la organización.
type StrongAuthReport struct {
	Required  bool
	Members   []MemberFactor // personas (los agentes cuelgan de su responsable)
	Outside   []MemberFactor // colaboradores externos (externos.go); Role va vacío
	Missing   int            // personas que no cumplen, miembros y externos
	Agents    int            // agentes bloqueados porque su responsable no cumple
	CallerOK  bool           // quien mira cumple (puede encender la política)
	CallerHas bool
}

// StrongAuthReport lista quién cumple y quién no. Es de dueños.
func (s *Service) StrongAuthReport(ctx context.Context, c Caller, org store.Organization) (StrongAuthReport, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return StrongAuthReport{}, err
	}
	cur, err := s.q.GetOrgBySlug(ctx, org.Slug)
	if err != nil {
		return StrongAuthReport{}, notFound("Esa organización no existe.")
	}
	rows, err := s.q.ListOrgMembersFactors(ctx, org.ID)
	if err != nil {
		return StrongAuthReport{}, err
	}
	rep := StrongAuthReport{Required: cur.RequireStrongAuth}
	for _, r := range rows {
		m := MemberFactor{User: store.User{ID: r.ID, Handle: r.Handle, DisplayName: r.DisplayName}, Role: authz.Role(r.Role), HasPasskey: r.HasPasskey, HasTOTP: r.HasTotp}
		if r.Unaccepted && r.ID != c.Actor.ID && !c.Actor.Admin {
			m.HasPasskey, m.HasTOTP, m.Unknown = false, false, true
		}
		rep.Members = append(rep.Members, m)
		if !m.Unknown && !m.Complies() {
			rep.Missing++
		}
		if r.ID == c.Actor.ID {
			rep.CallerOK, rep.CallerHas = m.Complies(), true
		}
	}
	outside, err := s.q.ListOrgOutsideFactors(ctx, org.ID)
	if err != nil {
		return StrongAuthReport{}, err
	}
	for _, r := range outside {
		m := MemberFactor{User: store.User{ID: r.ID, Handle: r.Handle, DisplayName: r.DisplayName}, HasPasskey: r.HasPasskey, HasTOTP: r.HasTotp}
		rep.Outside = append(rep.Outside, m)
		if !m.Complies() {
			rep.Missing++
		}
		if r.ID == c.Actor.ID {
			rep.CallerOK, rep.CallerHas = m.Complies(), true
		}
	}
	if !rep.CallerHas { // un administrador de la instalación que no es miembro tampoco queda bloqueado por la política
		rep.CallerOK = true
	}
	if n, err := s.q.CountOrgAgentsOfNonCompliant(ctx, org.ID); err == nil {
		rep.Agents = int(n)
	}
	return rep, nil
}

// SetStrongAuth enciende o apaga la política «exigir 2FA o passkey». Solo dueños. Encenderla no expulsa a nadie: quienes
// no cumplen no pueden abrir los proyectos hasta que activen un factor. Quien la enciende debe cumplirla él mismo, para
// no quedarse fuera.
func (s *Service) SetStrongAuth(ctx context.Context, c Caller, org store.Organization, on bool) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return notFound("Esa organización no existe.")
		}
		if cur.RequireStrongAuth == on {
			return nil
		}
		if on {
			passkeys, err := q.CountPasskeys(ctx, c.Actor.ID)
			if err != nil {
				return err
			}
			totp, err := q.HasConfirmedTOTP(ctx, c.Actor.ID)
			if err != nil {
				return err
			}
			if passkeys == 0 && !totp {
				return invalid("Para exigirla tienes que cumplirla tú primero: activa la verificación en dos pasos o registra una passkey en Ajustes → Seguridad.")
			}
		}
		if err := q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: org.ID, RequireStrongAuth: on}); err != nil {
			return err
		}
		action := audit.OrgStrongAuthOn
		if !on {
			action = audit.OrgStrongAuthOff
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
}
