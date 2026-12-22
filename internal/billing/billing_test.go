package billing_test

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// cobra es el proveedor de pruebas declarando que cobra: el recorrido de autoservicio que hará uno real.
type cobra struct{ billing.Sim }

func (cobra) Charges() bool { return true }

type env struct {
	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
	svc  *billing.Service
	acc  *accounts.Service
	now  time.Time

	admin, owner, maint, reader, outsider store.User
	org                                   store.Organization
}

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"}
}

func newEnv(t *testing.T, cloud bool) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	az := authz.New(q)
	qs := quota.New(pool, cloud)
	e := &env{pool: pool, q: q, az: az, svc: billing.New(pool, az, cobra{}, qs), acc: accounts.New(pool, az), now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
	e.acc.Quota = qs
	e.svc.Now = func() time.Time { return e.now }
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.admin, e.owner, e.maint, e.reader, e.outsider = mk("admin"), mk("dueno"), mk("mante"), mk("lector"), mk("fuera")
	if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: e.admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	e.admin, _ = q.GetUser(ctx, e.admin.ID)
	var err error
	if e.org, err = e.acc.CreateOrg(ctx, e.caller(e.admin), "acme", "Acme", false); err != nil {
		t.Fatal(err)
	}
	for u, r := range map[store.User]authz.Role{e.owner: authz.RoleOwner, e.maint: authz.RoleMaintainer, e.reader: authz.RoleReader} {
		if err := e.acc.AddMember(ctx, e.caller(e.admin), e.org, u.Handle, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.acc.AnswerOwnership(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) sub(t *testing.T, org uuid.UUID) store.OrgSubscription {
	t.Helper()
	s, err := e.q.GetOrgSubscription(context.Background(), org)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *env) usedTrial(t *testing.T, org uuid.UUID) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE org_subscriptions SET trial_used = true WHERE org_id = $1", org); err != nil {
		t.Fatal(err)
	}
}

func kind(t *testing.T, err error, k accounts.Kind, what string) {
	t.Helper()
	if accounts.KindOf(err) != k {
		t.Errorf("%s: error %v, se esperaba la clase %d", what, err, k)
	}
}

func TestNaceEnElPlanDeSuModo(t *testing.T) {
	for _, tc := range []struct {
		cloud bool
		plan  string
	}{{true, "gratis"}, {false, "autoalojado"}} {
		e := newEnv(t, tc.cloud)
		if got := e.sub(t, e.org.ID).PlanKey; got != tc.plan {
			t.Errorf("cloud=%v: la organización nueva nace en %q, se esperaba %q", tc.cloud, got, tc.plan)
		}
	}
}

func TestPlanesSoloEnCloud(t *testing.T) {
	e := newEnv(t, false)
	ctx := context.Background()
	if _, err := e.svc.ChangePlan(ctx, e.caller(e.owner), e.org, "equipo"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("en single no hay planes que cambiar: %v", err)
	}
	if err := e.svc.Cancel(ctx, e.caller(e.owner), e.org); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("en single no hay nada que cancelar: %v", err)
	}
	ov, err := e.svc.View(ctx, e.caller(e.owner), e.org)
	if err != nil || ov.Enabled || ov.CanEdit || ov.Summary.Enforced {
		t.Errorf("la vista de single debe mostrar el plan sin poder cambiarlo: %+v %v", ov, err)
	}
}

