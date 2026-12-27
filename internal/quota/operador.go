package quota

// Lo que fija quien opera la instalación sobre una organización: su plan y las excepciones a sus límites. No comprueba
// quién puede: lo hacen las puertas (billing.Service en la web, la API y «jighub admin cuotas» en el servidor).

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxNote es lo que puede ocupar la nota de una excepción.
const MaxNote = 500

// ProviderAdmin marca en org_subscriptions.provider un plan que puso la administración.
const ProviderAdmin = "admin"

var (
	// ErrSingleCompany: la instalación es de una sola empresa; no hay planes ni límites que fijar.
	ErrSingleCompany = errors.New("esta instalación es de una sola empresa (JIGHUB_MODE=single): nada se limita, así que no hay planes ni límites que fijar") // idioma: no: billing pone su texto
	// ErrNotSet: se pidió quitar una excepción que no estaba.
	ErrNotSet = errors.New("ese límite no estaba fijado a mano") // idioma: no: billing pone su texto
	// ErrNoPlan: la clave no es de ningún plan.
	ErrNoPlan = errors.New("ese plan no existe") // idioma: no: billing pone su texto
)

// BadValue es un dato que no vale; el mensaje se enseña tal cual. Msg va en español; Mensaje, en el idioma de quien mira.
type BadValue struct {
	Msg  string
	dice func(context.Context) string
}

func (e BadValue) Error() string { return e.Msg }

// Mensaje es Msg en el idioma de ctx.
func (e BadValue) Mensaje(ctx context.Context) string {
	if e.dice == nil {
		return e.Msg
	}
	return e.dice(ctx)
}

func badValue(dice func(context.Context) string) BadValue {
	return BadValue{Msg: dice(textos.ProyectoBaseBEnEspanol), dice: dice}
}

// ResourceKeys son las claves que admiten las órdenes, en el orden en que se muestran.
func ResourceKeys() string {
	keys := make([]string, len(All))
	for i, r := range All {
		keys[i] = string(r)
	}
	return strings.Join(keys, ", ")
}

// ParseLimit lee el límite de una excepción: un número de 0 en adelante, o «ilimitado» (nil).
func ParseLimit(v string) (*int, error) {
	if v = strings.ToLower(strings.TrimSpace(v)); v == "ilimitado" || v == "unlimited" {
		return nil, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return nil, badValue(textos.ProyectoBaseBLimiteNumero.T)
	}
	return &n, nil
}

// checkLimit dice si la excepción se puede guardar.
func checkLimit(r Resource, value *int, note string) error {
	if !r.Valid() {
		return badValue(func(ctx context.Context) string { return textos.ProyectoBaseBRecursoNoExiste.T(ctx, ResourceKeys()) })
	}
	if value != nil && (*value < 0 || *value > math.MaxInt32) {
		return badValue(func(ctx context.Context) string { return textos.ProyectoBaseBLimiteRango.T(ctx, math.MaxInt32) })
	}
	if utf8.RuneCountInString(note) > MaxNote {
		return badValue(func(ctx context.Context) string { return textos.ProyectoBaseBNotaLarga.T(ctx, MaxNote) })
	}
	return nil
}

// SetLimit fija la excepción de un recurso (value nil: ilimitado) y la anota en la auditoría de la organización. q es una
// transacción con la organización fijada. ev lleva quién y desde dónde.
func SetLimit(ctx context.Context, q store.Querier, org store.Organization, r Resource, value *int, note string, by *uuid.UUID, ev audit.Event) error {
	if err := checkLimit(r, value, note); err != nil {
		return err
	}
	var v *int32
	shown := "ilimitado" // idioma: no: detalle de auditoría
	if value != nil {
		n := int32(*value)
		v, shown = &n, strconv.Itoa(*value)
	}
	if err := q.UpsertQuotaOverride(ctx, store.UpsertQuotaOverrideParams{OrgID: org.ID, Resource: string(r), LimitValue: v, Note: note, SetBy: by}); err != nil {
		return err
	}
	ev.OrgID, ev.Action, ev.ResourceKind, ev.ResourceID = &org.ID, audit.QuotaOverrideSet, "org", org.Slug
	ev.Detail = map[string]any{"recurso": string(r), "límite": shown, "nota": note} // idioma: no: detalle de auditoría
	return audit.Write(ctx, q, ev)
}

