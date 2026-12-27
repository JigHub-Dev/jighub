package web

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/averia"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/mcpsrv"
	"jighub/internal/tokens"
)

// mcpHandler arma /mcp: el servidor MCP, que usa jighub a través de la API (con el contexto de organización de cada ruta).
func (s *Server) mcpHandler() http.Handler {
	au := audit.New(s.q)
	// averia: los 5xx de las llamadas de dentro salen completos y quedan en el registro.
	inside := averia.Wrap(s.gate.Wrap(s.diskGate(s.scope(s.liveAPI(s.api)))))
	s.api.SetBatchDispatch(inside) // las lecturas juntas (GET /api/v1/batch) entran por lo mismo que las de /mcp
	return mcpsrv.New(mcpsrv.Deps{
		Authenticate:  s.tokens.AuthenticateMCP,
		API:           inside, // /mcp entra siempre: el freno del disco y el del mantenimiento están en cada llamada de dentro
		Internal:      api.Internal,
		OncePerOrg:    api.OncePerOrg,
		Allow:         s.api.Allow,
		Charge:        s.api.Charge,
		RejectedLimit: s.api.BadTokensPerMinute,
		Rejected: func(ctx context.Context, ip string) (time.Duration, bool) {
			retry, ok := s.api.BadToken(ip)
			if ok {
				au.Log(ctx, audit.Event{Action: audit.TokenRejected, ResourceKind: "mcp", Result: audit.Denied, IP: ip})
			}
			return retry, ok
		},
		Language: func(ctx context.Context, pr tokens.Principal, accept string) idioma.Lengua {
			return s.api.LanguageOf(ctx, pr.Actor.ID, accept)
		},
		MetadataURL: s.oauth.MCPMetadataURL(),
		Origin:      s.origin,
		Version:     Version,
		IssueImages: s.cfg.IssueImages,
		Sites:       s.sites != nil,

		NoPhotoUpload: !s.cfg.PhotoUpload,
		SingleCompany: s.cfg.Mode != config.ModeCloud,
		Stopping:      s.apagado.contexto(),
	})
}
