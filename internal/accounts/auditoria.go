package accounts

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Límites de la búsqueda y de la exportación de la auditoría.
const (
	// AuditExportCap es el máximo de filas de una exportación; si hay más, se exportan las más nuevas y se avisa.
	AuditExportCap = 100000
	// AuditDefaultDays es la ventana por defecto cuando no se da fecha de inicio: así Postgres solo mira las particiones recientes.
	AuditDefaultDays = 30

	auditChunk   = 1000
	auditMaxPage = 200
)

// AuditFilter son los criterios de búsqueda. Todos son opcionales salvo el rango de fechas, que siempre existe: sin
// From se usan los últimos AuditDefaultDays días. Until es exclusivo.
type AuditFilter struct {
	Actor        string // handle de quien hizo la acción
	Action       string // nombre estable de la acción (audit.*)
	Result       string // ok | denied | error
	ResourceKind string
	ResourceID   string
	Text         string // texto libre sobre recurso y detalle
	From, Until  time.Time
}

// Normalize rellena el rango y recorta los textos. Devuelve el filtro listo para consultar.
func (f AuditFilter) Normalize(now time.Time) (AuditFilter, error) {
	f.Actor = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Actor), "@"))
	f.Action, f.ResourceKind, f.ResourceID = strings.TrimSpace(f.Action), strings.TrimSpace(f.ResourceKind), strings.TrimSpace(f.ResourceID)
	f.Text = strings.TrimSpace(f.Text)
	switch f.Result {
	case "", audit.OK, audit.Denied, audit.Failed:
	default:
		return f, atField(errVisto(KindInvalid, func(ctx context.Context) string {
			return textos.OrgAErrAuditResult.T(ctx, audit.OK, audit.Denied, audit.Failed)
		}),
			campoerr.Dato{Field: "result", Allowed: []string{audit.OK, audit.Denied, audit.Failed}})
	}
	if f.From.IsZero() {
		f.From = now.AddDate(0, 0, -AuditDefaultDays)
	}
	if f.Until.IsZero() {
		f.Until = now.Add(24 * time.Hour)
	}
	if !f.Until.After(f.From) {
		return f, errFijo(KindInvalid, textos.OrgAErrAuditDates)
	}
	if len(f.Text) > 200 || len(f.ResourceID) > 200 {
		return f, errFijo(KindInvalid, textos.OrgAErrAuditSearchLong)
	}
	return f, nil
}

// Summary describe los filtros puestos (para el detalle de la exportación): solo los que tienen valor.
func (f AuditFilter) Summary() map[string]any {
	m := map[string]any{"desde": f.From.UTC().Format(time.RFC3339), "hasta": f.Until.UTC().Format(time.RFC3339)}
	for k, v := range map[string]string{"actor": f.Actor, "acción": f.Action, "resultado": f.Result, "recurso_tipo": f.ResourceKind, "recurso_id": f.ResourceID, "texto": f.Text} { // idioma: no, auditoría
		if v != "" {
			m[k] = v
		}
	}
	return m
}

