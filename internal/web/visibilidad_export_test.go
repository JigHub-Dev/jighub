package web

import (
	"context"

	"jighub/internal/accounts"
)

// SyncVisibility es la pasada de mantenimiento que deja jig como dice jighub.
func (s *Server) SyncVisibility(ctx context.Context) { s.syncVisibility(ctx) }

// Accounts es el servicio de cuentas del servidor, con jig detrás.
func (s *Server) Accounts() *accounts.Service { return s.accounts }
