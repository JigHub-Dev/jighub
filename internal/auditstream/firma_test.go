package auditstream

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Recién cambiada la clave, el receptor comprueba con la vieja o con la nueva; pasado el plazo, solo con la nueva.
func TestFirmaConLaClaveAnterior(t *testing.T) {
	at := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s := &Service{master: bytes.Repeat([]byte{7}, 32), Now: func() time.Time { return at }}
	id := uuid.New()
	sealed, err := s.seal(id, "secret", "vieja")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{}`)
	row := store.AuditStream{ID: id, PreviousSecretSealed: sealed, PreviousSecretUntil: pgtype.Timestamptz{Time: at.Add(time.Hour), Valid: true}}
	header := s.signature(row, "nueva", body)
	for _, key := range []string{"nueva", "vieja"} {
		if err := webhooks.Verify(key, header, body, at, time.Minute); err != nil {
			t.Fatalf("con la %s: %v", key, err)
		}
	}
	at = at.Add(2 * time.Hour)
	if header = s.signature(row, "nueva", body); strings.Count(header, "v1=") != 1 {
		t.Fatalf("pasado el plazo sigue la anterior: %s", header)
	}
}
