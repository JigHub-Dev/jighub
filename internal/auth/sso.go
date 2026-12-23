package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/miembros"
	"jighub/internal/rls"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// Entrada por el SSO (OIDC) de una organización: alta al primer acceso (JIT), vínculo con una cuenta que ya existe, sesión
// marcada como SSO y respeto del segundo factor. La parte de red (descubrimiento, id_token) vive en internal/sso; las
// conexiones y los dominios se administran en internal/accounts.
//
// Alcance: la sesión que nace de un SSO vale solo para la organización de la conexión (web/sso_alcance.go). La excepción es
// la instalación de una sola empresa (ssoWholeAccount), donde abre la cuenta entera.
//
// Segundo factor: un SSO NO sustituye a la verificación en dos pasos de jighub. Si la cuenta tiene un TOTP confirmado,
// entrar por SSO deja un reto igual que entrar con GitHub o Google, y si tiene passkey y no TOTP no abre sesión: se entra
// con la passkey y desde esa sesión se abre «Entrar con SSO». Solo en la instalación de una sola empresa el proveedor puede
// dar fe del segundo factor, si la conexión declara valores de `amr` aceptados (por ejemplo mfa, hwk) y el id_token trae
// alguno.
// La política «exigir 2FA o passkey» de la organización no cambia: sigue mirando las passkeys y el TOTP de la cuenta.

// Errores con mensaje para la persona.
var (
	ErrSSONoEmail        = errors.New("el proveedor no envió tu correo: pide a quien administra el proveedor que lo incluya para jighub (el permiso «email» en OIDC; el atributo del correo en SAML)")
	ErrSSOEmailUnverif   = errors.New("el proveedor dice que tu correo no está verificado")
	ErrSSODomain         = errors.New("tu correo no es de un dominio verificado que esta organización admita por inicio de sesión único")
	ErrSSONotProvisioned = errors.New("tu cuenta todavía no está en esta organización y el alta automática está apagada: pide a un dueño que te añada")
	ErrSSODeactivated    = errors.New("tu proveedor de identidad dio de baja tu acceso a esta organización: pide a quien lo administra que lo reactive")
	ErrSSOEmailTaken     = errors.New("ya existe una cuenta de jighub con ese correo: entra con ella y vuelve a abrir «Entrar con SSO» para vincularla")
	ErrSSOInactive       = errors.New("el inicio de sesión único de esta organización no está activo")
	ErrSSOLinkConfirm    = errors.New("confirma que eres tú antes de vincular el inicio de sesión único a tu cuenta")
	ErrSSOLinkConsent    = errors.New("no vinculamos nada: antes tienes que aceptar en jighub que quien administra esa organización pueda entrar en tu cuenta")
	ErrSSOIdPStart       = errors.New("desde el panel de tu proveedor no se vincula ni se suma ninguna cuenta: abre jighub y usa «Entrar con SSO»")
	ErrSSOOwnPasskey     = errors.New("tu cuenta tiene passkey: entra con ella y después abre «Entrar con SSO» para sumar esta organización a tu sesión")
	ErrSSOAsk            = errors.New("entrar en esta organización se acepta antes, en jighub, con tu cuenta")
)

// SSOProvider es el valor de identities.provider de una conexión: la identidad queda atada a ella (no a la organización
// ni al emisor), así que borrar la conexión se lleva sus identidades.
func SSOProvider(connection uuid.UUID) string { return "sso:" + connection.String() }

// SessionHash es el hash con el que la base reconoce la sesión de un token. El middleware web lo deja en el contexto
// (authz.WithSession) para la política «exigir SSO».
func SessionHash(token string) []byte { return hash(token) }

// SSOLogin es una entrada ya verificada con el proveedor.
type SSOLogin struct {
	Connection store.SsoConnection
	Claims     sso.Claims
	Client     Client
	// Link es la cuenta que ya había entrado y quiere ligar su identidad SSO; CurrentToken es su sesión actual, que pasa a
	// ser una sesión SSO. Sin Link, es una entrada normal (con alta al primer acceso si hace falta).
	Link         *uuid.UUID
	CurrentToken string
	// Confirmed dice que la sesión de Link está confirmada («confirma que eres tú»): ligar una identidad nueva lo exige.
	Confirmed bool
	// Consent dice que Link aceptó en la pantalla «Vincular»: ligar una identidad nueva o sumarse a la organización lo exige.
	Consent bool
	// IdPInitiated es una respuesta SAML que mandó el proveedor por su cuenta: nunca vincula ni suma una cuenta que ya existe.
	IdPInitiated bool
}

