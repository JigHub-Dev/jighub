package accounts

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// SettingOAuthRegistration es el ajuste que abre el registro dinámico de clientes OAuth ("true"); sin fila, está cerrado.
const SettingOAuthRegistration = "oauth_dynamic_registration"

// SetOAuthRegistration abre o cierra el registro dinámico de clientes OAuth. Solo quien administra la instalación.
func (s *Service) SetOAuthRegistration(ctx context.Context, c Caller, open bool) error {
	if err := s.mustAdmin(ctx, c, "registro de aplicaciones"); err != nil { // idioma: no, recurso de la auditoría
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		by := c.Actor.ID
		if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: SettingOAuthRegistration, Value: strconv.FormatBool(open), UpdatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.OAuthRegistrationChanged, ResourceKind: "instance", ResourceID: SettingOAuthRegistration, IP: c.IP,
			Detail: map[string]any{"abierto": open}}.By(c.Actor))
	})
}
