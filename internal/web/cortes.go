package web

import (
	"context"

	"jighub/internal/cortejigd"
)

// RunCuts manda a jigd los cortes apuntados (internal/cortejigd) hasta que se apague.
func (s *Server) RunCuts(ctx context.Context) { s.cortes.Run(ctx) }

// Cuts es quien manda los cortes; la cola lo reintenta (jobs.WithCuts).
func (s *Server) Cuts() *cortejigd.Cortes { return s.cortes }