// SSOOutcome dice qué pasó.
type SSOOutcome struct {
	User    store.User
	Token   string // sesión nueva (vacío al vincular o si hay un reto pendiente)
	Created bool   // se creó la cuenta
	Joined  bool   // se sumó a la organización
	Linked  bool   // se vinculó a la cuenta que ya había entrado (o se renovó la sesión SSO)
	Pending uuid.UUID
	// Ask: en la nube, la cuenta ya existía y no es miembro: no se la suma (ErrSSOAsk). Invite es lo que puede aceptar, o nil.
	Ask    bool
	Invite *store.OrgMemberInvite
}

// AllowedSSODomains son los dominios con los que se puede entrar por la conexión: los que la conexión admite y la
// organización tiene verificados ahora.
func (s *Service) AllowedSSODomains(ctx context.Context, conn store.SsoConnection) ([]string, error) {
	verified, err := s.q.ListVerifiedOrgDomains(ctx, conn.OrgID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range verified {
		for _, a := range conn.AllowedDomains {
			if a == d {
				out = append(out, d)
			}
		}
	}
	return out, nil
}

// CheckSSOClaims aplica las reglas de la conexión a lo que dijo el proveedor (correo presente y verificado, dominio admitido)
// y devuelve el dominio. No toca la base salvo para leer los dominios verificados. La usan tanto la entrada como la prueba.
func (s *Service) CheckSSOClaims(ctx context.Context, conn store.SsoConnection, cl sso.Claims) (string, error) {
	if cl.Subject == "" {
		return "", &accounts.Error{Kind: accounts.KindInvalid, Msg: "el proveedor no devolvió una identidad"}
	}
	if cl.Email == "" {
		return "", ErrSSONoEmail
	}
	if cl.EmailVerified != nil && !*cl.EmailVerified {
		return "", ErrSSOEmailUnverif
	}
	domain, err := sso.DomainOf(cl.Email)
	if err != nil {
		return "", ErrSSODomain
	}
	allowed, err := s.AllowedSSODomains(ctx, conn)
	if err != nil {
		return "", err
	}
	for _, d := range allowed {
		if d == domain {
			return domain, nil
		}
	}
	return domain, ErrSSODomain
}

// LoginWithSSO resuelve una entrada por SSO: entra con una identidad ya ligada a la conexión, liga la identidad a la cuenta
// que lo pidió, o da de alta la cuenta (y la pertenencia a la organización con el rol por defecto de la conexión, nunca
// owner). No liga por coincidencia de correo una cuenta con la que alguien pueda entrar: su dueña debe entrar con ella para
// vincular. La excepción es la cuenta sin estrenar de un miembro de la organización (ssoClaim), que si no quedaría cerrada.
func (s *Service) LoginWithSSO(ctx context.Context, in SSOLogin) (SSOOutcome, error) {
	out, err := s.loginWithSSO(ctx, in)
	// Con in.Link ya hay sesión: es vincular, no un intento de entrada.
	if err != nil && in.Link == nil && in.Claims.Subject != "" {
		s.noteFailedIdentity(SSOProvider(in.Connection.ID), in.Claims.Subject, entrySSO, err, in.Client.IP)
	}
	return out, err
}

func (s *Service) loginWithSSO(ctx context.Context, in SSOLogin) (SSOOutcome, error) {
	conn, cl := in.Connection, in.Claims
	if conn.State != "active" {
		return SSOOutcome{}, ErrSSOInactive
	}
	if ok, err := s.SSOAllowed(ctx, conn); err != nil {
		return SSOOutcome{}, err
	} else if !ok {
		return SSOOutcome{}, accounts.EnterpriseClosed(s.Contact)
	}
	domain, err := s.CheckSSOClaims(ctx, conn, cl)
	if err != nil {
		return SSOOutcome{}, err
	}
	provider := SSOProvider(conn.ID)
	existing, err := s.q.GetIdentity(ctx, store.GetIdentityParams{Provider: provider, Subject: cl.Subject})
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return SSOOutcome{}, err
	}
	if in.Link != nil {
		return s.ssoLink(ctx, in, domain, existing, found)
	}

	var out SSOOutcome
	var user store.User
	if found {
		if user, err = s.q.GetUser(ctx, existing.UserID); err != nil {
			return SSOOutcome{}, err
		}
		if user.DisabledAt.Valid {
			return SSOOutcome{}, ErrAccountDisabled
		}
		err = s.inTx(ctx, func(q *store.Queries) error {
			if err := q.TouchIdentity(ctx, store.TouchIdentityParams{ID: existing.ID, Login: ssoLogin(cl), Email: optStr(cl.Email), EmailVerified: true, AvatarUrl: existing.AvatarUrl}); err != nil {
				return err
			}
			m, err := s.ssoEnsureMember(ctx, q, conn, user, cl.Groups, in.Client.IP, domain, false)
			if err == nil && m.joined && in.IdPInitiated {
				return ErrSSOIdPStart // deshace la transacción: no queda sumada
			}
			out.Joined, out.Ask, out.Invite = m.joined, m.ask, m.invite
			return err
		})
		if err != nil {
			accounts.QuotaRejected(ctx, s.q, err, audit.Event{OrgID: &conn.OrgID, ActorID: user.ID, ActorKind: "person", ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: in.Client.IP})
			return SSOOutcome{}, err
		}
		if out.Ask { // sin sesión: quien manda en el proveedor no puede entrar en una cuenta que no es de la organización
			return SSOOutcome{User: user, Ask: true, Invite: out.Invite}, ErrSSOAsk
		}
	} else if user, found, err = s.ssoClaim(ctx, conn, cl, in.Client.IP, domain, in.IdPInitiated); err != nil {
		return SSOOutcome{}, err
	} else if !found {
		if !conn.JitEnabled {
			return SSOOutcome{}, ErrSSONotProvisioned
		}
		if id, err := s.q.FindUserByEmailSSO(ctx, cl.Email); err == nil {
			// A quien SCIM dio de baja antes de su primera entrada no se le puede decir «entra con ella».
			if off, err := s.q.ScimDeactivatedInOrg(ctx, store.ScimDeactivatedInOrgParams{OrgID: conn.OrgID, UserID: id}); err != nil {
				return SSOOutcome{}, err
			} else if off {
				return SSOOutcome{}, ErrSSODeactivated
			}
			return SSOOutcome{}, ErrSSOEmailTaken
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return SSOOutcome{}, err
		}
		err = s.inTxIn(ctx, func(ctx context.Context, q *store.Queries) error {
			var err error
			if user, err = s.ssoCreateUser(ctx, q, conn, cl, in.Client.IP, domain); err != nil {
				return err
			}
			out.Created, out.Joined = true, true
			return nil
		})
		if err != nil {
			if isUniqueViolation(err) {
				return SSOOutcome{}, ErrIdentityTaken
			}
			accounts.QuotaRejected(ctx, s.q, err, audit.Event{OrgID: &conn.OrgID, ActorKind: "person", ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: in.Client.IP})
			return SSOOutcome{}, err
		}
	}
	out.User = user

	// Segundo factor: el de la persona. Que lo dé por hecho el proveedor solo vale en la instalación de una sola empresa.
	whole, err := s.ssoWholeAccount(ctx, conn, user.ID)
	if err != nil {
		return SSOOutcome{}, err
	}
	idpVouches := whole && sso.HasAMR(cl.AMR, conn.AcceptedAmr)
	need, err := s.SecondFactorRequired(ctx, user.ID)
	if err != nil {
		return SSOOutcome{}, err
	}
	if !need && !idpVouches {
		if n, err := s.q.CountPasskeys(ctx, user.ID); err != nil {
			return SSOOutcome{}, err
		} else if n > 0 {
			return SSOOutcome{}, ErrSSOOwnPasskey
		}
	}
	factor := "ninguno"
	switch {
	case need && idpVouches:
		factor = "proveedor"
	case need:
		factor = "jighub"
	case idpVouches:
		factor = "proveedor"
	}
	if need && !idpVouches {
		pending, err := s.BeginSecondFactor(ctx, user, provider, in.Client.IP)
		if err != nil {
			return SSOOutcome{}, err
		}
		if err := s.q.SetChallengeSSO(ctx, store.SetChallengeSSOParams{ID: pending, SsoConnectionID: &conn.ID}); err != nil {
			return SSOOutcome{}, err
		}
		out.Pending = pending
		s.auditSSOLogin(ctx, conn, user, cl, domain, in.Client.IP, "pendiente: "+factor)
		return out, nil
	}
	in.Client.Proof = ProofProvider
	if out.Token, err = s.NewSSOSession(ctx, user.ID, in.Client, conn.ID); err != nil {
		return SSOOutcome{}, err
	}
	s.auditSSOLogin(ctx, conn, user, cl, domain, in.Client.IP, factor)
	return out, nil
}

