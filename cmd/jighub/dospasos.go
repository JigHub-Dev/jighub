package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/twofactor"
)

// adminResetTwoFactor es la salida de emergencia de quien administra el servidor: quita el TOTP y los códigos de
// recuperación de una cuenta que perdió el teléfono y los códigos. Queda en la auditoría de accesos.
func adminResetTwoFactor(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string) error {
	if len(args) != 1 {
		return errors.New("uso: jighub admin dos-pasos-quitar <usuario>")
	}
	handle := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args[0])), "@")
	u, err := store.New(pool).GetUserByHandle(ctx, handle)
	if err != nil {
		return fmt.Errorf("no existe la cuenta @%s", handle)
	}
	master, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if err := twofactor.New(pool, master).Reset(ctx, u); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Verificación en dos pasos quitada de @%s. Puede entrar con GitHub, Google o un enlace de recuperación y volver a activarla.\n", u.Handle)
	return nil
}
