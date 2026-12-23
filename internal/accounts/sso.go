package accounts

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secretbox"
	"jighub/internal/sso"
	"jighub/internal/store"
)

// Inicio de sesión único (SSO) por organización: conexiones OIDC (aquí; SAML en saml.go) y dominios. Solo dueños (authz.OrgSecurity). Cada
// cambio se audita en la misma transacción (sso.connection.*, sso.domain.*, sso.required.*). La entrada misma, con el alta
// al primer acceso, vive en internal/auth (LoginWithSSO) y la parte de red en internal/sso.

// SSODeps son lo que necesita el servicio para administrar el SSO.
type SSODeps struct {
	// MasterKey cifra el secreto del cliente (internal/secretbox); el aad es «sso:» y el id de la conexión.
	MasterKey []byte
	// Client habla con los proveedores (descubrimiento y defensa contra SSRF).
	Client *sso.Client
	// DNS resuelve los retos TXT de los dominios.
	DNS sso.Resolver
	// BaseURL es la dirección pública de la instalación (JIGHUB_BASE_URL): de ella salen el entityID y el ACS del SP en SAML.
	BaseURL string
}

func (s *Service) ssoDeps() (*SSODeps, error) {
	if s.SSO == nil || s.SSO.Client == nil || s.SSO.DNS == nil || len(s.SSO.MasterKey) != 32 {
		return nil, invalid("El inicio de sesión único no está disponible en esta instalación.")
	}
	return s.SSO, nil
}

func ssoAAD(id uuid.UUID) string { return "sso:" + id.String() }

// SSOConfig abre el secreto de la conexión y arma lo que el cliente OIDC necesita.
func (s *Service) SSOConfig(conn store.SsoConnection) (sso.Config, error) {
	d, err := s.ssoDeps()
	if err != nil {
		return sso.Config{}, err
	}
	if conn.Protocol != "oidc" {
		return sso.Config{}, errors.New("la conexión no es OIDC")
	}
	secret, err := secretbox.Open(d.MasterKey, ssoAAD(conn.ID), conn.ClientSecretSealed)
	if err != nil {
		return sso.Config{}, errors.New("no pude abrir el secreto de la conexión: ¿cambió la clave maestra de la instalación? Guárdalo de nuevo en Seguridad")
	}
	return sso.Config{Issuer: conn.Issuer, ClientID: conn.ClientID, ClientSecret: string(secret), GroupsClaim: conn.GroupsAttr}, nil
}

// SSOClient devuelve el cliente OIDC (para las rutas de entrada).
func (s *Service) SSOClient() *sso.Client {
	if s.SSO == nil {
		return nil
	}
	return s.SSO.Client
}

// SSOState es lo que ven los dueños en Organización → Seguridad → Inicio de sesión único.
type SSOState struct {
	Connection *store.SsoConnection
	Domains    []store.OrgDomain
	Verified   []string
	Required   bool
	People     []store.ListSSOMembersRow // quienes ya entraron por la conexión
	// CallerHasSession: la sesión de quien mira es una sesión SSO reciente de esta organización (hace falta para exigir SSO).
	CallerHasSession bool
	// CallerIsMember: quien mira es miembro (un administrador de la instalación que no lo es no queda fuera al exigir SSO).
	CallerIsMember bool
	// Expiries: lo que caduca de la conexión (sso_vencimientos.go).
	Expiries []SSOExpiry
	// Failures: las últimas entradas rechazadas (sso_diagnostico.go).
	Failures []SSOFailure
	// GroupRules y Teams: las reglas de grupos (sso_grupos.go) y los equipos que pueden dar.
	GroupRules []SSOGroupRule
	Teams      []store.ListTeamsRow
}