// ssoWholeAccount dice si entrar por la conexión abre la cuenta entera de la persona: solo en la instalación de una sola
// empresa, nunca en la nube. La regla está en la base (jighub_sso_whole_account), la misma que mira cada petición.
func (s *Service) ssoWholeAccount(ctx context.Context, conn store.SsoConnection, user uuid.UUID) (bool, error) {
	if s.EnterpriseAdminOnly {
		return false, nil
	}
	// Cuenta las organizaciones de toda la instalación: con la vista de una sola diría que no hay más.
	ctx = rls.Maintenance(ctx, "sso: ¿es la instalación de una sola organización?")
	return s.q.SSOWholeAccount(ctx, store.SSOWholeAccountParams{ConnectionID: conn.ID, OrgID: conn.OrgID, UserID: user})
}

func (s *Service) auditSSOLogin(ctx context.Context, conn store.SsoConnection, u store.User, cl sso.Claims, domain, ip, factor string) {
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, Action: audit.SSOLogin, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: ip,
		Detail: map[string]any{"dominio": domain, "segundo_factor": factor, "amr": cl.AMR}})
}

// ssoLink liga la identidad SSO a la cuenta que ya había entrado (y la suma a la organización si no era miembro), solo con su
// consentimiento (Consent). También sirve para renovar la sesión SSO de quien ya tiene la identidad ligada: la sesión actual
// pasa a ser SSO.
func (s *Service) ssoLink(ctx context.Context, in SSOLogin, domain string, existing store.Identity, found bool) (SSOOutcome, error) {
	conn, cl := in.Connection, in.Claims
	u, err := s.q.GetUser(ctx, *in.Link)
	if err != nil {
		return SSOOutcome{}, err
	}
	if u.DisabledAt.Valid {
		return SSOOutcome{}, ErrAccountDisabled
	}
	if found && existing.UserID != u.ID {
		return SSOOutcome{}, ErrIdentityTaken
	}
	if !found && !in.Consent {
		return SSOOutcome{}, ErrSSOLinkConsent
	}
	if !found && !in.Confirmed { // renovar la sesión SSO de una identidad ya ligada no cambia nada de la cuenta
		return SSOOutcome{}, ErrSSOLinkConfirm
	}
	out := SSOOutcome{User: u, Linked: true}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if !found {
			if _, err := q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: u.ID, Provider: SSOProvider(conn.ID), Subject: cl.Subject, Login: ssoLogin(cl),
				Email: optStr(cl.Email), EmailVerified: true, DisplayName: cl.Name, AvatarUrl: ""}); err != nil {
				return err
			}
			if err := audit.Write(ctx, q, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, Action: audit.SSOLinked, ResourceKind: "sso_connection", ResourceID: conn.ID.String(),
				IP: in.Client.IP, Detail: map[string]any{"dominio": domain}}); err != nil {
				return err
			}
		} else if err := q.TouchIdentity(ctx, store.TouchIdentityParams{ID: existing.ID, Login: ssoLogin(cl), Email: optStr(cl.Email), EmailVerified: true, AvatarUrl: existing.AvatarUrl}); err != nil {
			return err
		}
		m, err := s.ssoEnsureMember(ctx, q, conn, u, cl.Groups, in.Client.IP, domain, false)
		if err == nil && m.joined && !in.Consent {
			return ErrSSOLinkConsent // deshace la transacción: no queda sumada
		}
		out.Joined, out.Ask, out.Invite = m.joined, m.ask, m.invite
		return err
	})
	if err != nil {
		if isUniqueViolation(err) {
			return SSOOutcome{}, ErrIdentityTaken
		}
		accounts.QuotaRejected(ctx, s.q, err, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: in.Client.IP})
		return SSOOutcome{}, err
	}
	if out.Ask { // la identidad queda vinculada; la sesión no pasa a ser SSO ni se suma a nadie
		return out, ErrSSOAsk
	}
	if in.CurrentToken != "" {
		if _, err := s.q.MarkSessionSSOByToken(ctx, store.MarkSessionSSOByTokenParams{TokenHash: hash(in.CurrentToken), SsoConnectionID: &conn.ID, UserID: u.ID}); err != nil {
			return SSOOutcome{}, err
		}
	}
	s.auditSSOLogin(ctx, conn, u, cl, domain, in.Client.IP, "sesión actual")
	return out, nil
}