func nz(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (f AuditFilter) searchParams(org *store.Organization, before int64, limit int32) store.SearchAuditParams {
	p := store.SearchAuditParams{Since: ts(f.From), Until: ts(f.Until), Before: before, Lim: limit,
		Actor: nz(f.Actor), Action: nz(f.Action), Result: nz(f.Result), ResourceKind: nz(f.ResourceKind), ResourceID: nz(f.ResourceID), Q: nz(f.Text)}
	if org != nil {
		p.OrgID = &org.ID
	}
	return p
}

// authorizeAudit decide quién lee la auditoría: los dueños de una organización la suya; el administrador de la instalación,
// la de toda la instalación (incluidos los eventos sin organización).
func (s *Service) authorizeAudit(ctx context.Context, c Caller, org *store.Organization) error {
	if org == nil {
		// Administrar la instalación no es un permiso de token: con uno (API, MCP, jh) se pregunta por la persona, y solo si
		// lleva marcado leer la auditoría y no está recortado.
		if t := c.Actor.Token; t != nil && c.Actor.IsHuman() && t.Permissions[authz.OrgAudit] && !t.ListsProjects() {
			c.Actor.Token = nil // c es una copia: la exportación se anota con el token
		}
		return s.must(ctx, c, authz.InstanceRead, authz.Resource{Kind: authz.KindInstance}, nil, "audit", "instance")
	}
	// Un token acotado a unos proyectos no lee la auditoría de toda la organización.
	if c.Actor.Token.ProjectBounded(org.ID) {
		return s.denied(ctx, c, &org.ID, authz.OrgAudit, "org", org.Slug)
	}
	return s.must(ctx, c, authz.OrgAudit, authz.OrgRes(org.ID), &org.ID, "org", org.Slug)
}

// readAudit corre la consulta con el contexto de la organización fijado (Row Level Security del modo cloud).
func (s *Service) readAudit(ctx context.Context, org *store.Organization, fn func(q *store.Queries) error) error {
	if org == nil {
		return fn(s.q)
	}
	return s.tx(ctx, &org.ID, fn)
}

// retain recorta el inicio del rango a lo que el plan de la organización deja consultar. La auditoría de la instalación no
// tiene tope.
func (s *Service) retain(ctx context.Context, org *store.Organization, f AuditFilter) (AuditFilter, error) {
	if org == nil || s.Quota == nil {
		return f, nil
	}
	since, err := s.Quota.AuditSince(ctx, org.ID, s.now())
	if err == nil && f.From.Before(since) {
		f.From = since
	}
	return f, err
}

// SearchAudit devuelve una página de eventos (los más nuevos primero, anteriores al id `before`) que cumplen el filtro.
// org nil es la auditoría de toda la instalación y solo la lee el administrador.
func (s *Service) SearchAudit(ctx context.Context, c Caller, org *store.Organization, f AuditFilter, before int64, limit int32) ([]store.SearchAuditRow, error) {
	if err := s.authorizeAudit(ctx, c, org); err != nil {
		return nil, err
	}
	f, err := f.Normalize(s.now())
	if err != nil {
		return nil, err
	}
	if f, err = s.retain(ctx, org, f); err != nil {
		return nil, err
	}
	if before <= 0 {
		before = 1 << 62
	}
	if limit <= 0 || limit > auditMaxPage {
		limit = 50
	}
	var rows []store.SearchAuditRow
	err = s.readAudit(ctx, org, func(q *store.Queries) (err error) {
		rows, err = q.SearchAudit(ctx, f.searchParams(org, before, limit))
		return err
	})
	for i := range rows {
		rows[i].Detail = RedactDetail(rows[i].Detail)
		rows[i].ResourceID = redactText(rows[i].ResourceID)
	}
	return rows, err
}

// AuditExport es una exportación autorizada y ya anotada en la auditoría. Each recorre las filas en bloques, sin cargarlas todas.
type AuditExport struct {
	Total     int  // filas que se enviarán (tope AuditExportCap)
	Truncated bool // hay más filas que el tope: se exportan las más nuevas
	svc       *Service
	org       *store.Organization
	filter    AuditFilter
	before    int64
}

// OpenAuditExport autoriza la exportación, cuenta las filas y deja el evento `audit.exported` antes de entregar nada.
// format es csv o jsonl.
func (s *Service) OpenAuditExport(ctx context.Context, c Caller, org *store.Organization, f AuditFilter, format string) (*AuditExport, error) {
	if err := s.authorizeAudit(ctx, c, org); err != nil {
		return nil, err
	}
	if format != "csv" && format != "jsonl" {
		return nil, atField(errFijo(KindInvalid, textos.OrgAErrExportFormat), campoerr.Dato{Field: "format", Allowed: []string{"csv", "jsonl"}})
	}
	f, err := f.Normalize(s.now())
	if err != nil {
		return nil, err
	}
	if f, err = s.retain(ctx, org, f); err != nil {
		return nil, err
	}
	x := &AuditExport{svc: s, org: org, filter: f}
	err = s.readAudit(ctx, org, func(q *store.Queries) error {
		high, err := q.AuditHighWater(ctx)
		if err != nil {
			return err
		}
		x.before = high + 1
		p := f.searchParams(org, x.before, 0)
		n, err := q.CountAuditCapped(ctx, store.CountAuditCappedParams{Since: p.Since, Until: p.Until, Before: x.before, OrgID: p.OrgID, Actor: p.Actor,
			Action: p.Action, Result: p.Result, ResourceKind: p.ResourceKind, ResourceID: p.ResourceID, Q: p.Q, Cap: AuditExportCap + 1})
		if err != nil {
			return err
		}
		x.Total, x.Truncated = int(n), n > AuditExportCap
		if x.Truncated {
			x.Total = AuditExportCap
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	id, orgID := "instance", (*uuid.UUID)(nil)
	if org != nil {
		id, orgID = org.Slug, &org.ID
	}
	detail := f.Summary()
	detail["formato"], detail["filas"], detail["truncado"] = format, x.Total, x.Truncated
	err = s.tx(ctx, orgID, func(q *store.Queries) error {
		return audit.Write(ctx, q, audit.Event{OrgID: orgID, Action: audit.Exported, ResourceKind: "audit", ResourceID: id, IP: c.IP, Detail: detail}.By(c.Actor))
	})
	if err != nil {
		return nil, err
	}
	return x, nil
}

// Each entrega las filas en orden (las más nuevas primero), en bloques, hasta Total. Si fn falla, se detiene.
func (x *AuditExport) Each(ctx context.Context, fn func(store.SearchAuditRow) error) error {
	sent, before := 0, x.before
	for sent < x.Total {
		n := int32(auditChunk)
		if left := x.Total - sent; left < int(n) {
			n = int32(left)
		}
		var rows []store.SearchAuditRow
		err := x.svc.readAudit(ctx, x.org, func(q *store.Queries) (err error) {
			rows, err = q.SearchAudit(ctx, x.filter.searchParams(x.org, before, n))
			return err
		})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			r.Detail = RedactDetail(r.Detail)
			r.ResourceID = redactText(r.ResourceID)
			if err := fn(r); err != nil {
				return err
			}
		}
		sent += len(rows)
		before = rows[len(rows)-1].ID
	}
	return nil
}

// ---- secretos: nunca salen en la auditoría ----

var (
	secretKeyRe = regexp.MustCompile(`(?i)secret|secreto|password|contrase|clave|token|hash|bearer|authorization|jwt|cookie|credencial`)
	secretValRe = regexp.MustCompile(`jh_[a-z]+_[A-Za-z0-9_-]{12,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`)
)

const omitted = "[omitido]"

func redactText(s string) string { return secretValRe.ReplaceAllString(s, omitted) }

// canHoldSecret dice si un valor del detalle podría contener un secreto: texto, objetos y listas sí; números y booleanos no
// (un contador como «tokens_revocados: 3» se conserva aunque su nombre mencione tokens).
func canHoldSecret(v any) bool {
	switch v.(type) {
	case float64, bool, nil:
		return false
	}
	return true
}

func redactValue(v any) any {
	switch t := v.(type) {
	case string:
		return redactText(t)
	case map[string]any:
		for k, x := range t {
			if secretKeyRe.MatchString(k) && canHoldSecret(x) {
				t[k] = omitted
			} else {
				t[k] = redactValue(x)
			}
		}
		return t
	case []any:
		for i := range t {
			t[i] = redactValue(t[i])
		}
		return t
	}
	return v
}

// RedactDetail quita de un detalle de auditoría lo que parezca un secreto: claves cuyo nombre lo sugiere (token, secreto,
// clave, contraseña…) y valores con forma de token de jighub (`jh_…`) o JWT. El detalle ya no se escribe con secretos; esto
// es la segunda barrera para lo que salga de la base.
func RedactDetail(raw []byte) []byte {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return []byte(`{}`)
	}
	out, err := json.Marshal(redactValue(m))
	if err != nil {
		return []byte(`{}`)
	}
	return out
}
