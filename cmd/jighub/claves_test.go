package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/llaves"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// El inventario no enseña ningún valor y renovar una derivada deja otra en su sitio.
func TestAdminClaves(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	master := bytes.Repeat([]byte{61}, 32)
	cfg := config.Config{SecretKey: base64.StdEncoding.EncodeToString(master)}
	if _, err := tokens.NewKeyring(ctx, store.New(pool), master); err != nil {
		t.Fatal(err)
	}
	first, err := llaves.Cargar(ctx, pool, master, llaves.Baja, derivadas[llaves.Baja])
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := adminClaves(ctx, cfg, pool, nil, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"JIGHUB_SECRET_KEY", "actual", llaves.Baja} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en:\n%s", want, out.String())
		}
	}
	for _, secret := range [][]byte{master, first} {
		if strings.Contains(out.String(), base64.StdEncoding.EncodeToString(secret)) {
			t.Fatal("el inventario enseña una clave")
		}
	}
	if err := adminClaves(ctx, cfg, pool, []string{"renovar", "otra"}, &out); err == nil {
		t.Fatal("un nombre que no existe no se renueva")
	}
	if err := adminClaves(ctx, cfg, pool, []string{"renovar", llaves.Baja}, &out); err != nil {
		t.Fatal(err)
	}
	if again, err := llaves.Cargar(ctx, pool, master, llaves.Baja, derivadas[llaves.Baja]); err != nil || bytes.Equal(again, first) {
		t.Fatalf("renovada es otra: %v", err)
	}
}
