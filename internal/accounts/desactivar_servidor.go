package accounts

// Desactivar y reactivar desde el servidor («jighub admin cuentas desactivar|reactivar»): quien está en la máquina no tiene
// cuenta de jighub, así que en la auditoría queda como el sistema. Lo demás es igual que desde Administración.

import (
	"context"

	"jighub/internal/store"
)

// SetDisabledFromServer es AdminSetDisabled sin persona que lo pida.
func (s *Service) SetDisabledFromServer(ctx context.Context, handle string, disabled bool) (store.User, error) {
	if !disabled {
		if u, err := s.notSuspended(ctx, handle); err != nil {
			return u, err
		}
	}
	return s.setDisabled(ctx, Caller{}, handle, disabled)
}
