// Package billing son los planes y la facturación de las organizaciones en el modo cloud.
//
// Hoy solo existe un proveedor, `sim` (sim.go): guarda todo en la base, no hace ninguna llamada de red y no cobra nada. Mientras
// el proveedor no cobre de verdad (Provider.Charges), nadie cambia de plan por su cuenta: los planes los asigna la
// administración de la instalación (admin.go). La interfaz Provider está pensada para que uno real ocupe su lugar sin tocar a
// quien la usa: el Service decide quién puede qué, abre la transacción (con la suscripción de la organización bloqueada),
// escribe la auditoría y llama al proveedor.
package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// TestModeNotice es el rótulo que acompaña a toda pantalla y factura de este proveedor.
const TestModeNotice = "Modo de prueba: no se cobra nada." // idioma: no

// PaymentMethod es un método de pago de prueba. Nunca es un número de tarjeta: solo una clave y un texto.
type PaymentMethod struct {
	Key      string
	Label    string
	Declines bool // el cobro con este método se rechaza (sirve para probar «impagada»)
}

// InvoiceLine es una línea de una factura (se guardan como JSON en invoices.lines).
type InvoiceLine struct {
	Description string `json:"descripcion"`
	Cents       int    `json:"importe_centavos"`
}

// Provider es el sistema que cobra. Todos los métodos corren dentro de la transacción del Service, con la suscripción de la
// organización ya bloqueada; q es la de esa transacción.
type Provider interface {
	// Name es la clave que se guarda en org_subscriptions.provider y en invoices.provider.
	Name() string
	// Charges dice si cobra dinero de verdad. Sin eso, ningún dueño cambia de plan y nada se renueva.
	Charges() bool
	// CreateCustomer crea al cliente en el proveedor y devuelve su referencia.
	CreateCustomer(ctx context.Context, q store.Querier, org store.Organization) (string, error)
	// Subscribe suscribe a la organización a un plan de pago, o la cambia de plan. Si cobra, devuelve la factura.
	Subscribe(ctx context.Context, q store.Querier, org uuid.UUID, plan store.Plan, now time.Time) (*store.Invoice, error)
	// Cancel anula la renovación: la suscripción sigue hasta el final del periodo y entonces pasa al plan gratis.
	Cancel(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) error
	// Resume deshace una cancelación pendiente.
	Resume(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) error
	// SetPaymentMethod elige el método de pago (de PaymentMethods). Si la organización estaba impagada y el método sirve, se salda.
	SetPaymentMethod(ctx context.Context, q store.Querier, org uuid.UUID, method string, now time.Time) error
	// ListInvoices devuelve las facturas de la organización, las más nuevas primero.
	ListInvoices(ctx context.Context, q store.Querier, org uuid.UUID, limit int) ([]store.Invoice, error)
	// Renew cierra el periodo vencido: pasa al plan gratis si se canceló, o factura y renueva. Renewal.Kind vacío: nada que hacer.
	Renew(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) (Renewal, error)
	// PaymentMethods son los métodos que ofrece.
	PaymentMethods() []PaymentMethod
}

// Renewal es lo que pasó al cerrar un periodo.
type Renewal struct {
	Kind    string         // "", "cancelada", "renovada" o "impagada"
	Invoice *store.Invoice // la factura de la renovación, si hubo
}

// NewProvider elige el proveedor por su nombre (JIGHUB_BILLING). Solo existe `sim`.
func NewProvider(name string) (Provider, error) {
	switch name {
	case "", "sim":
		return Sim{}, nil
	}
	return nil, fmt.Errorf("JIGHUB_BILLING=%q no existe: solo se admite sim (modo de prueba)", name) // idioma: no
}

// Service reúne las operaciones de facturación con sus permisos y su auditoría.
type Service struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	az    *authz.Authorizer
	au    *audit.Recorder
	prov  Provider
	quota *quota.Service
	// Now es el reloj; las pruebas lo cambian.
	Now func() time.Time
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer, prov Provider, qs *quota.Service) *Service {
	q := store.New(db.Joined{Pool: pool})
	return &Service{pool: pool, q: q, az: az, au: audit.New(q), prov: prov, quota: qs, Now: time.Now}
}

// Provider devuelve el proveedor en uso.
func (s *Service) Provider() Provider { return s.prov }

// Enabled dice si hay planes que cambiar: solo en el modo cloud.
func (s *Service) Enabled() bool { return s.quota != nil && s.quota.Enforce }

