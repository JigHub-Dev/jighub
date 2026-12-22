package quota_test

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Migrar no toca el catálogo: el plan gratis conserva su límite de espacio (volver a una versión anterior lo encuentra), y el que
// rige aquí es el de la instalación, no el menor de los dos.
func TestElPlanGratisConservaSuLimiteTrasMigrar(t *testing.T) {
	pool := dbtest.Pool(t)
	p, err := store.New(pool).GetPlan(context.Background(), quota.PlanFree)
	if err != nil {
		t.Fatal(err)
	}
	if p.LimitStorageMb == nil || *p.LimitStorageMb != 500 {
		t.Fatalf("el plan gratis quedó con %v MB, quería 500", p.LimitStorageMb)
	}
	s := quota.New(pool, true)
	s.StorageBaseMB = 5120
	if got := s.LimitOf(p, quota.StorageMB); got == nil || *got != 5120 {
		t.Errorf("tope efectivo: %v, quería 5120", got)
	}
	s.StorageBaseMB = 0
	if got := s.LimitOf(p, quota.StorageMB); got != nil {
		t.Errorf("sin tope en la instalación: %d", *got)
	}
}
