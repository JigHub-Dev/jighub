package vcuentas

import (
	"context"
	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"time"
	"unicode"
)

// BillingVM es «Plan y facturación» de una organización.
type BillingVM struct {
	vbase.OrgVM
	Ov    billing.Overview
	Admin bool // el administrador de la instalación ve el enlace a los límites a mano
	// PlanName es el nombre del plan actual en el idioma de la petición.
	PlanName string
	// LimitOf es el límite de un plan en esta instalación (quota.Service.LimitOf).
	LimitOf func(store.Plan, quota.Resource) *int

	StatusText   string
	StatusKind   string // pill: ok | aviso | peligro | info
	PeriodText   string
	CanCancel    bool
	CanResume    bool
	Unpaid       bool
	Usage        []UsageRow
	Plans        []PlanRow
	LimitRows    []LimitMatrixRow // una fila por límite, un valor por plan (en el orden de Plans)
	Methods      []billing.PaymentMethod
	Method       string // clave del método elegido
	MethodLabel  string
	NeedsMethod  bool // hay planes de pago y todavía no se eligió método: no se puede cambiar de plan
	InvoiceRows  []InvoiceRow
	AnyOverQuota bool
}

// UsageRow es una fila de uso frente a un límite.
type UsageRow struct {
	Label     string
	Used      int
	UsedText  string
	LimitText string
	Max       int    // el límite, si hay barra
	Pct       int    // 0 a 100; con límite y medido
	State     string // ok | cerca | sobre
	Bar       bool
	Note      string // «Fijado por el administrador», «No se mide todavía»…
}

// PlanRow es un plan en la comparativa.
type PlanRow struct {
	Key, Name, Desc string
	Price, Trial    string
	Current         bool
	Action          string // "" | cambiar | gratis (cancela al final del periodo) | pendiente
	ActionLabel     string
	Confirm         string
	PendingText     string
}

// LimitMatrixRow es un límite con su valor en cada plan.
type LimitMatrixRow struct {
	Label  string
	Values []string
}

// InvoiceRow es una factura en el historial.
type InvoiceRow struct {
	Number, Period, Amount, Status, Kind, Href, Download string
}

// BarMax y BarValue son el rango de la barra (<progress> pide un máximo mayor que cero).
func (r UsageRow) BarMax() int { return max(r.Max, 1) }

func (r UsageRow) BarValue() int { return min(r.Used, r.BarMax()) }