// ssoClaim liga la identidad a la cuenta del mismo correo que la organización ya tiene como miembro y con la que todavía no
// puede entrar nadie (FindUnclaimedMemberSSO): la que SCIM creó antes de la primera entrada, o la que perdió su identidad al
// borrarse la conexión. El correo ya pasó CheckSSOClaims (dominio verificado por esta organización).
func (s *Service) ssoClaim(ctx context.Context, conn store.SsoConnection, cl sso.Claims, ip, domain string, idpInitiated bool) (store.User, bool, error) {
	id, err := s.q.FindUnclaimedMemberSSO(rls.Maintenance(ctx, "sso: la cuenta sin estrenar no puede tener nada en otra organización"),
		store.FindUnclaimedMemberSSOParams{OrgID: conn.OrgID, Email: cl.Email})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, false, nil
	} else if err != nil {
		return store.User{}, false, err
	}
	if idpInitiated {
		return store.User{}, false, ErrSSOIdPStart
	}
	u, err := s.q.GetUser(ctx, id)
	if err != nil {
		return store.User{}, false, err
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if _, err := q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: u.ID, Provider: SSOProvider(conn.ID), Subject: cl.Subject, Login: ssoLogin(cl),
			Email: optStr(cl.Email), EmailVerified: true, DisplayName: cl.Name, AvatarUrl: ""}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, Action: audit.SSOLinked, ResourceKind: "sso_connection",
			ResourceID: conn.ID.String(), IP: ip, Detail: map[string]any{"dominio": domain, "primer_acceso": true}})
	})
	if isUniqueViolation(err) {
		return store.User{}, false, ErrIdentityTaken
	}
	return u, err == nil, err
}

