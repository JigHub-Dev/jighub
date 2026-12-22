package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Un cambio traído de git o entrado por fuera con autor «ana» no es de la cuenta @ana: jighub no compara nombres.
func TestExternalLandNamedLikeAnAccountIsNotHers(t *testing.T) {
	e := newEnv(t)
	e.external(t, e.proj, 1, "git", "ana", "importado", time.Hour)
	e.external(t, e.proj, 2, "ana", "", "por socket", time.Hour)
	st, err := e.svc.Stats(e.ctx, community.Handles([]store.User{e.ana}), []uuid.UUID{e.proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	if st.Lands != 0 {
		t.Fatalf("la cuenta @ana no hizo ninguno de esos cambios y se le cuentan %d", st.Lands)
	}
}