// capital pone en mayúscula la primera letra.
func Capital(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// datosEnEspanol es el idioma de lo que arman Fill y LimitText; la pantalla lo rehace en el de quien mira.
var datosEnEspanol = idioma.Con(context.Background(), string(idioma.ES))

func LimitText(l *int, r quota.Resource) string { return LimitTextIn(datosEnEspanol, l, r) }

// LimitTextIn es LimitText en el idioma de ctx.
func LimitTextIn(ctx context.Context, l *int, r quota.Resource) string {
	if l == nil {
		return textos.CuentasDatosIlimitado.T(ctx)
	}
	if u := r.Unit(); u != "" {
		return datosMiles(ctx, *l) + " " + unitText(ctx, u)
	}
	return datosMiles(ctx, *l)
}

// datosMiles separa los millares: en español como vbase.Miles.
func datosMiles(ctx context.Context, n int) string {
	if idioma.Actual(ctx) == idioma.ES {
		return vbase.Miles(n)
	}
	return idioma.Numero(ctx, n)
}

// unitText es una unidad de quota en el idioma de ctx.
func unitText(ctx context.Context, u string) string {
	if u == quota.AuditDays.Unit() {
		return textos.CuentasDatosDias.T(ctx)
	}
	return u
}

// resourceText es quota.Resource.Label, con mayúscula, en el idioma de ctx.
func resourceText(ctx context.Context, r quota.Resource) string {
	switch r {
	case quota.Members:
		return textos.CuentasDatosRecMiembros.T(ctx)
	case quota.Projects:
		return textos.CuentasDatosRecProyectos.T(ctx)
	case quota.Agents:
		return textos.CuentasDatosRecAgentes.T(ctx)
	case quota.TokensPerUser:
		return textos.CuentasDatosRecTokensPersona.T(ctx)
	case quota.StorageMB:
		return textos.CuentasDatosRecAlmacenamiento.T(ctx)
	case quota.AuditDays:
		return textos.CuentasDatosRecRetencion.T(ctx)
	case quota.RunsPerMonth:
		return textos.CuentasDatosRecEjecuciones.T(ctx)
	}
	return Capital(r.LabelIn(ctx))
}

// datosDia es billing.Day en el idioma de ctx.
func datosDia(ctx context.Context, t time.Time) string { return idioma.Dia(ctx, t.UTC()) }

func subStatusLabel(ctx context.Context, st string) (string, string) {
	switch st {
	case "activa":
		return textos.CuentasDatosSubActiva.T(ctx), "ok"
	case "prueba":
		return textos.CuentasDatosSubPrueba.T(ctx), "info"
	case "cancelada":
		return textos.CuentasDatosSubCancelada.T(ctx), "aviso"
	case "impagada":
		return textos.CuentasDatosSubImpagada.T(ctx), "peligro"
	}
	return st, ""
}

func (vm *BillingVM) Fill() { vm.fill(datosEnEspanol) }

// En es la pantalla con sus textos en el idioma de ctx.
func (vm BillingVM) En(ctx context.Context) BillingVM {
	vm.Usage, vm.Plans, vm.LimitRows, vm.InvoiceRows, vm.AnyOverQuota = nil, nil, nil, nil, false
	vm.fill(ctx)
	return vm
}

func (vm *BillingVM) fill(ctx context.Context) {
	sum := vm.Ov.Summary
	sub, plan := sum.Sub, sum.Plan
	vm.StatusText, vm.StatusKind = subStatusLabel(ctx, sub.Status)
	vm.Methods = vm.Ov.Methods
	vm.Method = sub.PaymentMethod
	vm.MethodLabel = textos.CuentasDatosNingunMetodo.T(ctx)
	for _, m := range vm.Methods {
		if m.Key == sub.PaymentMethod {
			vm.MethodLabel = m.LabelIn(ctx)
		}
	}
	plan.Name = textos.PlanNombre(ctx, plan.Key, plan.Name)
	vm.PlanName = plan.Name
	paid := plan.MonthlyCents > 0
	end := ""
	if sub.CurrentPeriodEnd.Valid {
		end = datosDia(ctx, sub.CurrentPeriodEnd.Time)
	}
	price := billing.MoneyIn(ctx, plan.MonthlyCents, plan.Currency)
	switch {
	case !vm.Ov.Enabled:
		vm.PeriodText = textos.CuentasDatosUnaEmpresa.T(ctx)
	case !vm.Ov.SelfService:
		vm.PeriodText = textos.CuentasDatosPlanAsignado.T(ctx)
	case sub.Status == "impagada":
		vm.PeriodText = textos.CuentasDatosCobroRechazado.T(ctx)
	case sub.CancelAtPeriodEnd && end != "":
		vm.PeriodText = textos.CuentasDatosSigueHasta.T(ctx, end)
	case sub.Status == "prueba" && end != "":
		vm.PeriodText = textos.CuentasDatosPruebaTermina.T(ctx, end, price)
	case paid && end != "":
		vm.PeriodText = textos.CuentasDatosSeRenueva.T(ctx, end, price)
	case sub.Status == "cancelada":
		vm.PeriodText = textos.CuentasDatosVolvioGratis.T(ctx)
	default:
		vm.PeriodText = textos.CuentasDatosSinCobros.T(ctx)
	}
	vm.Unpaid = sub.Status == "impagada"
	vm.CanEditBilling(paid, sub)

	for _, ln := range sum.Lines {
		row := UsageRow{Label: resourceText(ctx, ln.Resource), Used: ln.Used, LimitText: LimitTextIn(ctx, ln.Limit, ln.Resource), State: "ok"}
		if ln.Resource == quota.TokensPerUser {
			row.Label = textos.CuentasDatosTokensVigentes.T(ctx)
		}
		if ln.Resource == quota.Members {
			row.Label = textos.CuentasDatosMiembrosInvitaciones.T(ctx)
		}
		unit := ""
		if ln.Resource == quota.StorageMB {
			row.Label, unit = textos.CuentasDatosEspacio.T(ctx), " MB"
		}
		switch {
		case ln.Resource == quota.AuditDays:
			row.Label = textos.CuentasDatosHistoriaAuditoria.T(ctx)
			row.UsedText = textos.CuentasDatosDiasGuardados.T(ctx, ln.Used)
			if sum.Enforced && ln.Limit != nil {
				row.Note = textos.CuentasDatosSeConsultan.T(ctx, *ln.Limit)
			}
		case ln.Limit == nil:
			row.UsedText = textos.CuentasDatosSinLimite.T(ctx, datosMiles(ctx, ln.Used)+unit)
		default:
			row.Bar, row.Max = true, *ln.Limit
			row.UsedText = textos.CuentasDatosDeTantos.T(ctx, datosMiles(ctx, ln.Used), datosMiles(ctx, *ln.Limit)+unit)
			if *ln.Limit > 0 {
				row.Pct = min(100, ln.Used*100 / *ln.Limit)
			} else if ln.Used > 0 {
				row.Pct = 100
			}
			switch {
			case ln.Over:
				row.State, row.Note = "sobre", textos.CuentasDatosSobreCuota.T(ctx)
				vm.AnyOverQuota = true
			case ln.Used >= *ln.Limit:
				row.State, row.Note = "sobre", textos.CuentasDatosCupoAgotado.T(ctx)
			case row.Pct >= 80:
				row.State = "cerca"
			}
		}
		if ln.Manual {
			if row.Note != "" {
				row.Note += " · "
			}
			row.Note += textos.CuentasDatosFijadoAdmin.T(ctx)
		}
		vm.Usage = append(vm.Usage, row)
	}

	vm.NeedsMethod = vm.Method == ""
	for _, p := range vm.Ov.Plans {
		p.Name = textos.PlanNombre(ctx, p.Key, p.Name)
		pr := PlanRow{Key: p.Key, Name: p.Name, Desc: p.Description, Current: p.Key == sub.PlanKey}
		switch {
		case !vm.Ov.SelfService: // sin cobros no hay precio ni prueba que enseñar
		case p.MonthlyCents == 0:
			pr.Price = textos.CuentasDatosSinCosto.T(ctx)
		default:
			pr.Price = textos.CuentasDatosAlMes.T(ctx, billing.MoneyIn(ctx, p.MonthlyCents, p.Currency))
		}
		if vm.Ov.SelfService && p.TrialDays > 0 && !sub.TrialUsed && !paid {
			pr.Trial = textos.CuentasDatosDiasGratis.T(ctx, int(p.TrialDays))
		}
		if vm.CanEdit() && !pr.Current {
			switch {
			case p.MonthlyCents == 0 && paid && sub.CancelAtPeriodEnd:
				pr.Action, pr.PendingText = "pendiente", textos.CuentasDatosPasasGratis.T(ctx, end)
			case p.MonthlyCents == 0 && paid:
				pr.Action, pr.ActionLabel = "gratis", textos.CuentasDatosPasarA.T(ctx, p.Name)
				pr.Confirm = textos.CuentasDatosPasarPregunta.T(ctx, p.Name, end, plan.Name) + " " + textos.CuentasDatosModoPrueba.T(ctx)
			case p.MonthlyCents > 0:
				pr.Action, pr.ActionLabel = "cambiar", textos.CuentasDatosCambiarAEste.T(ctx)
				pr.Confirm = textos.CuentasDatosCambiarPreg.T(ctx, p.Name, billing.MoneyIn(ctx, p.MonthlyCents, p.Currency)) + " " + textos.CuentasDatosModoPrueba.T(ctx)
				if pr.Trial != "" {
					pr.Confirm = textos.CuentasDatosPruebaPreg.T(ctx, p.Name, int(p.TrialDays)) + " " + textos.CuentasDatosModoPrueba.T(ctx)
				}
			}
		}
		vm.Plans = append(vm.Plans, pr)
	}

	for _, r := range quota.All {
		row := LimitMatrixRow{Label: resourceText(ctx, r)}
		for _, p := range vm.Ov.Plans {
			row.Values = append(row.Values, LimitTextIn(ctx, vm.LimitOf(p, r), r))
		}
		vm.LimitRows = append(vm.LimitRows, row)
	}

	for _, in := range vm.Ov.Invoices {
		kind := "ok"
		label := textos.CuentasDatosPagada.T(ctx)
		if in.Status == "fallida" {
			kind, label = "peligro", textos.CuentasDatosRechazada.T(ctx)
		}
		base := "/orgs/" + vm.Org.Slug + "/facturacion/facturas/" + in.Number
		vm.InvoiceRows = append(vm.InvoiceRows, InvoiceRow{
			Number: in.Number, Period: textos.CuentasDatosDelAl.T(ctx, datosDia(ctx, in.PeriodStart.Time), datosDia(ctx, in.PeriodEnd.Time)),
			Amount: billing.MoneyIn(ctx, in.AmountCents, in.Currency), Status: label, Kind: kind, Href: base, Download: base + "/descarga",
		})
	}
}

// CanEditBilling fija si hay algo que cancelar o reanudar.
func (vm *BillingVM) CanEditBilling(paid bool, sub store.OrgSubscription) {
	vm.CanCancel = vm.Ov.CanEdit && paid && !sub.CancelAtPeriodEnd
	vm.CanResume = vm.Ov.CanEdit && paid && sub.CancelAtPeriodEnd
}

// CanEdit dice si quien mira es dueño y puede cambiar el plan.
func (vm *BillingVM) CanEdit() bool { return vm.Ov.CanEdit }

// InvoiceVM es una factura para verla o descargarla.
type InvoiceVM struct {
	vbase.Page
	Org      store.Organization
	Role     authz.Role
	Number   string
	Status   string
	Kind     string
	Period   string
	Issued   string
	Paid     string
	Amount   string
	Currency string
	Ref      string
	Provider string
	Lines    []InvoiceLineRow
	Back     string
	Download string
	Notice   string
}

// InvoiceLineRow es una línea de la factura.
type InvoiceLineRow struct{ Description, Amount string }

// LimitsVM es la pantalla del administrador para fijar límites a mano.
type LimitsVM struct {
	vbase.OrgVM
	Plan string
	Rows []QuotaLimitRow
}

// QuotaLimitRow es un recurso con su límite del plan y, si lo hay, el fijado a mano.
type QuotaLimitRow struct {
	Key, Label, Unit string
	PlanText         string
	Effective        string
	Manual           bool
	Unlimited        bool
	Value            string
	Note             string
}
