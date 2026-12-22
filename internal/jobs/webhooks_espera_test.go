package jobs

import (
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Lo que pide el destino (429) solo alarga la espera, y vale para un reintento.
func TestLaEsperaPedidaPorElDestino(t *testing.T) {
	w := &deliverWebhookWorker{}
	job := &river.Job[DeliverWebhookArgs]{JobRow: &rivertype.JobRow{ID: 7, Attempt: 1}}
	w.waits.Store(job.ID, 10*time.Minute)
	if d := time.Until(w.NextRetry(job)); d < 9*time.Minute {
		t.Fatalf("con retry_after: %v", d)
	}
	if d := time.Until(w.NextRetry(job)); d > time.Minute {
		t.Fatalf("sin él: %v", d)
	}
}