// ssoMembership es lo que ssoEnsureMember hizo con quien todavía no era miembro: sumarlo, o (en la nube, a una cuenta que ya
// existía) dejarle la invitación sin aceptar; invite es nil si rechazó una hace poco.
type ssoMembership struct {
	joined, ask bool
	invite      *store.OrgMemberInvite
}

// ssoEnsureMember suma a la persona a la organización con el rol por defecto de la conexión, o el de sus grupos, si todavía no
// es miembro, y la pone en los equipos de sus grupos. Quien ya es miembro conserva su rol (el SSO no sube ni baja a nadie). En la nube, a una cuenta que ya existía no la suma: entrar
// por SSO (por enlace, desde el panel del proveedor o como sea) no acepta nada; eso se hace con un botón en jighub.
func (s *Service) ssoEnsureMember(ctx context.Context, q *store.Queries, conn store.SsoConnection, u store.User, groups []string, ip, domain string, newAccount bool) (ssoMembership, error) {
	var m ssoMembership
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: conn.OrgID, UserID: u.ID}); err == nil {
		return m, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return m, err
	}
	// El cerrojo de la organización, el mismo que toma la baja SCIM: la marca se lee con la baja ya entera o antes de que empiece.
	if _, err := q.LockOrgForQuota(ctx, conn.OrgID); err != nil {
		return m, err
	}
	// Ya con el cerrojo: si la sumaron mientras tanto, conserva ese rol.
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: conn.OrgID, UserID: u.ID}); err == nil {
		return m, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return m, err
	}
	// La baja por SCIM manda: entrar por SSO no vuelve a sumar a quien el proveedor quitó.
	if off, err := q.ScimDeactivatedInOrg(ctx, store.ScimDeactivatedInOrgParams{OrgID: conn.OrgID, UserID: u.ID}); err != nil {
		return m, err
	} else if off {
		return m, ErrSSODeactivated
	}
	// El veto de la organización también: ni entra ni se le ofrece entrar mientras dure.
	if err := accounts.RefuseVetoed(ctx, q, conn.OrgID, u.ID); err != nil {
		return m, err
	}
	ask := s.EnterpriseAdminOnly && !newAccount
	if !conn.JitEnabled {
		// Sin alta al primer acceso, solo sigue quien el directorio pide, aunque la rechazara (pasada la pausa se le vuelve a
		// ofrecer). Rechazar una invitación mandada a mano no abre nada, tampoco vincular la identidad.
		if !ask {
			return m, ErrSSONotProvisioned
		}
		if _, err := q.GetDirectoryInvite(ctx, store.GetDirectoryInviteParams{OrgID: conn.OrgID, UserID: u.ID}); errors.Is(err, pgx.ErrNoRows) {
			return m, ErrSSONotProvisioned
		} else if err != nil {
			return m, err
		}
	}
	role, teams, err := accounts.SSOGrantFor(ctx, q, conn, groups) // nunca owner
	if err != nil {
		return m, err
	}
	if ask {
		inv, created, err := accounts.OfferBySSO(ctx, q, conn.OrgID, u.ID, role, conn.CreatedBy, s.now())
		if err != nil {
			return m, err
		}
		if created {
			if err := audit.Write(ctx, q, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: ip,
				Detail: map[string]any{"usuario": u.Handle, "rol": inv.Role, "por": "sso"}}); err != nil {
				return m, err
			}
		}
		return ssoMembership{ask: true, invite: inv}, nil
	}
	if s.Quota != nil {
		if err := s.Quota.CheckJoin(ctx, q, conn.OrgID); err != nil {
			return m, accounts.AsQuotaError(err)
		}
	}
	if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: conn.OrgID, UserID: u.ID, Role: role}); err != nil {
		return m, err
	}
	if err := accounts.AddSSOTeams(ctx, q, conn.OrgID, u, teams, ip); err != nil {
		return m, err
	}
	return ssoMembership{joined: true}, audit.Write(ctx, q, audit.Event{OrgID: &conn.OrgID, ActorID: u.ID, ActorKind: u.Kind, Action: audit.SSOJIT, ResourceKind: "user", ResourceID: u.Handle, IP: ip,
		Detail: map[string]any{"conexión": conn.ID.String(), "rol": role, "dominio": domain, "cuenta_nueva": newAccount}})
}