// SSOState lee el estado del SSO de la organización. Es de dueños.
func (s *Service) SSOState(ctx context.Context, c Caller, org store.Organization) (SSOState, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return SSOState{}, err
	}
	if err := s.enterprise(c); err != nil {
		return SSOState{}, err
	}
	cur, err := s.q.GetOrgBySlug(ctx, org.Slug)
	if err != nil {
		return SSOState{}, notFound("Esa organización no existe.")
	}
	st := SSOState{Required: cur.RequireSso}
	conn, err := s.q.GetSSOConnectionOfOrg(ctx, org.ID)
	switch {
	case err == nil:
		st.Connection = &conn
		st.Expiries = SSOExpiries(conn, s.now())
		if st.People, err = s.q.ListSSOMembers(ctx, store.ListSSOMembersParams{Provider: "sso:" + conn.ID.String(), OrgID: org.ID}); err != nil {
			return st, err
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return st, err
	}
	if st.Failures, err = s.ssoFailures(ctx, org.ID); err != nil {
		return st, err
	}
	if st.Connection != nil {
		if err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
			if st.GroupRules, err = ssoGroupsState(ctx, q, org.ID); err != nil {
				return err
			}
			st.Teams, err = q.ListTeams(ctx, org.ID)
			return err
		}); err != nil {
			return st, err
		}
	}
	if st.Domains, err = s.q.ListOrgDomains(ctx, org.ID); err != nil {
		return st, err
	}
	for _, d := range st.Domains {
		if d.VerifiedAt.Valid {
			st.Verified = append(st.Verified, d.Domain)
		}
	}
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID}); err == nil {
		st.CallerIsMember = true
	}
	st.CallerHasSession, err = s.az.HasSSOSession(ctx, c.Actor, org.ID)
	return st, err
}

// SSOInput es el formulario de la conexión. ClientSecret vacío al editar conserva el que ya había.
type SSOInput struct {
	Name           string
	Issuer         string
	ClientID       string
	ClientSecret   string
	AllowedDomains []string
	DefaultRole    authz.Role
	JIT            bool
	AcceptedAMR    string // valores separados por comas o espacios
	SessionHours   int
	// SecretExpires: cuándo caduca el secreto (AAAA-MM-DD), si la dueña lo sabe. Vacío lo borra.
	SecretExpires string
}

var amrRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// ParseAMR separa y valida los valores de `amr` que la conexión acepta como segundo factor del proveedor.
func ParseAMR(s string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' }) {
		if !amrRe.MatchString(f) {
			return nil, invalid("«%s» no es un valor de amr válido (por ejemplo mfa, hwk, otp).", f)
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	if len(out) > 10 {
		return nil, invalid("Son demasiados valores de amr.")
	}
	return out, nil
}

// SaveSSOConnection crea la conexión de la organización o cambia la que hay. Una conexión nace en borrador: hay que
// probarla antes de activarla. El emisor no cambia una vez creada (los `sub` de otro proveedor podrían coincidir con los
// de personas ya vinculadas): para cambiar de proveedor se borra la conexión y se crea otra.
func (s *Service) SaveSSOConnection(ctx context.Context, c Caller, org store.Organization, in SSOInput) (store.SsoConnection, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.SsoConnection{}, err
	}
	if err := s.enterprise(c); err != nil {
		return store.SsoConnection{}, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return store.SsoConnection{}, err
	}
	in.Name, in.Issuer, in.ClientID = strings.TrimSpace(in.Name), strings.TrimRight(strings.TrimSpace(in.Issuer), "/"), strings.TrimSpace(in.ClientID)
	if in.Name == "" {
		in.Name = "Inicio de sesión único"
	}
	if len(in.Name) > 60 {
		return store.SsoConnection{}, invalid("El nombre de la conexión admite hasta 60 caracteres.")
	}
	if err := d.Client.CheckIssuer(in.Issuer); err != nil {
		return store.SsoConnection{}, invalid("%s", capitalize(err.Error())+".")
	}
	if in.ClientID == "" || len(in.ClientID) > 512 {
		return store.SsoConnection{}, invalid("Escribe el identificador de cliente (client ID) que te dio el proveedor.")
	}
	if len(in.ClientSecret) > 4096 {
		return store.SsoConnection{}, invalid("El secreto del cliente es demasiado largo.")
	}
	if !in.DefaultRole.Valid() || in.DefaultRole == authz.RoleOwner {
		return store.SsoConnection{}, invalid("El rol del alta automática puede ser lector, contribuidor o mantenedor; un dueño lo nombra otro dueño.")
	}
	if in.SessionHours == 0 {
		in.SessionHours = 168
	}
	if in.SessionHours < 1 || in.SessionHours > 720 {
		return store.SsoConnection{}, invalid("Una sesión SSO reciente dura entre 1 y 720 horas.")
	}
	amr, err := ParseAMR(in.AcceptedAMR)
	if err != nil {
		return store.SsoConnection{}, err
	}
	secretExpires, err := ParseSecretExpiry(in.SecretExpires, s.now())
	if err != nil {
		return store.SsoConnection{}, err
	}
	var conn store.SsoConnection
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		verified, err := q.ListVerifiedOrgDomains(ctx, org.ID)
		if err != nil {
			return err
		}
		domains := make([]string, 0, len(in.AllowedDomains))
		for _, raw := range in.AllowedDomains {
			dom, err := sso.NormalizeDomain(raw)
			if err != nil {
				return invalid("%s", capitalize(err.Error())+".")
			}
			if !contains(verified, dom) {
				return invalid("El dominio %s no está verificado: verifícalo antes de admitirlo.", dom)
			}
			if !contains(domains, dom) {
				domains = append(domains, dom)
			}
		}
		cur, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if in.ClientSecret == "" {
				return invalid("Escribe el secreto del cliente (client secret) que te dio el proveedor.")
			}
			id := uuid.New()
			sealed, err := secretbox.Seal(d.MasterKey, ssoAAD(id), []byte(in.ClientSecret))
			if err != nil {
				return err
			}
			if conn, err = q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: id, OrgID: org.ID, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID,
				ClientSecretSealed: sealed, AllowedDomains: domains, DefaultRole: string(in.DefaultRole), JitEnabled: in.JIT, AcceptedAmr: nonNil(amr),
				SessionHours: int32(in.SessionHours), CreatedBy: &c.Actor.ID}); err != nil {
				return err
			}
			if err := q.SetSSOSecretExpiry(ctx, store.SetSSOSecretExpiryParams{ID: conn.ID, Expires: secretExpires}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionCreated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
				Detail: map[string]any{"emisor": conn.Issuer, "cliente": conn.ClientID, "dominios": domains, "rol": conn.DefaultRole}}.By(c.Actor))
		case err != nil:
			return err
		}
		if err := s.adminMade(ctx, q, cur.CreatedBy); err != nil {
			return err
		}
		if cur.Protocol != "oidc" {
			return invalid("Esta organización ya tiene una conexión SAML: bórrala para crear una OIDC.")
		}
		if in.Issuer != cur.Issuer {
			return invalid("El proveedor (issuer) no se cambia en una conexión: bórrala y crea otra. Las personas ya vinculadas tendrán que vincularse de nuevo.")
		}
		sealed, tested := cur.ClientSecretSealed, cur.TestedAt
		credsChanged := in.ClientID != cur.ClientID || in.ClientSecret != ""
		if credsChanged {
			if cur.State == "active" {
				return invalid("Desactiva la conexión antes de cambiar el cliente o su secreto.")
			}
			tested = pgtype.Timestamptz{}
			// Quien cambia con qué se habla con el proveedor responde desde ahora por la conexión: si no es de la
			// administración, sus altas vuelven a tener límites.
			if !c.Actor.Admin {
				if err := q.SetSSOConnectionCreator(ctx, store.SetSSOConnectionCreatorParams{ID: cur.ID, CreatedBy: &c.Actor.ID}); err != nil {
					return err
				}
			}
		}
		if in.ClientSecret != "" {
			if sealed, err = secretbox.Seal(d.MasterKey, ssoAAD(cur.ID), []byte(in.ClientSecret)); err != nil {
				return err
			}
		}
		if cur.State == "active" && len(domains) == 0 {
			return invalid("Una conexión activa necesita al menos un dominio admitido.")
		}
		if conn, err = q.UpdateSSOConnection(ctx, store.UpdateSSOConnectionParams{ID: cur.ID, Name: in.Name, Issuer: cur.Issuer, ClientID: in.ClientID, ClientSecretSealed: sealed,
			AllowedDomains: domains, DefaultRole: string(in.DefaultRole), JitEnabled: in.JIT, AcceptedAmr: nonNil(amr), SessionHours: int32(in.SessionHours), TestedAt: tested}); err != nil {
			return err
		}
		if err := q.SetSSOSecretExpiry(ctx, store.SetSSOSecretExpiryParams{ID: cur.ID, Expires: secretExpires}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionUpdated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"cliente_cambiado": credsChanged, "secreto_cambiado": in.ClientSecret != "", "dominios": domains, "rol": conn.DefaultRole, "alta_automatica": conn.JitEnabled, "amr": amr}}.By(c.Actor))
	})
	if isUnique(err) {
		return store.SsoConnection{}, conflict("Esta organización ya tiene una conexión SSO.")
	}
	return conn, err
}

