package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/terminalid"
	"jighub/internal/tokens"
)

// staleTerminal dice si la sesión de `jh` se aprobó hace más de lo que vive un token.
func (a *API) staleTerminal(c caller) bool {
	return c.token != nil && c.token.App != uuid.Nil && time.Since(c.actor.Token.Born) > tokens.MaxTTL
}

// ownToken dice si la credencial puede traer los permisos de archivos y avisos hacia fuera (issues y webhooks de
// organización): el token personal usado desde fuera, el token de un agente (también el que llega por /mcp) o la sesión de
// `jh`. Nunca una aplicación OAuth ni un cliente MCP autorizado por una persona. Que lleve el permiso se mira aparte.
func (a *API) ownToken(r *http.Request, c caller) bool {
	switch {
	case c.token == nil:
		return false
	case c.actor.Kind == "agent":
		return c.token.Audience == "" && strings.HasPrefix(c.token.Token.Prefix, tokens.PrefixAgent)
	case personalToken(r, c):
		return true
	}
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal || c.token.Audience != tokens.AudienceAPI || c.token.App == uuid.Nil {
		return false
	}
	return a.isTerminalApp(r.Context(), c.token.App)
}

// isTerminalApp dice si la aplicación es el programa de terminal.
func (a *API) isTerminalApp(ctx context.Context, id uuid.UUID) bool {
	app, err := a.d.Q.GetOAuthApp(ctx, id)
	return err == nil && app.ClientID == terminalid.ClientID
}