// SelfService dice si un dueño puede contratar, cambiar o cancelar su plan: hay planes y el proveedor cobra de verdad.
func (s *Service) SelfService() bool { return s.Enabled() && s.prov.Charges() }

func (s *Service) tx(ctx context.Context, org uuid.UUID, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
		return err
	}
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// locked asegura que la organización tenga suscripción y la bloquea hasta el final de la transacción.
func (s *Service) locked(ctx context.Context, q *store.Queries, org uuid.UUID) (store.OrgSubscription, error) {
	if err := s.quota.Provision(ctx, q, org); err != nil {
		return store.OrgSubscription{}, err
	}
	return q.LockOrgSubscription(ctx, org)
}

func (s *Service) must(ctx context.Context, c accounts.Caller, act authz.Action, org store.Organization) error {
	if s.az.Can(ctx, c.Actor, act, authz.OrgRes(org.ID)) {
		return nil
	}
	s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor)) // idioma: no
	return &accounts.Error{Kind: accounts.KindForbidden, Msg: authz.DeniedText(act, c.Actor.Kind == "agent")}
}

// refusal es un *accounts.Error (errors.As lo sigue encontrando) que además se escribe en el idioma de quien mira. Msg y
// Error() siguen en español.
type refusal struct {
	e   *accounts.Error
	say func(context.Context) string
}

func refuse(kind accounts.Kind, say func(context.Context) string) error {
	return refusal{&accounts.Error{Kind: kind, Msg: say(enEspanol)}, say}
}

func (r refusal) Error() string                      { return r.e.Msg }
func (r refusal) Unwrap() error                      { return r.e }
func (r refusal) Mensaje(ctx context.Context) string { return r.say(ctx) }

// enEspanol es el contexto con el que se escribe en español lo que no depende de quien mira.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

func invalid(say func(context.Context) string) error { return refuse(accounts.KindInvalid, say) }

func requireCloud(s *Service) error {
	if !s.Enabled() {
		return invalid(textos.ComunidadDominioUnaEmpresa.T)
	}
	return nil
}

func requireSelfService(s *Service) error {
	if err := requireCloud(s); err != nil {
		return err
	}
	if !s.prov.Charges() {
		return refuse(accounts.KindForbidden, textos.ComunidadDominioPlanesAsigna.T)
	}
	return nil
}

// Overview es todo lo que muestra «Plan y facturación».
type Overview struct {
	Org      store.Organization
	Summary  quota.Summary
	Plans    []store.Plan // los que se pueden elegir
	Invoices []store.Invoice
	Methods  []PaymentMethod
	Provider string
	Enabled  bool // false: instalación de una empresa, sin planes que cambiar
	// SelfService: los dueños contratan y cambian el plan. false en la nube: lo asigna la administración.
	SelfService bool
	CanEdit     bool // dueño con SelfService: cambia de plan, cancela y elige método
}

// View lee el plan, el uso, las facturas y los planes disponibles. Lo ve un mantenedor; lo gestiona un dueño.
func (s *Service) View(ctx context.Context, c accounts.Caller, org store.Organization) (Overview, error) {
	if err := s.must(ctx, c, authz.OrgBillingRead, org); err != nil {
		return Overview{}, err
	}
	ov := Overview{Org: org, Provider: s.prov.Name(), Methods: s.prov.PaymentMethods(), Enabled: s.Enabled(), SelfService: s.SelfService(),
		CanEdit: s.SelfService() && s.az.Can(ctx, c.Actor, authz.OrgBilling, authz.OrgRes(org.ID))}
	used, err := s.quota.StorageBefore(ctx, org.ID)
	if err != nil {
		return Overview{}, err
	}
	err = s.tx(ctx, org.ID, func(q *store.Queries) (err error) {
		if err = s.quota.Provision(ctx, q, org.ID); err != nil {
			return err
		}
		if ov.Summary, err = s.quota.SummarizeWith(ctx, q, org.ID, used); err != nil {
			return err
		}
		plans, err := q.ListPlans(ctx)
		if err != nil {
			return err
		}
		for _, p := range plans {
			if p.Offered {
				ov.Plans = append(ov.Plans, p)
			}
		}
		ov.Invoices, err = s.prov.ListInvoices(ctx, q, org.ID, 100)
		return err
	})
	return ov, err
}

