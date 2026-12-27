package web

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcuentas"
)

func newInvoiceVM(ctx context.Context, org store.Organization, role authz.Role, in store.Invoice, provider string) vcuentas.InvoiceVM {
	vm := vcuentas.InvoiceVM{Org: org, Role: role, Number: in.Number, Status: textos.CuentasDatosPagada.T(ctx), Kind: "ok", Currency: in.Currency, Ref: in.ExternalRef, Provider: provider,
		Period: textos.CuentasDatosDelAl.T(ctx, idioma.Dia(ctx, in.PeriodStart.Time.UTC()), idioma.Dia(ctx, in.PeriodEnd.Time.UTC())), Issued: idioma.Dia(ctx, in.CreatedAt.Time.UTC()),
		Amount: billing.MoneyIn(ctx, in.AmountCents, in.Currency), Back: "/orgs/" + org.Slug + "/facturacion", Notice: billing.TestModeNotice}
	vm.Download = vm.Back + "/facturas/" + in.Number + "/descarga"
	if in.Status == "fallida" {
		vm.Status, vm.Kind = textos.CuentasDatosRechazada.T(ctx), "peligro"
	}
	if in.PaidAt.Valid {
		vm.Paid = idioma.Dia(ctx, in.PaidAt.Time.UTC())
	}
	for _, l := range billing.Lines(in.Lines) {
		vm.Lines = append(vm.Lines, vcuentas.InvoiceLineRow{Description: l.Description, Amount: billing.MoneyIn(ctx, int32(l.Cents), in.Currency)})
	}
	return vm
}