func TestPermisos(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	if _, err := e.svc.View(ctx, e.caller(e.maint), e.org); err != nil {
		t.Errorf("un mantenedor ve el plan: %v", err)
	}
	for who, u := range map[string]store.User{"lector": e.reader, "externo": e.outsider} {
		if _, err := e.svc.View(ctx, e.caller(u), e.org); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s no ve el plan: %v", who, err)
		}
	}
	if ov, _ := e.svc.View(ctx, e.caller(e.maint), e.org); ov.CanEdit {
		t.Error("un mantenedor no gestiona el plan")
	}
	if _, err := e.svc.ChangePlan(ctx, e.caller(e.maint), e.org, "equipo"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un mantenedor no cambia de plan: %v", err)
	}
	kind(t, e.svc.SetPaymentMethod(ctx, e.caller(e.maint), e.org, "tarjeta-4242"), accounts.KindForbidden, "método de pago de un mantenedor")
	kind(t, e.svc.SetOverride(ctx, e.caller(e.owner), e.org, quota.Members, nil, ""), accounts.KindForbidden, "un dueño no fija límites a mano")
	kind(t, e.svc.SetOverride(ctx, e.caller(e.admin), e.org, quota.Members, nil, "acuerdo"), 0, "el administrador sí")
	if n := len(auditActions(t, e, "access.denied")); n < 4 {
		t.Errorf("las denegaciones deben quedar en la auditoría: %d", n)
	}
}

