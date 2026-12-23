package accounts

// Aprovisionamiento SCIM 2.0: tokens de la organización y la identidad con la que actúa el proveedor de identidad.
//
// Un token SCIM (jh_scim_ + 40 alfanuméricos) lo crea un dueño humano, se muestra una sola vez, solo se guarda su SHA-256 y
// siempre vence (90 días como máximo). Solo vale en /scim/v2/{org}/ de su propia organización. Lo que hace el proveedor
// (scim_users.go y scim_groups.go) se audita en la misma transacción con actor_kind «scim» y el id del token.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
)

const (
	// ScimPrefix es el prefijo reconocible por los escáneres de secretos.
	ScimPrefix = "jh_scim_"
	// ScimMaxTTL es el vencimiento máximo (y por defecto) de un token SCIM.
	ScimMaxTTL = 90 * 24 * time.Hour

	scimSecretLen    = 40
	scimMaxActive    = 5
	scimEventsOnPage = 15
)

// ErrScimUnauthorized es la respuesta ante un token SCIM desconocido, vencido, revocado o de otra organización. No dice cuál.
var ErrScimUnauthorized = errors.New("token SCIM no válido")

// ScimPrincipal es quien actúa tras autenticar un token SCIM: la organización del token y nada más.
type ScimPrincipal struct {
	Org         store.Organization
	TokenID     uuid.UUID
	TokenName   string
	DefaultRole authz.Role // rol de organización de quien SCIM suma sin pedir uno
	IP          string
	// Admin: el token lo creó la administración de la instalación. Sin eso, las altas siguen el modo de registro, el tope y los
	// límites, y solo con correos de los dominios que la organización tiene verificados.
	Admin     bool
	CreatedBy *uuid.UUID
}

// event arma una línea de auditoría hecha por el token SCIM (sin actor de cuenta).
func (p ScimPrincipal) event(action, kind, id string, detail map[string]any) audit.Event {
	tid := p.TokenID
	if detail == nil {
		detail = map[string]any{}
	}
	detail["token"] = p.TokenName
	return audit.Event{OrgID: &p.Org.ID, ActorKind: audit.ActorScim, TokenID: &tid, Action: action, ResourceKind: kind, ResourceID: id, IP: p.IP, Detail: detail}
}

// CreateScimToken emite un token SCIM. Solo dueños humanos (org.security). Devuelve el secreto: solo existe ahora.
// ttl 0 es el máximo (90 días); role vacío es contributor y nunca puede ser owner.
func (s *Service) CreateScimToken(ctx context.Context, c Caller, org store.Organization, name string, ttl time.Duration, role authz.Role) (string, store.ScimToken, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return "", store.ScimToken{}, err
	}
	if err := s.enterprise(c); err != nil {
		return "", store.ScimToken{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return "", store.ScimToken{}, invalid("Ponle un nombre al token (hasta 80 caracteres), por ejemplo el del proveedor de identidad.")
	}
	rules, err := RulesOfOrg(rls.WithOrg(ctx, org.ID), s.q, org.ID)
	if err != nil {
		return "", store.ScimToken{}, err
	}
	instance, err := politica.Read(ctx, s.q)
	if err != nil {
		return "", store.ScimToken{}, err
	}
	most := ScimMaxTTL
	if rules.MaxTokenDays != nil {
		most = min(most, time.Duration(*rules.MaxTokenDays)*24*time.Hour)
	}
	if life := instance.TokenLife(); life > 0 {
		most = min(most, life)
	}
	if ttl == 0 {
		ttl = most
	}
	if ttl > most && most < ScimMaxTTL {
		return "", store.ScimToken{}, invalid("Las reglas de la organización o de la instalación admiten tokens de %d días como mucho.", int(most.Hours()/24))
	}
	if ttl < time.Hour || ttl > ScimMaxTTL {
		return "", store.ScimToken{}, invalid("El vencimiento va de 1 hora a %d días.", int(ScimMaxTTL.Hours()/24))
	}
	if role == "" {
		role = authz.RoleContributor
	}
	if r, err := scimRole(string(role), false); err != nil || r == "" {
		return "", store.ScimToken{}, invalid("SCIM suma gente como lector, contribuidor o mantenedor; el dueño se nombra a mano.")
	}
	raw := secret.New(ScimPrefix, scimSecretLen)
	var tok store.ScimToken
	can := s.allowed(c, authz.OrgSecurity, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) (err error) {
		if n, err := q.CountActiveScimTokens(ctx, org.ID); err != nil {
			return err
		} else if n >= scimMaxActive {
			return conflict("La organización ya tiene %d tokens SCIM vigentes: revoca alguno antes de crear otro.", scimMaxActive)
		}
		now := s.now()
		by := c.Actor.ID
		if tok, err = q.CreateScimToken(ctx, store.CreateScimTokenParams{OrgID: org.ID, Name: name, TokenHash: secret.Hash(raw), DefaultRole: string(role),
			CreatedBy: &by, CreatedAt: ts(now), ExpiresAt: ts(now.Add(ttl))}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ScimTokenCreated, ResourceKind: "scim_token", ResourceID: tok.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": name, "rol_por_defecto": role, "vence": tok.ExpiresAt.Time.UTC().Format(time.RFC3339)}}.By(c.Actor))
	})
	if err != nil {
		return "", store.ScimToken{}, err
	}
	return raw, tok, nil
}