func (s *Service) ssoCreateUser(ctx context.Context, q *store.Queries, conn store.SsoConnection, cl sso.Claims, ip, domain string) (store.User, error) {
	if authz.DiskFull() {
		return store.User{}, ErrFull
	}
	base := cl.PreferredUsername
	if base == "" || strings.Contains(base, "@") {
		base, _, _ = strings.Cut(cl.Email, "@")
	}
	if err := s.DirectoryAccount(ctx, q, conn.OrgID, conn.CreatedBy, ip); err != nil {
		return store.User{}, err
	}
	handle, err := s.uniqueHandle(ctx, q, base)
	if err != nil {
		return store.User{}, err
	}
	name := cl.Name
	if name == "" {
		name = handle
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: name})
	if err != nil {
		return store.User{}, err
	}
	u.Email = optStr(cl.Email)
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: u.Email}); err != nil {
		return store.User{}, err
	}
	if _, err := q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: u.ID, Provider: SSOProvider(conn.ID), Subject: cl.Subject, Login: ssoLogin(cl),
		Email: optStr(cl.Email), EmailVerified: true, DisplayName: cl.Name, AvatarUrl: ""}); err != nil {
		return store.User{}, err
	}
	_, err = s.ssoEnsureMember(ctx, q, conn, u, cl.Groups, ip, domain, true)
	return u, err
}

func ssoLogin(cl sso.Claims) string {
	if cl.PreferredUsername != "" {
		return cl.PreferredUsername
	}
	l, _, _ := strings.Cut(cl.Email, "@")
	return l
}