// ClearLimit quita la excepción: vuelve a valer el límite del plan. ErrNotSet si no estaba.
func ClearLimit(ctx context.Context, q store.Querier, org store.Organization, r Resource, ev audit.Event) error {
	n, err := q.DeleteQuotaOverride(ctx, store.DeleteQuotaOverrideParams{OrgID: org.ID, Resource: string(r)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotSet
	}
	ev.OrgID, ev.Action, ev.ResourceKind, ev.ResourceID = &org.ID, audit.QuotaOverrideCleared, "org", org.Slug
	ev.Detail = map[string]any{"recurso": string(r)}
	return audit.Write(ctx, q, ev)
}

// SetPlan pone a la organización en un plan, sin cobro ni vencimiento. Si el plan permite menos de lo que ya se usa, nada
// se borra. q es una transacción con la organización fijada.
func (s *Service) SetPlan(ctx context.Context, q store.Querier, org store.Organization, planKey string, now time.Time, ev audit.Event) (store.Plan, error) {
	var plan store.Plan
	if err := s.Provision(ctx, q, org.ID); err != nil {
		return plan, err
	}
	sub, err := q.LockOrgSubscription(ctx, org.ID)
	if err != nil {
		return plan, err
	}
	plan, err = q.GetPlan(ctx, planKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return plan, ErrNoPlan
	}
	if err != nil {
		return plan, err
	}
	if err := q.AssignOrgPlan(ctx, store.AssignOrgPlanParams{OrgID: org.ID, PlanKey: plan.Key,
		CurrentPeriodStart: pgtype.Timestamptz{Time: now, Valid: true}, Provider: ProviderAdmin}); err != nil {
		return plan, err
	}
	ev.OrgID, ev.Action, ev.ResourceKind, ev.ResourceID = &org.ID, audit.BillingPlanChanged, "org", org.Slug
	ev.Detail = map[string]any{"de": sub.PlanKey, "a": plan.Key, "por": "administración"} // idioma: no: detalle de auditoría
	return plan, audit.Write(ctx, q, ev)
}

// Exception es un límite fijado a mano.
type Exception struct {
	Resource  Resource
	Value     *int // nil: ilimitado
	Note      string
	UpdatedAt time.Time
}

// OperatorView es lo que ve quien opera la instalación de una organización: plan, uso, límites y excepciones.
type OperatorView struct {
	Summary    Summary
	Exceptions []Exception
	Plans      []store.Plan // todos, también los que no se ofrecen
}

// View lee la ficha de cuotas de una organización.
func (s *Service) View(ctx context.Context, org uuid.UUID) (out OperatorView, err error) {
	used, err := s.StorageBefore(ctx, org)
	if err != nil {
		return out, err
	}
	err = s.inOrg(ctx, org, func(q *store.Queries) error {
		if out.Summary, err = s.SummarizeWith(ctx, q, org, used); err != nil {
			return err
		}
		ovs, err := q.ListQuotaOverrides(ctx, org)
		if err != nil {
			return err
		}
		for _, o := range ovs {
			ex := Exception{Resource: Resource(o.Resource), Note: o.Note, UpdatedAt: o.UpdatedAt.Time}
			if o.LimitValue != nil {
				n := int(*o.LimitValue)
				ex.Value = &n
			}
			out.Exceptions = append(out.Exceptions, ex)
		}
		out.Plans, err = q.ListPlans(ctx)
		return err
	})
	return out, err
}

// Change corre un cambio del operador en su propia transacción, con la organización fijada. En una instalación de una sola
// empresa devuelve ErrSingleCompany sin tocar nada.
func (s *Service) Change(ctx context.Context, org uuid.UUID, fn func(q *store.Queries) error) error {
	if s == nil || !s.Enforce {
		return ErrSingleCompany
	}
	return s.inOrg(ctx, org, fn)
}
