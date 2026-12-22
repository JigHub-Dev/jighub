package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// adminRemoveNetworks es la salida de emergencia de quien administra el servidor: quita el límite de redes de una
// organización cuando nadie puede entrar en la web a quitarlo. Queda en la auditoría.
func adminRemoveNetworks(ctx context.Context, pool *pgxpool.Pool, args []string) error {
	if len(args) != 1 {
		return errors.New("uso: jighub admin redes-quitar <organización>")
	}
	slug := strings.ToLower(strings.TrimSpace(args[0]))
	org, before, err := accounts.New(pool, authz.New(store.New(pool))).RemoveOrgNetworksFromServer(ctx, slug)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Quitado el límite de redes de la organización «%s»: ya se entra desde cualquier dirección.\nEstaban permitidas: %s\n",
		org.Slug, strings.Join(before, ", "))
	return nil
}