// ProbeSSO comprueba el descubrimiento del proveedor sin guardar nada. No ve el secreto: la prueba completa es una entrada
// de prueba con la conexión guardada en borrador (SSOTestPassed).
func (s *Service) ProbeSSO(ctx context.Context, c Caller, org store.Organization, issuer string) (sso.Discovery, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return sso.Discovery{}, err
	}
	if err := s.enterprise(c); err != nil {
		return sso.Discovery{}, err
	}
	d, err := s.ssoDeps()
	if err != nil {
		return sso.Discovery{}, err
	}
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if err := d.Client.CheckIssuer(issuer); err != nil {
		return sso.Discovery{}, invalid("%s", capitalize(err.Error())+".")
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	disc, perr := d.Client.Probe(pctx, issuer)
	s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionTested, ResourceKind: "sso_connection", ResourceID: org.Slug, IP: c.IP, Result: resultOf(perr),
		Detail: map[string]any{"prueba": "descubrimiento", "emisor": issuer}}.By(c.Actor))
	if perr != nil {
		return disc, invalid("El proveedor no respondió como un OIDC válido: %v", perr)
	}
	return disc, nil
}

func resultOf(err error) string {
	if err != nil {
		return audit.Failed
	}
	return audit.OK
}

// SSOTestPassed anota que una entrada de prueba salió bien con la configuración actual: activar la conexión lo exige.
func (s *Service) SSOTestPassed(ctx context.Context, c Caller, org store.Organization, connID uuid.UUID, domain string) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		conn, err := q.GetSSOConnection(ctx, connID)
		if err != nil || conn.OrgID != org.ID {
			return notFound("Esa conexión no existe.")
		}
		if err := q.MarkSSOConnectionTested(ctx, connID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionTested, ResourceKind: "sso_connection", ResourceID: connID.String(), IP: c.IP,
			Detail: map[string]any{"prueba": "entrada", "dominio": domain}}.By(c.Actor))
	})
}

// ActivateSSO activa la conexión: hace falta una entrada de prueba que haya salido bien y al menos un dominio verificado admitido.
func (s *Service) ActivateSSO(ctx context.Context, c Caller, org store.Organization) error {
	return s.ssoState(ctx, c, org, func(q *store.Queries, conn store.SsoConnection, cur store.Organization) error {
		if err := s.adminMade(ctx, q, conn.CreatedBy); err != nil {
			return err
		}
		if conn.State == "active" {
			return nil
		}
		if !conn.TestedAt.Valid {
			return invalid("Prueba la conexión antes de activarla: una entrada de prueba que salga bien.")
		}
		allowed, err := activeDomains(ctx, q, conn)
		if err != nil {
			return err
		}
		if len(allowed) == 0 {
			return invalid("Admite al menos un dominio verificado antes de activarla.")
		}
		if err := q.SetSSOConnectionState(ctx, store.SetSSOConnectionStateParams{ID: conn.ID, State: "active"}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionActivated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"dominios": allowed}}.By(c.Actor))
	})
}

// DeactivateSSO deja la conexión en borrador. Con «exigir SSO» encendido no se puede: sería dejar a todos fuera.
func (s *Service) DeactivateSSO(ctx context.Context, c Caller, org store.Organization) error {
	return s.ssoState(ctx, c, org, func(q *store.Queries, conn store.SsoConnection, cur store.Organization) error {
		if conn.State != "active" {
			return nil
		}
		if cur.RequireSso {
			return invalid("Apaga «Exigir inicio de sesión único» antes de desactivar la conexión.")
		}
		if err := q.SetSSOConnectionState(ctx, store.SetSSOConnectionStateParams{ID: conn.ID, State: "draft"}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionDeactivated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP}.By(c.Actor))
	})
}

// DeleteSSO borra la conexión y las identidades que entraban por ella. Quien solo tenía SSO se queda sin forma de entrar
// hasta que registre otra o un administrador le dé un enlace de recuperación.
func (s *Service) DeleteSSO(ctx context.Context, c Caller, org store.Organization) error {
	return s.ssoState(ctx, c, org, func(q *store.Queries, conn store.SsoConnection, cur store.Organization) error {
		if cur.RequireSso {
			return invalid("Apaga «Exigir inicio de sesión único» antes de borrar la conexión.")
		}
		// Cada persona que pierde esa forma de entrar recibe su aviso de seguridad.
		handles, err := q.ListHandlesWithIdentity(ctx, "sso:"+conn.ID.String())
		if err != nil {
			return err
		}
		n, err := q.DeleteIdentitiesOfProvider(ctx, "sso:"+conn.ID.String())
		if err != nil {
			return err
		}
		for _, h := range handles {
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.IdentityUnlinked, ResourceKind: "user", ResourceID: h, IP: c.IP,
				Detail: map[string]any{"proveedor": "sso:" + conn.ID.String(), "por": c.Actor.Handle}}.By(c.Actor)); err != nil {
				return err
			}
		}
		if _, err := q.DeleteSSOConnection(ctx, conn.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOConnectionDeleted, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
			Detail: map[string]any{"emisor": conn.Issuer, "identidades_borradas": n}}.By(c.Actor))
	})
}

