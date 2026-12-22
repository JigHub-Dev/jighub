package migrate

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// Con las migraciones apagadas no se empieza ni se reanuda ninguna: el servicio no tiene base ni orígenes y aun así contesta.
func TestMigrarApagado(t *testing.T) {
	s := &Service{Off: true}
	ctx, c := context.Background(), accounts.Caller{}
	_, start := s.Start(ctx, c, StartRequest{})
	_, resume := s.Resume(ctx, c, uuid.New(), "")
	for name, err := range map[string]error{"empezar": start, "reanudar": resume} {
		if err == nil || err.Error() != Soon {
			t.Errorf("%s: %v", name, err)
		}
	}
}