func auditActions(t *testing.T, e *env, action string) []store.ListAuditForOrgRow {
	t.Helper()
	rows, err := e.q.ListAuditForOrg(context.Background(), store.ListAuditForOrgParams{OrgID: &e.org.ID, ID: 1 << 62, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.ListAuditForOrgRow
	for _, r := range rows {
		if r.Action == action {
			out = append(out, r)
		}
	}
	return out
}

func TestSuscribirPruebaCambioYCancelar(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	own := e.caller(e.owner)

	if _, err := e.svc.ChangePlan(ctx, own, e.org, "equipo"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("sin método de pago no se puede suscribir: %v", err)
	}
	kind(t, e.svc.SetPaymentMethod(ctx, own, e.org, "visa-real-1234"), accounts.KindInvalid, "método que no existe")
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}

	// La primera suscripción de pago empieza con prueba gratis: sin factura.
	inv, err := e.svc.ChangePlan(ctx, own, e.org, "equipo")
	if err != nil || inv != nil {
		t.Fatalf("la primera vez es una prueba sin factura: %v %v", inv, err)
	}
	s := e.sub(t, e.org.ID)
	if s.PlanKey != "equipo" || s.Status != "prueba" || !s.TrialUsed || !s.CurrentPeriodEnd.Valid || s.CurrentPeriodEnd.Time.Sub(e.now) != 14*24*time.Hour {
		t.Fatalf("suscripción tras la prueba: %+v", s)
	}
	kind(t, func() error { _, err := e.svc.ChangePlan(ctx, own, e.org, "equipo"); return err }(), accounts.KindInvalid, "ya está en ese plan")
	kind(t, func() error { _, err := e.svc.ChangePlan(ctx, own, e.org, "gratis"); return err }(), accounts.KindInvalid, "a gratis se baja cancelando")
	kind(t, func() error { _, err := e.svc.ChangePlan(ctx, own, e.org, "autoalojado"); return err }(), accounts.KindInvalid, "autoalojado no se ofrece")
	kind(t, func() error { _, err := e.svc.ChangePlan(ctx, own, e.org, "no-existe"); return err }(), accounts.KindInvalid, "plan que no existe")

	// Subir a Empresa durante la prueba cobra el mes entero (no hay nada pagado que descontar).
	inv, err = e.svc.ChangePlan(ctx, own, e.org, "empresa")
	if err != nil || inv == nil || inv.Number != "F-000001" || inv.AmountCents != 9900 || inv.Status != "pagada" || inv.Provider != "sim" || !strings.HasPrefix(inv.ExternalRef, "sim_in_") {
		t.Fatalf("factura de Empresa: %+v %v", inv, err)
	}
	if s = e.sub(t, e.org.ID); s.PlanKey != "empresa" || s.Status != "activa" || !s.CurrentPeriodEnd.Time.Equal(e.now.AddDate(0, 1, 0)) {
		t.Fatalf("suscripción tras pagar: %+v", s)
	}

	// Cancelar deja el plan hasta el final del periodo; se puede deshacer; ya cancelada no se cancela dos veces.
	if err := e.svc.Cancel(ctx, own, e.org); err != nil {
		t.Fatal(err)
	}
	kind(t, e.svc.Cancel(ctx, own, e.org), accounts.KindInvalid, "cancelar dos veces")
	if s = e.sub(t, e.org.ID); !s.CancelAtPeriodEnd || s.PlanKey != "empresa" {
		t.Fatalf("cancelada pero con el plan hasta el final: %+v", s)
	}
	if err := e.svc.Resume(ctx, own, e.org); err != nil {
		t.Fatal(err)
	}
	kind(t, e.svc.Resume(ctx, own, e.org), accounts.KindInvalid, "reanudar sin cancelación")
	if err := e.svc.Cancel(ctx, own, e.org); err != nil {
		t.Fatal(err)
	}

	// Antes del vencimiento no pasa nada; después vuelve a Gratis y queda cancelada.
	if n, err := e.svc.RenewDue(ctx); err != nil || n != 0 {
		t.Fatalf("nada vencido: %d %v", n, err)
	}
	e.now = e.now.AddDate(0, 1, 1)
	if n, err := e.svc.RenewDue(ctx); err != nil || n != 1 {
		t.Fatalf("una organización vencida: %d %v", n, err)
	}
	if s = e.sub(t, e.org.ID); s.PlanKey != "gratis" || s.Status != "cancelada" || s.CurrentPeriodEnd.Valid || s.CancelAtPeriodEnd {
		t.Fatalf("tras vencer cancelada: %+v", s)
	}
	for _, a := range []string{"billing.plan.changed", "billing.cancelled", "billing.resumed", "billing.payment_method.set", "billing.renewed", "billing.invoice.issued"} {
		if len(auditActions(t, e, a)) == 0 {
			t.Errorf("falta en la auditoría: %s", a)
		}
	}
}

func TestCreditoAlCambiarDePlanDePago(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	own := e.caller(e.owner)
	e.usedTrial(t, e.org.ID)
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, own, e.org, "equipo"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(15 * 24 * time.Hour)
	inv, err := e.svc.ChangePlan(ctx, own, e.org, "empresa")
	if err != nil {
		t.Fatal(err)
	}
	lines := billing.Lines(inv.Lines)
	if len(lines) != 2 || lines[0].Cents != 9900 || lines[1].Cents >= 0 || lines[1].Cents < -1500 {
		t.Fatalf("la factura debe llevar el plan nuevo y un crédito del anterior: %+v", lines)
	}
	if int(inv.AmountCents) != 9900+lines[1].Cents {
		t.Errorf("importe %d, se esperaba %d", inv.AmountCents, 9900+lines[1].Cents)
	}
	if inv.Number != "F-000002" {
		t.Errorf("segunda factura: %s", inv.Number)
	}
}

func TestRenovacionRechazadaYSaldada(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	own := e.caller(e.owner)
	e.usedTrial(t, e.org.ID)
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, own, e.org, "equipo"); err != nil {
		t.Fatal(err)
	}
	// Con la tarjeta que se rechaza no se puede ni cambiar de plan…
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-0341"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, own, e.org, "empresa"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("un cobro rechazado no cambia el plan: %v", err)
	}
	if s := e.sub(t, e.org.ID); s.PlanKey != "equipo" {
		t.Fatalf("el plan no debía cambiar: %+v", s)
	}
	// …y la renovación queda impagada, con su factura rechazada.
	e.now = e.now.AddDate(0, 1, 1)
	if n, err := e.svc.RenewDue(ctx); err != nil || n != 1 {
		t.Fatalf("renovación: %d %v", n, err)
	}
	s := e.sub(t, e.org.ID)
	if s.Status != "impagada" || s.PlanKey != "equipo" {
		t.Fatalf("impagada pero con su plan: %+v", s)
	}
	invs, _ := e.q.ListInvoices(ctx, store.ListInvoicesParams{OrgID: e.org.ID, Limit: 10})
	if len(invs) != 2 || invs[0].Status != "fallida" || invs[0].PaidAt.Valid {
		t.Fatalf("facturas tras el rechazo: %+v", invs)
	}
	// Elegir un método que sirve salda lo pendiente.
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if s = e.sub(t, e.org.ID); s.Status != "activa" {
		t.Fatalf("saldada: %+v", s)
	}
	invs, _ = e.q.ListInvoices(ctx, store.ListInvoicesParams{OrgID: e.org.ID, Limit: 10})
	if invs[0].Status != "pagada" || !invs[0].PaidAt.Valid {
		t.Fatalf("la factura rechazada debe quedar pagada: %+v", invs[0])
	}
}