// SetRequireSSO enciende o apaga «exigir SSO». Encenderlo pide una conexión activa y que quien lo enciende ya tenga una
// sesión SSO reciente de la organización (si es miembro): no expulsa a nadie, pero no puede dejar fuera a quien lo pulsa.
// Los tokens que ya existen dejan de valer en la organización hasta que se autoricen (authz/sso_tokens.go); la base avisa a
// sus dueños (migración 20261231730100).
func (s *Service) SetRequireSSO(ctx context.Context, c Caller, org store.Organization, on bool) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	has, err := s.az.HasSSOSession(ctx, c.Actor, org.ID)
	if err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return notFound("Esa organización no existe.")
		}
		if cur.RequireSso == on {
			return nil
		}
		if on {
			conn, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
			if err != nil || conn.State != "active" {
				return invalid("Activa la conexión antes de exigir el inicio de sesión único.")
			}
			if _, merr := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID}); merr == nil && !has {
				return invalid("Para exigirlo tienes que haber entrado tú con SSO: abre «Entrar con SSO» desde esta pantalla y vuelve.")
			}
		}
		if err := q.SetOrgRequireSSO(ctx, store.SetOrgRequireSSOParams{ID: org.ID, RequireSso: on}); err != nil {
			return err
		}
		action := audit.SSORequired
		if !on {
			action = audit.SSONotRequired
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP}.By(c.Actor))
	})
}

// RotateSSOEntryKey cambia la clave de la dirección de entrada de la organización: la anterior deja de abrirla. No toca la
// conexión ni lo que está registrado en el proveedor (retorno, ACS y metadatos no llevan la clave).
func (s *Service) RotateSSOEntryKey(ctx context.Context, c Caller, org store.Organization) error {
	return s.ssoState(ctx, c, org, func(q *store.Queries, conn store.SsoConnection, cur store.Organization) error {
		if err := q.RotateSSOEntryKey(ctx, cur.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSOEntryKeyRotated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP}.By(c.Actor))
	})
}

// ssoState corre fn sobre la conexión de la organización y la organización, en una transacción y con permiso de dueño.
func (s *Service) ssoState(ctx context.Context, c Caller, org store.Organization, fn func(q *store.Queries, conn store.SsoConnection, cur store.Organization) error) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return notFound("Esa organización no existe.")
		}
		conn, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Esta organización todavía no tiene una conexión SSO.")
		}
		if err != nil {
			return err
		}
		return fn(q, conn, cur)
	})
}

// activeDomains son los dominios que la conexión admite y la organización tiene verificados.
func activeDomains(ctx context.Context, q *store.Queries, conn store.SsoConnection) ([]string, error) {
	verified, err := q.ListVerifiedOrgDomains(ctx, conn.OrgID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range verified {
		if contains(conn.AllowedDomains, d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// ---- dominios ----

// DomainChallenge es lo que hay que publicar en el DNS para verificar un dominio.
type DomainChallenge struct {
	Host  string
	Value string
}

// ChallengeOf devuelve el registro TXT que verifica un dominio.
func ChallengeOf(d store.OrgDomain) DomainChallenge {
	return DomainChallenge{Host: sso.ChallengeHost(d.Domain), Value: sso.ChallengeValue(d.Token)}
}

// AddOrgDomain reclama un dominio para la organización; queda pendiente hasta que se publique su registro TXT.
func (s *Service) AddOrgDomain(ctx context.Context, c Caller, org store.Organization, raw string) (store.OrgDomain, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return store.OrgDomain{}, err
	}
	if err := s.enterprise(c); err != nil {
		return store.OrgDomain{}, err
	}
	domain, err := sso.NormalizeDomain(raw)
	if err != nil {
		return store.OrgDomain{}, invalid("%s", capitalize(err.Error())+".")
	}
	var d store.OrgDomain
	err = s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if n, err := q.ListOrgDomains(ctx, org.ID); err != nil {
			return err
		} else if len(n) >= 20 {
			return invalid("Una organización admite hasta 20 dominios.")
		}
		if d, err = q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: org.ID, Domain: domain, Token: sso.NewToken(), CreatedBy: &c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSODomainAdded, ResourceKind: "org_domain", ResourceID: domain, IP: c.IP}.By(c.Actor))
	})
	if isUnique(err) {
		return store.OrgDomain{}, conflict("Ya reclamaste el dominio %s.", domain)
	}
	return d, err
}

