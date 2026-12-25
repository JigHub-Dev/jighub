package billing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Sim es el proveedor de pruebas: no habla con nadie y no cobra. Todo —clientes, suscripciones, métodos de pago y facturas— queda
// en las tablas de jighub. Un método de pago es solo una clave (una «tarjeta de prueba terminada en 4242»): nunca se pide ni se
// guarda un número de tarjeta.
type Sim struct{}

// Métodos de pago de prueba. El segundo se rechaza, para ver una organización impagada.
var simMethods = []PaymentMethod{
	{Key: "tarjeta-4242", Label: "Visa de prueba terminada en 4242"},
	{Key: "tarjeta-0341", Label: "Tarjeta de prueba terminada en 0341 (el cobro se rechaza)", Declines: true},
}

func (Sim) Name() string                    { return "sim" }
func (Sim) Charges() bool                   { return false }
func (Sim) PaymentMethods() []PaymentMethod { return simMethods }

func methodByKey(key string) (PaymentMethod, bool) {
	for _, m := range simMethods {
		if m.Key == key {
			return m, true
		}
	}
	return PaymentMethod{}, false
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (Sim) CreateCustomer(ctx context.Context, q store.Querier, org store.Organization) (string, error) {
	return "sim_cus_" + randHex(6), nil
}

func (Sim) subscription(ctx context.Context, q store.Querier, org uuid.UUID) (store.OrgSubscription, error) {
	sub, err := q.GetOrgSubscription(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return sub, &accounts.Error{Kind: accounts.KindNotFound, Msg: "La organización no tiene suscripción."}
	}
	return sub, err
}

// issue escribe una factura con el siguiente número de la organización. La suscripción ya está bloqueada: la numeración no se salta ni repite.
func (Sim) issue(ctx context.Context, q store.Querier, org uuid.UUID, plan store.Plan, start, end time.Time, lines []InvoiceLine, status string, now time.Time) (*store.Invoice, error) {
	seq, err := q.NextInvoiceSeq(ctx, org)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, l := range lines {
		total += l.Cents
	}
	if total < 0 {
		total = 0 // el crédito que sobra no se devuelve
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return nil, err
	}
	var paid pgtype.Timestamptz
	if status == "pagada" {
		paid = ts(now)
	}
	inv, err := q.InsertInvoice(ctx, store.InsertInvoiceParams{
		OrgID: org, Number: fmt.Sprintf("F-%06d", seq), PeriodStart: ts(start), PeriodEnd: ts(end), AmountCents: int32(total), Currency: plan.Currency,
		Status: status, Provider: "sim", ExternalRef: "sim_in_" + randHex(8), Lines: raw, PaidAt: paid,
	})
	return &inv, err
}

func (p Sim) Subscribe(ctx context.Context, q store.Querier, org uuid.UUID, plan store.Plan, now time.Time) (*store.Invoice, error) {
	sub, err := p.subscription(ctx, q, org)
	if err != nil {
		return nil, err
	}
	method, ok := methodByKey(sub.PaymentMethod)
	if !ok {
		return nil, invalid("Elige antes un método de pago de prueba.")
	}
	prev, err := q.GetPlan(ctx, sub.PlanKey)
	if err != nil {
		return nil, err
	}
	// Una prueba gratis solo la tiene quien viene de un plan sin costo y no la usó antes.
	if plan.TrialDays > 0 && !sub.TrialUsed && prev.MonthlyCents == 0 {
		end := now.AddDate(0, 0, int(plan.TrialDays))
		_, err := q.SetOrgSubscription(ctx, store.SetOrgSubscriptionParams{OrgID: org, PlanKey: plan.Key, Status: "prueba",
			CurrentPeriodStart: ts(now), CurrentPeriodEnd: ts(end), CancelAtPeriodEnd: false, TrialUsed: true})
		return nil, err
	}
	end := now.AddDate(0, 1, 0)
	lines := []InvoiceLine{{Description: fmt.Sprintf("Plan %s, del %s al %s", plan.Name, day(now), day(end)), Cents: int(plan.MonthlyCents)}}
	// Al cambiar de un plan de pago a otro se descuenta el tiempo que quedaba del anterior, ya pagado.
	if sub.Status == "activa" && prev.MonthlyCents > 0 && sub.CurrentPeriodEnd.Valid && sub.CurrentPeriodEnd.Time.After(now) {
		total := sub.CurrentPeriodEnd.Time.Sub(sub.CurrentPeriodStart.Time)
		left := sub.CurrentPeriodEnd.Time.Sub(now)
		if total > 0 {
			credit := int(int64(prev.MonthlyCents) * int64(left) / int64(total))
			if credit > 0 {
				lines = append(lines, InvoiceLine{Description: fmt.Sprintf("Crédito por el tiempo que quedaba del plan %s", prev.Name), Cents: -credit})
			}
		}
	}
	sum := 0
	for _, l := range lines {
		sum += l.Cents
	}
	if method.Declines && sum > 0 {
		return nil, invalid("El cobro de prueba con «%s» se rechazó: el plan no cambió. Elige otro método de pago.", method.Label)
	}
	inv, err := p.issue(ctx, q, org, plan, now, end, lines, "pagada", now)
	if err != nil {
		return nil, err
	}
	_, err = q.SetOrgSubscription(ctx, store.SetOrgSubscriptionParams{OrgID: org, PlanKey: plan.Key, Status: "activa",
		CurrentPeriodStart: ts(now), CurrentPeriodEnd: ts(end), CancelAtPeriodEnd: false, TrialUsed: sub.TrialUsed})
	return inv, err
}

func (p Sim) Cancel(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) error {
	sub, err := p.subscription(ctx, q, org)
	if err != nil {
		return err
	}
	plan, err := q.GetPlan(ctx, sub.PlanKey)
	if err != nil {
		return err
	}
	switch {
	case plan.MonthlyCents == 0 || !sub.CurrentPeriodEnd.Valid:
		return invalid("No hay una suscripción de pago que cancelar.")
	case sub.CancelAtPeriodEnd:
		return invalid("La suscripción ya está cancelada: termina el %s.", day(sub.CurrentPeriodEnd.Time))
	}
	_, err = q.SetSubscriptionCancel(ctx, store.SetSubscriptionCancelParams{OrgID: org, CancelAtPeriodEnd: true})
	return err
}

func (p Sim) Resume(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) error {
	sub, err := p.subscription(ctx, q, org)
	if err != nil {
		return err
	}
	if !sub.CancelAtPeriodEnd {
		return invalid("La suscripción no estaba cancelada.")
	}
	_, err = q.SetSubscriptionCancel(ctx, store.SetSubscriptionCancelParams{OrgID: org, CancelAtPeriodEnd: false})
	return err
}

func (p Sim) SetPaymentMethod(ctx context.Context, q store.Querier, org uuid.UUID, key string, now time.Time) error {
	m, ok := methodByKey(key)
	if !ok {
		return invalid("Ese método de pago de prueba no existe.")
	}
	sub, err := p.subscription(ctx, q, org)
	if err != nil {
		return err
	}
	if err := q.SetSubscriptionPaymentMethod(ctx, store.SetSubscriptionPaymentMethodParams{OrgID: org, PaymentMethod: m.Key}); err != nil {
		return err
	}
	// Una organización impagada que elige un método que sí sirve salda sus facturas rechazadas.
	if sub.Status == "impagada" && !m.Declines {
		if _, err := q.PayFailedInvoices(ctx, store.PayFailedInvoicesParams{OrgID: org, PaidAt: ts(now)}); err != nil {
			return err
		}
		return q.SetSubscriptionStatus(ctx, store.SetSubscriptionStatusParams{OrgID: org, Status: "activa"})
	}
	return nil
}

func (Sim) ListInvoices(ctx context.Context, q store.Querier, org uuid.UUID, limit int) ([]store.Invoice, error) {
	return q.ListInvoices(ctx, store.ListInvoicesParams{OrgID: org, Limit: int32(limit)})
}

func (p Sim) Renew(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) (Renewal, error) {
	sub, err := p.subscription(ctx, q, org)
	if err != nil {
		return Renewal{}, err
	}
	if !sub.CurrentPeriodEnd.Valid || sub.CurrentPeriodEnd.Time.After(now) {
		return Renewal{}, nil
	}
	if sub.CancelAtPeriodEnd {
		_, err := q.SetOrgSubscription(ctx, store.SetOrgSubscriptionParams{OrgID: org, PlanKey: quota.PlanFree, Status: "cancelada",
			CurrentPeriodStart: ts(sub.CurrentPeriodEnd.Time), CancelAtPeriodEnd: false, TrialUsed: sub.TrialUsed})
		return Renewal{Kind: "cancelada"}, err
	}
	plan, err := q.GetPlan(ctx, sub.PlanKey)
	if err != nil {
		return Renewal{}, err
	}
	start := sub.CurrentPeriodEnd.Time
	end := start.AddDate(0, 1, 0)
	lines := []InvoiceLine{{Description: fmt.Sprintf("Plan %s, del %s al %s", plan.Name, day(start), day(end)), Cents: int(plan.MonthlyCents)}}
	method, ok := methodByKey(sub.PaymentMethod)
	status, kind := "pagada", "renovada"
	if !ok || method.Declines {
		status, kind = "fallida", "impagada"
	}
	inv, err := p.issue(ctx, q, org, plan, start, end, lines, status, now)
	if err != nil {
		return Renewal{}, err
	}
	subStatus := "activa"
	if kind == "impagada" {
		subStatus = "impagada"
	}
	_, err = q.SetOrgSubscription(ctx, store.SetOrgSubscriptionParams{OrgID: org, PlanKey: plan.Key, Status: subStatus,
		CurrentPeriodStart: ts(start), CurrentPeriodEnd: ts(end), CancelAtPeriodEnd: false, TrialUsed: sub.TrialUsed})
	return Renewal{Kind: kind, Invoice: inv}, err
}