// ChangePlan suscribe a la organización a un plan de pago o la cambia de plan. Lo hace un dueño, y solo con SelfService.
func (s *Service) ChangePlan(ctx context.Context, c accounts.Caller, org store.Organization, planKey string) (*store.Invoice, error) {
	if err := s.must(ctx, c, authz.OrgBilling, org); err != nil {
		return nil, err
	}
	if err := requireSelfService(s); err != nil {
		return nil, err
	}
	var inv *store.Invoice
	err := s.tx(ctx, org.ID, func(q *store.Queries) error {
		sub, err := s.locked(ctx, q, org.ID)
		if err != nil {
			return err
		}
		plan, err := q.GetPlan(ctx, planKey)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !plan.Offered {
			return invalid(textos.ComunidadDominioPlanNoExiste.T)
		} else if err != nil {
			return err
		}
		if plan.MonthlyCents == 0 {
			return invalid(func(ctx context.Context) string { return textos.ComunidadDominioPlanGratisCancela.T(ctx, plan.Name) })
		}
		if sub.PlanKey == plan.Key && sub.Status != "cancelada" {
			return invalid(func(ctx context.Context) string { return textos.ComunidadDominioPlanYaEsta.T(ctx, plan.Name) })
		}
		if sub.CustomerRef == "" {
			ref, err := s.prov.CreateCustomer(ctx, q, org)
			if err != nil {
				return err
			}
			if err := q.SetSubscriptionCustomer(ctx, store.SetSubscriptionCustomerParams{OrgID: org.ID, CustomerRef: ref}); err != nil {
				return err
			}
		}
		if inv, err = s.prov.Subscribe(ctx, q, org.ID, plan, s.Now()); err != nil {
			return err
		}
		d := map[string]any{"de": sub.PlanKey, "a": plan.Key, "proveedor": s.prov.Name()}
		if inv != nil {
			d["factura"] = inv.Number
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.BillingInvoiceIssued, ResourceKind: "invoice", ResourceID: inv.Number, IP: c.IP,
				Detail: map[string]any{"importe_centavos": inv.AmountCents, "estado": inv.Status}}.By(c.Actor)); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.BillingPlanChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP, Detail: d}.By(c.Actor))
	})
	return inv, err
}

// Cancel anula la renovación: el plan sigue hasta el final del periodo y entonces la organización pasa al plan gratis.
func (s *Service) Cancel(ctx context.Context, c accounts.Caller, org store.Organization) error {
	return s.simple(ctx, c, org, audit.BillingCancelled, func(q *store.Queries, now time.Time) error { return s.prov.Cancel(ctx, q, org.ID, now) })
}

// Resume deshace una cancelación pendiente.
func (s *Service) Resume(ctx context.Context, c accounts.Caller, org store.Organization) error {
	return s.simple(ctx, c, org, audit.BillingResumed, func(q *store.Queries, now time.Time) error { return s.prov.Resume(ctx, q, org.ID, now) })
}

// SetPaymentMethod elige el método de pago de prueba.
func (s *Service) SetPaymentMethod(ctx context.Context, c accounts.Caller, org store.Organization, method string) error {
	return s.simple(ctx, c, org, audit.BillingMethodSet, func(q *store.Queries, now time.Time) error {
		return s.prov.SetPaymentMethod(ctx, q, org.ID, method, now)
	}, "método", method) // idioma: no
}

func (s *Service) simple(ctx context.Context, c accounts.Caller, org store.Organization, action string, do func(q *store.Queries, now time.Time) error, detail ...any) error {
	if err := s.must(ctx, c, authz.OrgBilling, org); err != nil {
		return err
	}
	if err := requireSelfService(s); err != nil {
		return err
	}
	return s.tx(ctx, org.ID, func(q *store.Queries) error {
		if _, err := s.locked(ctx, q, org.ID); err != nil {
			return err
		}
		if err := do(q, s.Now()); err != nil {
			return err
		}
		d := map[string]any{"proveedor": s.prov.Name()}
		for i := 0; i+1 < len(detail); i += 2 {
			d[detail[i].(string)] = detail[i+1]
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP, Detail: d}.By(c.Actor))
	})
}

