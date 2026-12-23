package api

// El registro de auditoría de una organización por la API: buscar, filtrar y exportar (internal/accounts/auditoria.go, lo
// mismo que la web). Solo lectura. Lo ve un dueño; con un token, el permiso org.audit.read se marca.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

type auditEventJSON struct {
	ID           int64          `json:"id"`
	At           time.Time      `json:"at"`
	Org          string         `json:"org"`
	Actor        string         `json:"actor"`
	ActorKind    string         `json:"actor_kind"`
	Action       string         `json:"action"`
	ResourceKind string         `json:"resource_kind"`
	ResourceID   string         `json:"resource_id"`
	Result       string         `json:"result"`
	IP           string         `json:"ip"`
	Detail       map[string]any `json:"detail"`
	OnBehalfOf   string         `json:"on_behalf_of,omitempty"`
	TokenID      string         `json:"token_id,omitempty"`
}

func (a *API) auditLogRoutes() {
	a.handle("GET /api/v1/orgs/{org}/audit-log", a.need(a.auditLog))
	a.handle("GET /api/v1/orgs/{org}/audit-log/export", a.need(a.auditLogExport))
	a.handle("GET /api/v1/instance/audit-log", a.need(a.instanceAuditLog)) // auditoria_instalacion.go
	a.handle("GET /api/v1/instance/audit-log/export", a.need(a.instanceAuditLogExport))
	a.handle("GET /api/v1/orgs/{org}/security-summary", a.need(a.securitySummary)) // estado_seguridad.go
	a.handle("GET /api/v1/orgs/{org}/identity", a.need(a.identityStatus))          // identidad.go
	a.handle("GET /api/v1/orgs/{org}/config-compare", a.need(a.configCompare))     // copiar_org.go
	a.handle("GET /api/v1/orgs/{org}/contributions", a.need(a.orgContributions))   // contribuciones.go
}

func auditOut(r store.SearchAuditRow) auditEventJSON {
	e := auditEventJSON{ID: r.ID, At: r.At.Time.UTC(), Org: r.OrgSlug, Actor: r.ActorHandle, ActorKind: r.ActorKind, Action: r.Action,
		ResourceKind: r.ResourceKind, ResourceID: r.ResourceID, Result: r.Result, IP: r.Ip, Detail: map[string]any{}}
	_ = json.Unmarshal(r.Detail, &e.Detail)
	if r.OnBehalfOf != nil {
		e.OnBehalfOf = r.OnBehalfOf.String()
	}
	if r.TokenID != nil {
		e.TokenID = r.TokenID.String()
	}
	return e
}

// auditTime admite un día (AAAA-MM-DD) o un instante RFC 3339. Un día como final del rango se incluye entero.
func auditTime(s string, end bool) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if d, err := time.Parse("2006-01-02", s); err == nil {
		if end {
			d = d.AddDate(0, 0, 1)
		}
		return d, nil
	}
	return time.Parse(time.RFC3339, s)
}

// auditQuery lee los filtros; ok falso: ya se contestó el error.
func auditQuery(w http.ResponseWriter, r *http.Request) (accounts.AuditFilter, bool) {
	q := r.URL.Query()
	f := accounts.AuditFilter{Text: q.Get("q"), Action: q.Get("action"), Actor: q.Get("actor"), Result: strings.TrimSpace(q.Get("result")),
		ResourceKind: q.Get("resource_kind"), ResourceID: q.Get("resource_id")}
	var err error
	if f.From, err = auditTime(q.Get("from"), false); err == nil {
		f.Until, err = auditTime(q.Get("until"), true)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "from y until son una fecha (AAAA-MM-DD) o un instante RFC 3339.")
		return f, false
	}
	return f, true
}

func (a *API) auditLog(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	a.writeAuditPage(w, r, c, &org)
}

// writeAuditPage contesta una página de la auditoría; org nil es la de toda la instalación.
func (a *API) writeAuditPage(w http.ResponseWriter, r *http.Request, c caller, org *store.Organization) {
	f, good := auditQuery(w, r)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var before int64
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		before = n
	}
	rows, err := a.d.Accounts.SearchAudit(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, f, before, int32(limit+1))
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	page := Page[auditEventJSON]{Data: []auditEventJSON{}}
	for i, row := range rows {
		if i == limit {
			next := encodeCursor(strconv.FormatInt(rows[limit-1].ID, 10))
			page.NextCursor = &next
			setNextLink(w, r, next)
			break
		}
		page.Data = append(page.Data, auditOut(row))
	}
	ok(w, page)
}

// auditLogExport descarga lo que cumple los filtros. La descarga queda en la auditoría antes de enviar nada.
func (a *API) auditLogExport(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	a.writeAuditFile(w, r, c, &org)
}

// writeAuditFile descarga la auditoría; org nil es la de toda la instalación.
func (a *API) writeAuditFile(w http.ResponseWriter, r *http.Request, c caller, org *store.Organization) {
	f, good := auditQuery(w, r)
	if !good {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "jsonl"
	}
	x, err := a.d.Accounts.OpenAuditExport(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, f, format)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", accounts.AuditContentType(format))
	h.Set("Content-Disposition", `attachment; filename="auditoria.`+format+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Total-Rows", strconv.Itoa(x.Total))
	h.Set("X-Truncated", strconv.FormatBool(x.Truncated))
	rc := http.NewResponseController(w)
	if n, err := x.Write(r.Context(), w, format, func() { _ = rc.Flush() }); err != nil {
		slog.Error("exportación de la auditoría interrumpida", "ruta", r.URL.Path, "filas", n, "error", err)
	}
}
