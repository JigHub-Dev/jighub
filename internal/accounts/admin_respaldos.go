package accounts

import (
	"context"

	"jighub/internal/audit"
)

// AdminRequestBackup pide un respaldo: aquí se decide el permiso y se deja el evento; `ask` deja el pedido.
func (s *Service) AdminRequestBackup(ctx context.Context, c Caller, ask func() error) error {
	if err := s.mustAdminWithToken(ctx, c, "respaldos"); err != nil {
		return err
	}
	err := ask()
	ev := audit.Event{Action: audit.BackupRequested, ResourceKind: "instance", ResourceID: "respaldos", IP: c.IP}.By(c.Actor)
	if err != nil {
		ev.Result = audit.Failed
		s.au.Log(ctx, ev)
		return err
	}
	return audit.Record(ctx, s.q, ev)
}
