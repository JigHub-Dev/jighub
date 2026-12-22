package jobs

import (
	"context"
	"testing"

	"github.com/riverqueue/river"

	"jighub/internal/dbtest"
)

// Una entrega pendiente sin trabajo se reencola; con su trabajo descartado, se da por fallida.
func TestEntregasHuerfanas(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	one := func(sql string, args ...any) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	org := one(`INSERT INTO organizations (slug, name) VALUES ('acme', 'Acme') RETURNING id::text`)
	hook := one(`INSERT INTO webhooks (org_id, name, url, secret_sealed) VALUES ($1, 'h', 'https://ejemplo.test', '\x00') RETURNING id::text`, org)
	add := func() string {
		return one(`INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, created_at)
VALUES ($1, gen_random_uuid(), 'ping', '{}', now() - interval '10 minutes') RETURNING id::text`, hook)
	}
	sinTrabajo, descartada := add(), add()
	if _, err := pool.Exec(ctx, `INSERT INTO river_job (kind, state, args, max_attempts, queue, finalized_at)
VALUES ('deliver_webhook', 'discarded', jsonb_build_object('delivery_id', $1::text), 6, 'webhooks', now())`, descartada); err != nil {
		t.Fatal(err)
	}
	var again []string
	w := &sweepOrphansWorker{pool: pool, webhooks: true}
	if err := w.sweep(ctx, orphanAge, func(_ context.Context, a river.JobArgs) error {
		again = append(again, a.(DeliverWebhookArgs).DeliveryID.String())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(again) != 1 || again[0] != sinTrabajo {
		t.Errorf("reencoladas: %v, quería %s", again, sinTrabajo)
	}
	if got := one(`SELECT state FROM webhook_deliveries WHERE id = $1`, descartada); got != "failed" {
		t.Errorf("la descartada quedó %q", got)
	}
}