// RevokeScimToken revoca un token SCIM de la organización. Solo dueños humanos.
func (s *Service) RevokeScimToken(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	can := s.allowed(c, authz.OrgSecurity, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		by := c.Actor.ID
		n, err := q.RevokeScimToken(ctx, store.RevokeScimTokenParams{ID: id, OrgID: org.ID, RevokedBy: &by})
		if err != nil {
			return err
		}
		if n == 0 {
			return notFound("Ese token SCIM ya no existe o ya estaba revocado.")
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ScimTokenRevoked, ResourceKind: "scim_token", ResourceID: id.String(), IP: c.IP}.By(c.Actor))
	})
}

// ScimTokens lista los tokens SCIM no revocados (también los vencidos, para verlos en pantalla). Solo dueños humanos.
func (s *Service) ScimTokens(ctx context.Context, c Caller, org store.Organization) ([]store.ScimToken, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	if err := s.enterprise(c); err != nil {
		return nil, err
	}
	var out []store.ScimToken
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		out, err = q.ListScimTokens(ctx, org.ID)
		return err
	})
	return out, err
}

// ScimEvent es una línea de lo que hizo el proveedor de identidad.
type ScimEvent struct {
	At       time.Time
	Action   string
	Result   string
	Resource string
	IP       string
	Token    string
	// Enlaces de invitación que anuló (la baja de una persona).
	Invitations int
}

// ScimEvents devuelve los últimos eventos SCIM de la organización (30 días). Solo dueños humanos.
func (s *Service) ScimEvents(ctx context.Context, c Caller, org store.Organization) ([]ScimEvent, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	if err := s.enterprise(c); err != nil {
		return nil, err
	}
	var rows []store.ListScimEventsRow
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		rows, err = q.ListScimEvents(ctx, store.ListScimEventsParams{OrgID: &org.ID, Limit: scimEventsOnPage})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]ScimEvent, 0, len(rows))
	for _, r := range rows {
		e := ScimEvent{At: r.At.Time, Action: r.Action, Result: r.Result, Resource: strings.TrimSpace(r.ResourceKind + " " + r.ResourceID), IP: r.Ip}
		e.Token = detailString(r.Detail, "token")
		e.Invitations = detailInt(r.Detail, "invitaciones_anuladas")
		out = append(out, e)
	}
	return out, nil
}

