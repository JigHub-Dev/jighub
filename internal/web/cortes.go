package web

import (
	"context"

	"jighub/internal/cortejigd"
	"jighub/internal/timbre"
)

// RunCuts manda a jigd los cortes apuntados (internal/cortejigd) hasta que se apague.
func (s *Server) RunCuts(ctx context.Context) { s.cortes.Run(ctx) }

// SetTimbre da quien avisa de lo que cambia en la base (internal/timbre): lo que lo escucha deja de preguntar cada pocos segundos.
func (s *Server) SetTimbre(t *timbre.Timbre) { s.timbre, s.cortes.Timbre = t, t }

// Cuts es quien manda los cortes; la cola lo reintenta (jobs.WithCuts).
func (s *Server) Cuts() *cortejigd.Cortes { return s.cortes }
