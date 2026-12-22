package web

import "context"

// SyncVisibility es la pasada de mantenimiento que deja jig como dice jighub.
func (s *Server) SyncVisibility(ctx context.Context) { s.syncVisibility(ctx) }
