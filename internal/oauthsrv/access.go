package oauthsrv

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Authenticate valida un token de acceso `jh_oat_…` y devuelve a quien actúa, con el alcance del token. Lo llama
// tokens.Service.Authenticate, así que /api/v1 y el intercambio hacia jigd lo aceptan como a un token personal.
//
// El alcance es la intersección de lo que pidió el token, lo que la persona autorizó y lo que la aplicación tiene registrado hoy;
// después authz.Can lo intersecta con los derechos de la persona en cada decisión: un token nunca puede más que su titular.
// No distingue entre desconocido, vencido, revocado o de una cuenta desactivada.
func (s *Service) Authenticate(ctx context.Context, raw, ip string) (tokens.Principal, error) {
	if !strings.HasPrefix(raw, PrefixAccess) || len(raw) > 200 {
		return tokens.Principal{}, tokens.ErrInvalidToken
	}
	row, err := s.q.GetOAuthAccessToken(ctx, secret.Hash(raw))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tokens.Principal{}, tokens.ErrInvalidToken
		}
		return tokens.Principal{}, err
	}
	if row.UserKind == "agent" { // las aplicaciones actúan en nombre de personas
		return tokens.Principal{}, tokens.ErrInvalidToken
	}
	sc, perms, err := s.reachOf(ctx, grantFacts{Asked: row.TokenScopes, Granted: row.GrantScopes, Registered: row.AppScopes, Dynamic: row.AppDynamic,
		Resource: row.Resource, App: row.AppID, User: row.UserID, Orgs: row.OrgIds, Projects: row.ProjectIds})
	if err != nil {
		return tokens.Principal{}, err
	}
	if len(perms) == 0 {
		return tokens.Principal{}, tokens.ErrInvalidToken
	}
	_ = s.q.TouchOAuthToken(ctx, row.TokenID)
	_ = s.q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: row.GrantID, LastUsedIp: &ip})

	sc.ID, sc.Grant, sc.Born = row.TokenID, row.GrantID, row.GrantCreatedAt.Time // se renueva solo: sin Expires
	names := make([]string, len(perms))
	for i, p := range perms {
		names[i] = string(p)
	}
	tok := store.ApiToken{ID: row.TokenID, UserID: row.UserID, Name: row.AppName, Prefix: PrefixAccess, Permissions: names, ProjectIds: row.ProjectIds,
		CreatedAt: row.TokenCreatedAt, ExpiresAt: row.TokenExpiresAt}
	actor := authz.Actor{ID: row.UserID, Kind: row.UserKind, Handle: row.Handle, Admin: row.UserAdmin}.WithToken(sc)
	return tokens.Principal{Actor: actor, Token: tok, Audience: s.audienceOf(row.Resource), App: row.AppID}, nil
}

// grantFacts es lo que de una autorización hace falta para saber a qué llega un token suyo.
type grantFacts struct {
	Asked, Granted, Registered []string
	Dynamic                    bool
	Resource                   string
	App, User                  uuid.UUID
	Orgs, Projects             []uuid.UUID
}

// reachOf es el alcance, sin ID ni fechas, de un token que pide g.Asked; perms vacío: no le queda ningún permiso.
func (s *Service) reachOf(ctx context.Context, g grantFacts) (authz.TokenScope, []authz.Action, error) {
	var none authz.TokenScope
	eff := intersect(intersect(g.Asked, g.Granted), s.appCap(g.Dynamic, g.Resource, g.Registered))
	var perms []authz.Action
	for _, sc := range eff {
		// Lo de TerminalOnly solo está entre los alcances registrados del programa de terminal.
		if a := authz.Action(sc); authz.IsTokenGrantable(a) || authz.IsTerminalOnly(a) {
			perms = append(perms, authz.Action(sc))
		}
	}
	if len(perms) == 0 {
		return none, nil, nil
	}
	// En mantenimiento: MCP autentica sin organización en el contexto y reutiliza a quien actúa en sus llamadas internas; si
	// aquí no se ven las organizaciones que piden aprobación, dejarían de exigirla.
	denied, err := s.q.OAuthDeniedOrgsForApp(rls.Maintenance(ctx, "token de aplicación: organizaciones que no la aprobaron"), g.App) // idioma: no
	if err != nil {
		return none, nil, err
	}
	only, caps, removed, err := s.ceilings(ctx, g.App, g.User)
	if err != nil {
		return none, nil, err
	}
	denied = append(denied, removed...)
	if caps, err = s.capExtras(ctx, g.Registered, perms, caps); err != nil {
		return none, nil, err
	}
	sc := authz.TokenScope{Permissions: map[authz.Action]bool{}, OrgIDs: orgSet(g.Orgs), DenyOrgs: orgSet(denied), Only: only, Ceilings: caps}
	for _, p := range perms {
		sc.Permissions[p] = true
	}
	if len(g.Projects) > 0 {
		sc.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range g.Projects {
			sc.ProjectIDs[id] = true
		}
	}
	return sc, perms, nil
}

// LiveScope es a qué llega hoy, para account, la autorización grant en lo que toca a asked, para lo que se dejó pedido con ella y
// se hace después («Unir cuando pase»). ok false: ya no vale (revocada, sin ningún token vivo, de otra cuenta, o la aplicación
// retirada o de alguien suspendido) o no le queda ninguno de esos permisos. Mismas reglas que Authenticate. El ID del alcance es
// el de la autorización: con él cuentan los recortes de una organización y la autorización por SSO.
func (s *Service) LiveScope(ctx context.Context, account, grant uuid.UUID, asked []string) (authz.TokenScope, bool, error) {
	row, err := s.q.GetOAuthLiveGrant(rls.Maintenance(ctx, "unir cuando pase: la autorización con la que se pidió"), // idioma: no
		store.GetOAuthLiveGrantParams{ID: grant, UserID: account})
	if errors.Is(err, pgx.ErrNoRows) {
		return authz.TokenScope{}, false, nil
	}
	if err != nil {
		return authz.TokenScope{}, false, err
	}
	sc, perms, err := s.reachOf(ctx, grantFacts{Asked: asked, Granted: row.GrantScopes, Registered: row.AppScopes, Dynamic: row.AppDynamic,
		Resource: row.Resource, App: row.AppID, User: account, Orgs: row.OrgIds, Projects: row.ProjectIds})
	if err != nil || len(perms) == 0 {
		return authz.TokenScope{}, false, err
	}
	sc.ID, sc.Born = grant, row.GrantCreatedAt.Time
	return sc, true, nil
}
