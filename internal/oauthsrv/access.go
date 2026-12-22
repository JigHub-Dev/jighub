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
	eff := intersect(intersect(row.TokenScopes, row.GrantScopes), row.AppScopes)
	var perms []authz.Action
	for _, sc := range eff {
		if authz.IsTokenGrantable(authz.Action(sc)) {
			perms = append(perms, authz.Action(sc))
		}
	}
	if len(perms) == 0 {
		return tokens.Principal{}, tokens.ErrInvalidToken
	}
	// En mantenimiento: MCP autentica sin organización en el contexto y reutiliza a quien actúa en sus llamadas internas; si
	// aquí no se ven las organizaciones que piden aprobación, dejarían de exigirla.
	denied, err := s.q.OAuthDeniedOrgsForApp(rls.Maintenance(ctx, "token de aplicación: organizaciones que no la aprobaron"), row.AppID)
	if err != nil {
		return tokens.Principal{}, err
	}
	only, caps, removed, err := s.ceilings(ctx, row.AppID, row.UserID)
	if err != nil {
		return tokens.Principal{}, err
	}
	denied = append(denied, removed...)
	_ = s.q.TouchOAuthToken(ctx, row.TokenID)
	_ = s.q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: row.GrantID, LastUsedIp: &ip})

	sc := authz.TokenScope{ID: row.TokenID, Permissions: map[authz.Action]bool{}, OrgIDs: orgSet(row.OrgIds), DenyOrgs: orgSet(denied), Only: only, Ceilings: caps,
		Born: row.GrantCreatedAt.Time} // se renueva solo: sin Expires
	for _, p := range perms {
		sc.Permissions[p] = true
	}
	if len(row.ProjectIds) > 0 {
		sc.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range row.ProjectIds {
			sc.ProjectIDs[id] = true
		}
	}
	names := make([]string, len(perms))
	for i, p := range perms {
		names[i] = string(p)
	}
	tok := store.ApiToken{ID: row.TokenID, UserID: row.UserID, Name: row.AppName, Prefix: PrefixAccess, Permissions: names, ProjectIds: row.ProjectIds,
		CreatedAt: row.TokenCreatedAt, ExpiresAt: row.TokenExpiresAt}
	actor := authz.Actor{ID: row.UserID, Kind: row.UserKind, Handle: row.Handle, Admin: row.UserAdmin}.WithToken(sc)
	return tokens.Principal{Actor: actor, Token: tok, Audience: s.audienceOf(row.Resource), App: row.AppID}, nil
}