// ScimAuthenticate valida el token de una petición a /scim/v2/{org}/. El token solo vale en su organización: con otra, o con
// cualquier fallo, la respuesta es la misma (ErrScimUnauthorized) y queda un registro de rechazo.
func (s *Service) ScimAuthenticate(ctx context.Context, orgSlug, raw, ip string) (ScimPrincipal, error) {
	slug := strings.ToLower(strings.TrimSpace(orgSlug))
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		// La dirección está escrita en el proveedor de identidad: tras cambiar el nombre sigue valiendo, con el mismo token.
		former, ok := FormerOrg(ctx, s.q, slug)
		if !ok {
			return ScimPrincipal{}, ErrScimUnauthorized
		}
		org, err = former, nil
	}
	if err != nil {
		return ScimPrincipal{}, err
	}
	// Solo un token que fue de esta organización deja rastro en su auditoría: con lo demás, cualquiera la llenaría desde fuera.
	reject := func() (ScimPrincipal, error) {
		known := false
		if err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
			known, err = q.ScimTokenKnown(ctx, store.ScimTokenKnownParams{OrgID: org.ID, TokenHash: secret.Hash(raw)})
			return err
		}); err != nil {
			return ScimPrincipal{}, err
		}
		if known {
			s.au.Log(ctx, audit.Event{OrgID: &org.ID, ActorKind: audit.ActorScim, Action: audit.ScimTokenRejected, ResourceKind: "scim", Result: audit.Denied, IP: ip})
		} else {
			slog.Info("scim: token que no es de la organización", "organización", org.Slug, "ip", ip)
		}
		return ScimPrincipal{}, ErrScimUnauthorized
	}
	if !strings.HasPrefix(raw, ScimPrefix) || len(raw) != len(ScimPrefix)+scimSecretLen {
		return reject()
	}
	var tok store.ScimToken
	err = s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if tok, err = q.GetScimTokenByHash(ctx, store.GetScimTokenByHashParams{OrgID: org.ID, TokenHash: secret.Hash(raw)}); err != nil {
			return err
		}
		return q.TouchScimToken(ctx, store.TouchScimTokenParams{ID: tok.ID, LastUsedIp: &ip})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return reject()
	}
	if err != nil {
		return ScimPrincipal{}, err
	}
	p := ScimPrincipal{Org: org, TokenID: tok.ID, TokenName: tok.Name, DefaultRole: authz.Role(tok.DefaultRole), IP: ip, CreatedBy: tok.CreatedBy}
	if tok.CreatedBy != nil {
		switch u, err := s.q.GetUser(ctx, *tok.CreatedBy); {
		case err == nil:
			p.Admin = u.IsInstanceAdmin && !u.DisabledAt.Valid
		case !errors.Is(err, pgx.ErrNoRows):
			return ScimPrincipal{}, err
		}
	}
	if s.EnterpriseAdminOnly && !p.Admin {
		s.au.Log(ctx, audit.Event{OrgID: &org.ID, ActorKind: audit.ActorScim, Action: audit.ScimTokenRejected, ResourceKind: "scim", Result: audit.Denied, IP: ip})
		return ScimPrincipal{}, EnterpriseClosed(s.Contact)
	}
	return p, nil
}

// scimRole interpreta un rol que manda el proveedor. Vacío es «sin rol pedido». El de dueño nunca se da por SCIM: si
// allowOwner es verdadero (la persona ya es dueña) se acepta solo para dejarlo como está.
func scimRole(v string, allowOwner bool) (authz.Role, error) {
	r := authz.Role(strings.ToLower(strings.TrimSpace(v)))
	switch r {
	case "":
		return "", nil
	case authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer:
		return r, nil
	case authz.RoleOwner:
		if allowOwner {
			return r, nil
		}
		return "", invalid("SCIM no puede dar el rol de dueño: el máximo es mantenedor. El dueño se nombra a mano.")
	}
	return "", invalid("El rol «%s» no existe: usa reader, contributor o maintainer.", v)
}
