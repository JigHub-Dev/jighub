package web

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/mcpsrv"
)

// mcpHandler arma /mcp: el servidor MCP, que usa jighub a través de la API (con el contexto de organización de cada ruta).
func (s *Server) mcpHandler() http.Handler {
	au := audit.New(s.q)
	return mcpsrv.New(mcpsrv.Deps{
		Authenticate: s.tokens.AuthenticateMCP,
		API:          s.diskGate(s.scope(s.api)), // /mcp entra siempre: el freno del disco está en cada llamada de dentro
		Internal:     api.Internal,
		Allow:        s.api.Allow,
		Charge:       s.api.Charge,
		Rejected: func(ctx context.Context, ip string) (time.Duration, bool) {
			retry, ok := s.api.BadToken(ip)
			if ok {
				au.Log(ctx, audit.Event{Action: audit.TokenRejected, ResourceKind: "mcp", Result: audit.Denied, IP: ip})
			}
			return retry, ok
		},
		MetadataURL: s.oauth.MCPMetadataURL(),
		Origin:      s.origin,
		Version:     Version,
		IssueImages: s.cfg.IssueImages,
	})
}
