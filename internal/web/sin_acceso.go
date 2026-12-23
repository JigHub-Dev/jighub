package web

import (
	"context"

	"jighub/internal/config"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) selfServiceHelp() vbase.SelfServiceHelp {
	return vbase.SelfServiceHelp{Cloud: s.cfg.Mode == config.ModeCloud, Mail: s.accessMail != nil, Contact: s.cfg.AbuseContact}
}

func withSelfService(ctx context.Context, h vbase.SelfServiceHelp) context.Context {
	return context.WithValue(ctx, vbase.KeySelfService{}, h)
}
