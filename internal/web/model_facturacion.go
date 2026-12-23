package web

import (
	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcuentas"
)

func newInvoiceVM(org store.Organization, role authz.Role, in store.Invoice, provider string) vcuentas.InvoiceVM {
	vm := vcuentas.InvoiceVM{Org: org, Role: role, Number: in.Number, Status: "Pagada", Kind: "ok", Currency: in.Currency, Ref: in.ExternalRef, Provider: provider,
		Period: billing.Day(in.PeriodStart.Time) + " al " + billing.Day(in.PeriodEnd.Time), Issued: billing.Day(in.CreatedAt.Time),
		Amount: billing.Money(in.AmountCents, in.Currency), Back: "/orgs/" + org.Slug + "/facturacion", Notice: billing.TestModeNotice}
	vm.Download = vm.Back + "/facturas/" + in.Number + "/descarga"
	if in.Status == "fallida" {
		vm.Status, vm.Kind = "Rechazada", "peligro"
	}
	if in.PaidAt.Valid {
		vm.Paid = billing.Day(in.PaidAt.Time)
	}
	for _, l := range billing.Lines(in.Lines) {
		vm.Lines = append(vm.Lines, vcuentas.InvoiceLineRow{Description: l.Description, Amount: billing.Money(int32(l.Cents), in.Currency)})
	}
	return vm
}
