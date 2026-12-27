package auth

import (
	"context"
	"log/slog"

	"jighub/internal/accounts"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// SSOAllowed dice si la conexión sirve aquí: en la nube, solo la que puso la administración de la instalación.
func (s *Service) SSOAllowed(ctx context.Context, conn store.SsoConnection) (bool, error) {
	if !s.EnterpriseAdminOnly {
		return true, nil
	}
	return accounts.ByAdmin(ctx, s.q, conn.CreatedBy)
}

// CloseOrdinarySSO se llama al arrancar la nube: cierra las sesiones abiertas con conexiones que ya no sirven y deja escrito
// qué cuentas no tienen otra forma de entrar, para que la administración les dé un enlace.
func (s *Service) CloseOrdinarySSO(ctx context.Context) error {
	if !s.EnterpriseAdminOnly {
		return nil
	}
	ctx = rls.Maintenance(ctx, "empresas: cerrar lo entrado por SSO que no puso la administración") // idioma: no
	n, err := s.q.DeleteSessionsOfClosedSSO(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Warn("sesiones cerradas: entraron por un SSO que no puso la administración", "sesiones", n)
	}
	only, err := s.q.ListHandlesOnlyInClosedSSO(ctx)
	if err == nil && len(only) > 0 {
		slog.Warn("cuentas que solo tenían un SSO que ya no sirve: necesitan un enlace (jighub admin enlace)", "cuentas", only)
	}
	return err
}