// Dos cambios de plan a la vez dan facturas con números consecutivos y sin huecos.
func TestFacturasConsecutivasConCambiosConcurrentes(t *testing.T) {
	for round := 0; round < 3; round++ {
		e := newEnv(t, true)
		ctx := context.Background()
		own := e.caller(e.owner)
		e.usedTrial(t, e.org.ID)
		if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, plan := range []string{"equipo", "empresa"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = e.svc.ChangePlan(ctx, own, e.org, plan)
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("ronda %d, cambio %d: %v", round, i, err)
			}
		}
		invs, err := e.q.ListInvoices(ctx, store.ListInvoicesParams{OrgID: e.org.ID, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var nums []string
		for _, in := range invs {
			nums = append(nums, in.Number)
		}
		sort.Strings(nums)
		if len(nums) != 2 || nums[0] != "F-000001" || nums[1] != "F-000002" {
			t.Fatalf("ronda %d: números %v, se esperaba F-000001 y F-000002", round, nums)
		}
	}
}

// Una organización no ve las facturas de otra, ni con la seguridad por filas encendida ni leyendo por su número.
func TestFacturasAisladasPorOrganizacion(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	own := e.caller(e.owner)
	e.usedTrial(t, e.org.ID)
	if err := e.svc.SetPaymentMethod(ctx, own, e.org, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, own, e.org, "equipo"); err != nil {
		t.Fatal(err)
	}
	other, err := e.acc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	e.usedTrial(t, other.ID)
	if err := e.svc.SetPaymentMethod(ctx, e.caller(e.admin), other, "tarjeta-4242"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangePlan(ctx, e.caller(e.admin), other, "equipo"); err != nil {
		t.Fatal(err)
	}
	count := func(rls bool, org uuid.UUID) int {
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if rls {
			if _, err := tx.Exec(ctx, "SELECT set_config('jighub.rls', 'on', true), set_config('jighub.org_id', $1, true)", org.String()); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM invoices").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if all, a, b := count(false, uuid.Nil), count(true, e.org.ID), count(true, other.ID); all != 2 || a != 1 || b != 1 {
		t.Errorf("con RLS cada organización ve una factura: total %d, acme %d, otra %d", all, a, b)
	}
	if n := count(true, uuid.Nil); n != 0 {
		t.Errorf("RLS encendida sin organización: %d facturas visibles", n)
	}
	// Mismo número F-000001 en las dos: no se mezclan al pedir una.
	inv, err := e.svc.Invoice(ctx, own, e.org, "F-000001")
	if err != nil || inv.OrgID != e.org.ID {
		t.Fatalf("la factura de acme: %+v %v", inv, err)
	}
	if _, err := e.svc.Invoice(ctx, e.caller(e.owner), other, "F-000001"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("el dueño de acme no lee facturas de otra: %v", err)
	}
	kind(t, func() error { _, err := e.svc.Invoice(ctx, own, e.org, "F-999999"); return err }(), accounts.KindNotFound, "factura inexistente")
}

func TestSoloSimEnElProveedor(t *testing.T) {
	if p, err := billing.NewProvider("sim"); err != nil || p.Name() != "sim" {
		t.Fatalf("sim: %v", err)
	}
	if _, err := billing.NewProvider("stripe"); err == nil {
		t.Fatal("un proveedor real no existe todavía")
	}
}

func TestDinero(t *testing.T) {
	for in, want := range map[int32]string{0: "0,00 USD", 1500: "15,00 USD", 9900: "99,00 USD", 123456789: "1.234.567,89 USD", -705: "-7,05 USD"} {
		if got := billing.Money(in, "USD"); got != want {
			t.Errorf("Money(%d) = %q, se esperaba %q", in, got, want)
		}
	}
}
