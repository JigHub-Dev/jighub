package quota_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/quota"
)

// El espacio de los planes base lo pone la instalación y el de pago su plan; el resumen enseña el total del dueño, y la auditoría
// acota la consulta.
func TestEspacioDelPlanYAuditoria(t *testing.T) {
	e := newEnv(t, true, "gratis")
	ctx := context.Background()
	storage := func(want *int) {
		t.Helper()
		l, err := e.svc.Limits(ctx, e.q, e.org.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := l.Limit[quota.StorageMB]
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("límite de espacio: %v, quería %v", got, want)
		}
	}
	storage(nil) // sin JIGHUB_OWNER_STORAGE_MB no hay tope
	e.svc.StorageBaseMB = 500
	storage(ptr(500))
	e.svc.StorageUsed = func(context.Context, uuid.UUID) (int64, error) { return 500 << 20, nil }
	sum, err := e.svc.Summarize(ctx, e.q, e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range sum.Lines {
		if ln.Resource == quota.StorageMB && (ln.Used != 500 || ln.Over) {
			t.Errorf("almacenamiento: %+v", ln)
		}
	}
	e.setPlan(t, "equipo")
	p, err := e.q.GetPlan(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	storage(quota.PlanLimit(p, quota.StorageMB)) // uno de pago trae el suyo
	e.setPlan(t, "gratis")

	now := time.Now()
	since, err := e.svc.AuditSince(ctx, e.org.ID, now)
	if err != nil || !since.Equal(now.AddDate(0, 0, -30)) {
		t.Errorf("gratis consulta 30 días: %v %v", since, err)
	}
	if since, err := quota.New(e.pool, false).AuditSince(ctx, e.org.ID, now); err != nil || !since.IsZero() {
		t.Errorf("sin cuota no hay tope: %v %v", since, err)
	}
}

func ptr(n int) *int { return &n }
