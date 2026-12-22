package billing_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/billing"
	"jighub/internal/quota"
)

// Con el proveedor de pruebas nadie cambia de plan por su cuenta: ni el dueño ni el administrador por la vía de los dueños.
func TestSinCobroNadieSubeDePlan(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	svc := billing.New(e.pool, e.az, billing.Sim{}, quota.New(e.pool, true))
	for _, c := range []accounts.Caller{e.caller(e.owner), e.caller(e.admin)} {
		for _, plan := range []string{"equipo", "empresa", "autoalojado"} {
			_, err := svc.ChangePlan(ctx, c, e.org, plan)
			kind(t, err, accounts.KindForbidden, "cambiar a "+plan)
		}
		kind(t, svc.SetPaymentMethod(ctx, c, e.org, "tarjeta-4242"), accounts.KindForbidden, "método de pago")
		kind(t, svc.Cancel(ctx, c, e.org), accounts.KindForbidden, "cancelar")
		kind(t, svc.Resume(ctx, c, e.org), accounts.KindForbidden, "reanudar")
	}
	if s := e.sub(t, e.org.ID); s.PlanKey != "gratis" || s.TrialUsed || s.PaymentMethod != "" {
		t.Errorf("nada debía cambiar: %+v", s)
	}

	_, err := svc.AdminSetPlan(ctx, e.caller(e.owner), e.org, "empresa")
	kind(t, err, accounts.KindForbidden, "un dueño no usa la vía de la administración")
	if _, err := svc.AdminSetPlan(ctx, e.caller(e.admin), e.org, "empresa"); err != nil {
		t.Fatal(err)
	}
	if s := e.sub(t, e.org.ID); s.PlanKey != "empresa" || s.Status != "activa" || s.CurrentPeriodEnd.Valid || s.Provider != "admin" {
		t.Errorf("plan puesto por la administración: %+v", s)
	}
	// Lo que puso la administración no se retira ni se renueva.
	if n, err := svc.RevokeUnpaid(ctx); err != nil || n != 0 {
		t.Errorf("no había nada que retirar: %d %v", n, err)
	}
	if n, err := svc.RenewDue(ctx); err != nil || n != 0 {
		t.Errorf("no había nada que renovar: %d %v", n, err)
	}
	_, err = svc.AdminSetPlan(ctx, e.caller(e.admin), e.org, "no-existe")
	kind(t, err, accounts.KindInvalid, "plan que no existe")
}

// Los planes de pago que se consiguieron con el proveedor de pruebas pasan a Gratis; las facturas se conservan.
func TestRetirarPlanesSinCobro(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	own := e.caller(e.owner)
	e.usedTrial(t, e.org.ID)
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, own, e.org, "empresa"); err != nil {
		t.Fatal(err)
	}
	svc := billing.New(e.pool, e.az, billing.Sim{}, quota.New(e.pool, true))
	if n, err := svc.RevokeUnpaid(ctx); err != nil || n != 1 {
		t.Fatalf("una organización con plan sin cobro: %d %v", n, err)
	}
	if s := e.sub(t, e.org.ID); s.PlanKey != "gratis" || s.Status != "activa" || s.CurrentPeriodEnd.Valid || s.PaymentMethod != "" {
		t.Errorf("tras retirarlo: %+v", s)
	}
	invs, err := svc.View(ctx, own, e.org)
	if err != nil || len(invs.Invoices) != 1 || len(auditActions(t, e, "billing.plan.changed")) != 2 {
		t.Errorf("se conserva la factura y queda auditado: %+v %v", invs.Invoices, err)
	}
	if n, err := svc.RevokeUnpaid(ctx); err != nil || n != 0 {
		t.Errorf("la segunda pasada no hace nada: %d %v", n, err)
	}
}
