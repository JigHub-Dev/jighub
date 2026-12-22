package web

import (
	"fmt"
	"strconv"
	"unicode"

	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// BillingVM es «Plan y facturación» de una organización.
type BillingVM struct {
	OrgVM
	Ov    billing.Overview
	Admin bool // el administrador de la instalación ve el enlace a los límites a mano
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
func capital(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// miles escribe un entero con punto como separador de miles («10.240»).
func miles(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + miles(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func limitText(l *int, r quota.Resource) string {
	if l == nil {
		return "Ilimitado"
	}
	if u := r.Unit(); u != "" {
		return miles(*l) + " " + u
	}
	return miles(*l)
}

func subStatusLabel(st string) (string, string) {
	switch st {
	case "activa":
		return "Activa", "ok"
	case "prueba":
		return "En prueba", "info"
	case "cancelada":
		return "Cancelada", "aviso"
	case "impagada":
		return "Impagada", "peligro"
	}
	return st, ""
}

func (vm *BillingVM) fill() {
	sum := vm.Ov.Summary
	sub, plan := sum.Sub, sum.Plan
	vm.StatusText, vm.StatusKind = subStatusLabel(sub.Status)
	vm.Methods = vm.Ov.Methods
	vm.Method = sub.PaymentMethod
	vm.MethodLabel = "Ninguno todavía"
	for _, m := range vm.Methods {
		if m.Key == sub.PaymentMethod {
			vm.MethodLabel = m.Label
		}
	}
	paid := plan.MonthlyCents > 0
	end := ""
	if sub.CurrentPeriodEnd.Valid {
		end = billing.Day(sub.CurrentPeriodEnd.Time)
	}
	price := billing.Money(plan.MonthlyCents, plan.Currency)
	switch {
	case !vm.Ov.Enabled:
		vm.PeriodText = "Esta instalación es de una sola empresa: no hay planes, límites ni facturas."
	case !vm.Ov.SelfService:
		vm.PeriodText = "El plan lo asigna quien administra la instalación. Aquí no se contrata ni se paga nada."
	case sub.Status == "impagada":
		vm.PeriodText = "El último cobro de prueba se rechazó. Elige un método de pago que sirva y la factura se salda."
	case sub.CancelAtPeriodEnd && end != "":
		vm.PeriodText = "Cancelada: el plan sigue hasta el " + end + " y después pasas a Gratis."
	case sub.Status == "prueba" && end != "":
		vm.PeriodText = "La prueba termina el " + end + "; después se factura " + price + " al mes."
	case paid && end != "":
		vm.PeriodText = "Se renueva el " + end + " por " + price + "."
	case sub.Status == "cancelada":
		vm.PeriodText = "La suscripción de pago terminó y la organización volvió a Gratis."
	default:
		vm.PeriodText = "Sin cobros."
	}
	vm.Unpaid = sub.Status == "impagada"
	vm.CanEditBilling(paid, sub)

	for _, ln := range sum.Lines {
		row := UsageRow{Label: capital(ln.Resource.Label()), Used: ln.Used, LimitText: limitText(ln.Limit, ln.Resource), State: "ok"}
		if ln.Resource == quota.TokensPerUser {
			row.Label = "Tokens vigentes (la cuenta con más)"
		}
		if ln.Resource == quota.Members {
			row.Label = "Miembros e invitaciones pendientes"
		}
		unit := ""
		if ln.Resource == quota.StorageMB {
			row.Label, unit = "Espacio (código, historial y adjuntos del dueño)", " MB"
		}
		switch {
		case ln.Resource == quota.AuditDays:
			row.Label = "Historia de auditoría"
			row.UsedText = plural(ln.Used, "día guardado", "días guardados")
			if sum.Enforced && ln.Limit != nil {
				row.Note = "Se consultan los últimos " + plural(*ln.Limit, "día", "días") + "; lo anterior no se borra"
			}
		case ln.Limit == nil:
			row.UsedText = miles(ln.Used) + unit + " · sin límite"
		default:
			row.Bar, row.Max = true, *ln.Limit
			row.UsedText = miles(ln.Used) + " de " + miles(*ln.Limit) + unit
			if *ln.Limit > 0 {
				row.Pct = min(100, ln.Used*100 / *ln.Limit)
			} else if ln.Used > 0 {
				row.Pct = 100
			}
			switch {
			case ln.Over:
				row.State, row.Note = "sobre", "Sobre la cuota: no se puede crear más"
				vm.AnyOverQuota = true
			case ln.Used >= *ln.Limit:
				row.State, row.Note = "sobre", "Cupo agotado"
			case row.Pct >= 80:
				row.State = "cerca"
			}
		}
		if ln.Manual {
			if row.Note != "" {
				row.Note += " · "
			}
			row.Note += "Límite fijado por el administrador"
		}
		vm.Usage = append(vm.Usage, row)
	}

	vm.NeedsMethod = vm.Method == ""
	for _, p := range vm.Ov.Plans {
		pr := PlanRow{Key: p.Key, Name: p.Name, Desc: p.Description, Current: p.Key == sub.PlanKey}
		switch {
		case !vm.Ov.SelfService: // sin cobros no hay precio ni prueba que enseñar
		case p.MonthlyCents == 0:
			pr.Price = "Sin costo"
		default:
			pr.Price = billing.Money(p.MonthlyCents, p.Currency) + " al mes"
		}
		if vm.Ov.SelfService && p.TrialDays > 0 && !sub.TrialUsed && !paid {
			pr.Trial = fmt.Sprintf("%d días de prueba gratis", p.TrialDays)
		}
		if vm.CanEdit() && !pr.Current {
			switch {
			case p.MonthlyCents == 0 && paid && sub.CancelAtPeriodEnd:
				pr.Action, pr.PendingText = "pendiente", "Pasas a Gratis el "+end
			case p.MonthlyCents == 0 && paid:
				pr.Action, pr.ActionLabel = "gratis", "Pasar a "+p.Name+" al final del periodo"
				pr.Confirm = fmt.Sprintf("¿Pasar al plan %s el %s? Hasta entonces sigues con el plan %s. %s", p.Name, end, plan.Name, billing.TestModeNotice)
			case p.MonthlyCents > 0:
				pr.Action, pr.ActionLabel = "cambiar", "Cambiar a este plan"
				pr.Confirm = fmt.Sprintf("¿Cambiar al plan %s por %s al mes? %s", p.Name, billing.Money(p.MonthlyCents, p.Currency), billing.TestModeNotice)
				if pr.Trial != "" {
					pr.Confirm = fmt.Sprintf("¿Empezar la prueba gratis del plan %s (%d días)? %s", p.Name, p.TrialDays, billing.TestModeNotice)
				}
			}
		}
		vm.Plans = append(vm.Plans, pr)
	}

	for _, r := range quota.All {
		row := LimitMatrixRow{Label: capital(r.Label())}
		for _, p := range vm.Ov.Plans {
			row.Values = append(row.Values, limitText(vm.LimitOf(p, r), r))
		}
		vm.LimitRows = append(vm.LimitRows, row)
	}

	for _, in := range vm.Ov.Invoices {
		kind := "ok"
		label := "Pagada"
		if in.Status == "fallida" {
			kind, label = "peligro", "Rechazada"
		}
		base := "/orgs/" + vm.Org.Slug + "/facturacion/facturas/" + in.Number
		vm.InvoiceRows = append(vm.InvoiceRows, InvoiceRow{
			Number: in.Number, Period: billing.Day(in.PeriodStart.Time) + " al " + billing.Day(in.PeriodEnd.Time),
			Amount: billing.Money(in.AmountCents, in.Currency), Status: label, Kind: kind, Href: base, Download: base + "/descarga",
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
	Page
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

func newInvoiceVM(org store.Organization, role authz.Role, in store.Invoice, provider string) InvoiceVM {
	vm := InvoiceVM{Org: org, Role: role, Number: in.Number, Status: "Pagada", Kind: "ok", Currency: in.Currency, Ref: in.ExternalRef, Provider: provider,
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
		vm.Lines = append(vm.Lines, InvoiceLineRow{Description: l.Description, Amount: billing.Money(int32(l.Cents), in.Currency)})
	}
	return vm
}

// LimitsVM es la pantalla del administrador para fijar límites a mano.
type LimitsVM struct {
	OrgVM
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