// VerifyOrgDomain consulta el DNS y, si el reto está publicado, verifica el dominio. Devuelve false (sin error) si todavía
// no se ve el registro: el DNS tarda en propagarse. Un dominio ya verificado por otra organización no se puede verificar.
func (s *Service) VerifyOrgDomain(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) (bool, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return false, err
	}
	if err := s.enterprise(c); err != nil {
		return false, err
	}
	deps, err := s.ssoDeps()
	if err != nil {
		return false, err
	}
	d, err := s.q.GetOrgDomain(ctx, store.GetOrgDomainParams{ID: id, OrgID: org.ID})
	if err != nil {
		return false, notFound("Ese dominio no existe.")
	}
	if d.VerifiedAt.Valid {
		return true, nil
	}
	dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ok, lerr := sso.CheckDomain(dctx, deps.DNS, d.Domain, d.Token)
	if lerr != nil || !ok {
		why := fmt.Sprintf("No vemos el registro TXT en %s todavía. El DNS puede tardar en propagarse.", sso.ChallengeHost(d.Domain))
		if lerr != nil {
			why = "No pudimos consultar el DNS de " + sso.ChallengeHost(d.Domain) + "."
		}
		_ = s.q.RecordOrgDomainCheck(ctx, store.RecordOrgDomainCheckParams{ID: d.ID, LastCheckError: why})
		return false, nil
	}
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		n, err := q.VerifyOrgDomain(ctx, d.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSODomainVerified, ResourceKind: "org_domain", ResourceID: d.Domain, IP: c.IP}.By(c.Actor))
	})
	if isUnique(err) {
		return false, conflict("Otra organización ya verificó %s. Si el dominio es tuyo, escríbele a quien administra esta instalación.", d.Domain)
	}
	return err == nil, err
}

// RemoveOrgDomain quita un dominio (verificado o no). Si la conexión lo admitía, deja de admitirlo; una conexión activa no
// puede quedarse sin dominios.
func (s *Service) RemoveOrgDomain(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		d, err := q.GetOrgDomain(ctx, store.GetOrgDomainParams{ID: id, OrgID: org.ID})
		if err != nil {
			return notFound("Ese dominio no existe.")
		}
		if conn, err := q.GetSSOConnectionOfOrg(ctx, org.ID); err == nil && contains(conn.AllowedDomains, d.Domain) {
			if conn.State == "active" {
				if left, _ := activeDomains(ctx, q, conn); len(left) <= 1 && contains(left, d.Domain) {
					return invalid("Es el último dominio de una conexión activa: desactiva la conexión antes de quitarlo.")
				}
			}
			if err := q.RemoveDomainFromSSOConnection(ctx, store.RemoveDomainFromSSOConnectionParams{OrgID: org.ID, Column2: d.Domain}); err != nil {
				return err
			}
		}
		if d.VerifiedAt.Valid { // sin ningún dominio, la regla de miembros no dejaría entrar a nadie
			on, err := q.GetOrgMemberDomainOnly(ctx, org.ID)
			if err != nil {
				return err
			}
			cur, err := q.GetOrgBySlug(ctx, org.Slug)
			if err != nil {
				return err
			}
			if on || cur.MailVerifiedDomainsOnly {
				left, err := q.ListVerifiedOrgDomains(ctx, org.ID)
				if err != nil {
					return err
				}
				if len(left) <= 1 && on {
					return invalid("Es el último dominio verificado y los miembros están limitados a tus dominios: apaga antes esa regla.")
				}
				if len(left) <= 1 { // sin ninguno, no saldría ningún aviso por correo
					return invalid("Es el último dominio verificado y los avisos por correo solo salen a tus dominios: apaga antes esa regla.")
				}
			}
		}
		if _, err := q.DeleteOrgDomain(ctx, store.DeleteOrgDomainParams{ID: id, OrgID: org.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.SSODomainRemoved, ResourceKind: "org_domain", ResourceID: d.Domain, IP: c.IP,
			Detail: map[string]any{"estaba_verificado": d.VerifiedAt.Valid}}.By(c.Actor))
	})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