// Invoice devuelve una factura por su número, para verla impresa o descargarla.
func (s *Service) Invoice(ctx context.Context, c accounts.Caller, org store.Organization, number string) (store.Invoice, error) {
	if err := s.must(ctx, c, authz.OrgBillingRead, org); err != nil {
		return store.Invoice{}, err
	}
	var inv store.Invoice
	err := s.tx(ctx, org.ID, func(q *store.Queries) (err error) {
		inv, err = q.GetInvoiceByNumber(ctx, store.GetInvoiceByNumberParams{OrgID: org.ID, Number: number})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, refuse(accounts.KindNotFound, textos.ComunidadDominioFacturaNoExiste.T)
	}
	return inv, err
}

// Overrides son los límites fijados a mano en una organización.
func (s *Service) Overrides(ctx context.Context, c accounts.Caller, org store.Organization) ([]store.OrgQuotaOverride, error) {
	if !s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{}) {
		return nil, s.mustAdmin(ctx, c, org)
	}
	var out []store.OrgQuotaOverride
	err := s.tx(ctx, org.ID, func(q *store.Queries) (err error) {
		out, err = q.ListQuotaOverrides(ctx, org.ID)
		return err
	})
	return out, err
}

func (s *Service) mustAdmin(ctx context.Context, c accounts.Caller, org store.Organization) error {
	s.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.InstanceRead)}}.By(c.Actor)) // idioma: no
	return refuse(accounts.KindForbidden, textos.ComunidadDominioLimitesSoloAdmin.T)
}

// SetOverride fija a mano el límite de un recurso en una organización (value nil: ilimitado). Solo el administrador de la instalación.
func (s *Service) SetOverride(ctx context.Context, c accounts.Caller, org store.Organization, r quota.Resource, value *int, note string) error {
	if !s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{}) {
		return s.mustAdmin(ctx, c, org)
	}
	by := c.Actor.ID
	return operatorError(ctx, s.tx(ctx, org.ID, func(q *store.Queries) error {
		return quota.SetLimit(ctx, q, org, r, value, note, &by, audit.Event{IP: c.IP}.By(c.Actor))
	}))
}

// ClearOverride quita el límite fijado a mano: vuelve a valer el del plan.
func (s *Service) ClearOverride(ctx context.Context, c accounts.Caller, org store.Organization, r quota.Resource) error {
	if !s.az.Can(ctx, c.Actor, authz.InstanceRead, authz.Resource{}) {
		return s.mustAdmin(ctx, c, org)
	}
	return operatorError(ctx, s.tx(ctx, org.ID, func(q *store.Queries) error {
		return quota.ClearLimit(ctx, q, org, r, audit.Event{IP: c.IP}.By(c.Actor))
	}))
}

// operatorError traduce los errores de quota a los de la web.
func operatorError(ctx context.Context, err error) error {
	var bad quota.BadValue
	switch {
	case errors.As(err, &bad):
		return invalid(func(ctx context.Context) string { return idioma.Mensaje(ctx, bad) })
	case errors.Is(err, quota.ErrNotSet):
		return refuse(accounts.KindNotFound, textos.ComunidadDominioLimiteNoFijado.T)
	}
	return err
}

// RenewDue cierra los periodos vencidos: cancela lo que se canceló y factura lo que se renueva. Lo llama el mantenimiento cada hora.
// Devuelve cuántas organizaciones tocó. Con un proveedor que no cobra no renueva nada.
func (s *Service) RenewDue(ctx context.Context) (int, error) {
	if !s.prov.Charges() {
		return 0, nil
	}
	now := s.Now()
	due, err := s.q.ListDueSubscriptions(ctx, store.ListDueSubscriptionsParams{CurrentPeriodEnd: pgtype.Timestamptz{Time: now, Valid: true}, Limit: 200})
	if err != nil {
		return 0, err
	}
	n := 0
	var failed []error // la que falla sigue siendo la más vieja: no puede dejar sin renovar a las demás
	for _, org := range due {
		err := s.tx(ctx, org, func(q *store.Queries) error {
			if _, err := q.LockOrgSubscription(ctx, org); err != nil {
				return err
			}
			r, err := s.prov.Renew(ctx, q, org, now)
			if err != nil || r.Kind == "" {
				return err
			}
			d := map[string]any{"resultado": r.Kind}
			id := ""
			if r.Invoice != nil {
				id = r.Invoice.Number
				d["factura"], d["estado"], d["importe_centavos"] = r.Invoice.Number, r.Invoice.Status, r.Invoice.AmountCents
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.BillingRenewed, ResourceKind: "invoice", ResourceID: id, Detail: d})
		})
		if err != nil {
			failed = append(failed, fmt.Errorf("renovando %s: %w", org, err))
			continue
		}
		n++
	}
	return n, errors.Join(failed...)
}
