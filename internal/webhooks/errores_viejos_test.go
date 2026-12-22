package webhooks_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"jighub/internal/dbtest"
)

// La limpieza de los errores viejos: fuera las direcciones de las entregas sin respuesta; lo demás queda igual.
func TestLimpiezaDeErroresViejos(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	raw, err := os.ReadFile("../../migrations/20261231375000_webhooks_errores_viejos.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Una tabla temporal con las columnas que toca: tapa a la de verdad dentro de esta transacción.
	for _, q := range []string{
		"CREATE TEMP TABLE webhook_deliveries (id int, status_code int, error text, attempt_log jsonb) ON COMMIT DROP",
		`INSERT INTO webhook_deliveries VALUES
			(1, NULL, 'dial tcp 10.0.0.7:80: connect: connection refused',
				'[{"n":1,"error":"lookup x on 127.0.0.53:53: no such host"},{"n":2,"status":500,"error":"read tcp 10.0.0.1"},{"n":3,"error":"no respondió a tiempo (10 s)"}]'),
			(2, 500, 'el destino habló de dial up', '[]'),
			(3, NULL, 'no se pudo conectar con el destino', '[]')`,
		up,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var got string
	if err := tx.QueryRow(ctx, "SELECT string_agg(error || ' ' || attempt_log::text, E'\\n' ORDER BY id) FROM webhook_deliveries").Scan(&got); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"10.0.0.7", "127.0.0.53"} {
		if strings.Contains(got, gone) {
			t.Errorf("sigue %s en %s", gone, got)
		}
	}
	for _, kept := range []string{"read tcp 10.0.0.1", "no respondió a tiempo", "dial up", "no se pudo conectar con el destino"} {
		if !strings.Contains(got, kept) {
			t.Errorf("se perdió %q en %s", kept, got)
		}
	}
	if strings.Index(got, `"n": 1`) > strings.Index(got, `"n": 2`) || strings.Index(got, `"n": 2`) > strings.Index(got, `"n": 3`) {
		t.Errorf("cambió el orden de los intentos: %s", got)
	}
}
