package web

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// Auditoría: búsqueda, filtros y exportación. La de una organización (`/orgs/{org}/auditoria`) la leen sus dueños; la de toda la
// instalación (`/admin/auditoria`, con los eventos sin organización) solo su administrador. Los filtros viajan en la URL.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/auditoria", s.acct(s.orgAudit))
		g.HandleFunc("GET /orgs/{org}/auditoria.csv", s.acct(s.auditExport("csv", false)))
		g.HandleFunc("GET /orgs/{org}/auditoria.jsonl", s.acct(s.auditExport("jsonl", false)))
		g.HandleFunc("GET /admin/auditoria", s.adminOnly(s.adminAudit))
		g.HandleFunc("GET /admin/auditoria.csv", s.adminOnly(s.auditExport("csv", true)))
		g.HandleFunc("GET /admin/auditoria.jsonl", s.adminOnly(s.auditExport("jsonl", true)))
	})
}

func auditActionOptions() []vbase.AuditOption {
	out := make([]vbase.AuditOption, 0, len(vbase.AuditLabels)+1)
	for k, v := range vbase.AuditLabels {
		out = append(out, vbase.AuditOption{Value: k, Label: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return append([]vbase.AuditOption{{Value: "", Label: "Cualquiera"}}, out...)
}

// auditFilterOf lee los filtros de la URL. Una fecha mal escrita se ignora y se avisa.
func auditFilterOf(r *http.Request, now time.Time) (accounts.AuditFilter, vadmin.AuditForm, string) {
	q := r.URL.Query()
	form := vadmin.AuditForm{
		Text: strings.TrimSpace(q.Get("q")), Action: strings.TrimSpace(q.Get("accion")), Result: q.Get("resultado"),
		From: q.Get("desde"), To: q.Get("hasta"), Actor: strings.TrimSpace(q.Get("actor")), Kind: strings.TrimSpace(q.Get("tipo")), ID: strings.TrimSpace(q.Get("id")),
	}
	f := accounts.AuditFilter{Text: form.Text, Action: form.Action, Actor: form.Actor, ResourceKind: form.Kind, ResourceID: form.ID}
	switch form.Result {
	case "ok":
		f.Result = audit.OK
	case "denegado":
		f.Result = audit.Denied
	case "error":
		f.Result = audit.Failed
	default:
		form.Result = ""
	}
	var warn string
	if d, err := time.Parse("2006-01-02", form.From); err == nil {
		f.From = d
	} else {
		if form.From != "" {
			warn = "La fecha inicial no es válida: se usaron los últimos 30 días."
		}
		form.From = ""
	}
	if d, err := time.Parse("2006-01-02", form.To); err == nil {
		f.Until = d.AddDate(0, 0, 1) // «hasta» incluye ese día
	} else {
		if form.To != "" {
			warn = "La fecha final no es válida: se ignoró."
		}
		form.To = ""
	}
	if f.From.IsZero() { // lo que se consulta por defecto se ve en el formulario
		form.From = now.UTC().AddDate(0, 0, -accounts.AuditDefaultDays).Format("2006-01-02")
		f.From, _ = time.Parse("2006-01-02", form.From)
	}
	return f, form, warn
}

func (s *Server) orgAudit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ovm := s.orgBase(w, r, u, c, org, role, "auditoria", "Auditoría")
	vm := vadmin.AuditVM{Page: ovm.Page, Org: &ovm, Base: "/orgs/" + org.Slug + "/auditoria"}
	s.auditPage(w, r, c, &org, vm)
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm := vadmin.AuditVM{Page: s.pageFor(w, r, u, "Auditoría de la instalación", "admin", vbase.Crumb{Label: "Administración", Href: "/admin"}, vbase.Crumb{Label: "Auditoría"}), Base: "/admin/auditoria"}
	s.auditPage(w, r, c, nil, vm)
}

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request, c accounts.Caller, org *store.Organization, vm vadmin.AuditVM) {
	now := time.Now()
	f, form, warn := auditFilterOf(r, now)
	if warn != "" && vm.Flash == "" {
		vm.FlashKind, vm.Flash = "aviso", warn
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("antes"), 10, 64)
	const page = 50
	rows, err := s.accounts.SearchAudit(r.Context(), c, org, f, before, page+1)
	if err != nil {
		s.auditFail(w, r, err)
		return
	}
	defFrom := now.UTC().AddDate(0, 0, -accounts.AuditDefaultDays).Format("2006-01-02")
	qs := form.Query(defFrom)
	vm.Form, vm.Actions, vm.ExportCap = form, auditActionOptions(), accounts.AuditExportCap
	vm.Active = len(qs) > 0
	vm.MoreOpen = form.Actor != "" || form.Kind != "" || form.ID != "" || form.To != "" || form.From != defFrom
	withQ := func(base string, extra ...string) string {
		v := url.Values{}
		for k, vals := range qs {
			v[k] = vals
		}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Set(extra[i], extra[i+1])
		}
		if len(v) == 0 {
			return base
		}
		return base + "?" + v.Encode()
	}
	vm.CSV, vm.JSONL = withQ(vm.Base+".csv"), withQ(vm.Base+".jsonl")
	if form.To != "" {
		vm.Window = "Del " + form.From + " al " + form.To + "."
	} else {
		vm.Window = "Desde el " + form.From + "."
	}
	if org != nil {
		if since, err := s.quota.AuditSince(r.Context(), org.ID, now); err != nil {
			slog.Error("auditoría: límite del plan", "org", org.Slug, "error", err)
		} else if !since.IsZero() {
			vm.Window += " El plan deja consultar desde el " + ui.Fecha(since.UTC()) + "."
		}
	}
	for i, a := range rows {
		if i == page {
			vm.Next = withQ(vm.Base, "antes", strconv.FormatInt(rows[page-1].ID, 10))
			break
		}
		vm.Rows = append(vm.Rows, vbase.AuditRow{At: a.At.Time, Actor: a.ActorHandle, Kind: a.ActorKind, Action: vbase.AuditLabel(a.Action), Resource: auditResource(a.ResourceKind, a.ResourceID),
			Result: a.Result, IP: a.Ip, Detail: auditDetail(a.Detail), OrgSlug: a.OrgSlug,
			Href: auditHref(a.OrgSlug, a.Action, a.ResourceKind, a.ResourceID, a.Detail)})
	}
	s.render(w, r, http.StatusOK, vadmin.AuditPage(vm))
}

func (s *Server) auditFail(w http.ResponseWriter, r *http.Request, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindForbidden:
		s.fail(w, r, http.StatusForbidden, "Solo los dueños leen la auditoría", "El registro de accesos de una organización lo ven sus dueños; el de toda la instalación, quien tiene el rol de administración.")
	case accounts.KindInvalid:
		s.fail(w, r, http.StatusBadRequest, "Esos filtros no valen", err.Error())
	default:
		slog.Error("auditoría", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la auditoría", "Es un fallo nuestro; mira el registro del servidor.")
	}
}

func auditDetail(raw []byte) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		label := strings.ReplaceAll(k, "_", " ")
		if l := auditDetailKeys[k]; l != "" {
			label = l
		}
		switch v := m[k].(type) {
		case bool:
			if !v {
				label += ": no"
			}
		case []any:
			items := make([]string, len(v))
			for i, it := range v {
				items[i] = auditNested(it)
			}
			label += ": " + strings.Join(items, ", ")
		case float64:
			if v == 0 { // «proyectos: 0» quiere decir que no se eligió ninguno: no aporta
				continue
			}
			label += fmt.Sprintf(": %v", v)
		case string:
			label += ": " + auditValue(k, v)
		default:
			label += ": " + auditNested(v)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " · ")
}

// auditNested escribe un valor compuesto como «clave: valor», sin la forma interna de Go.
func auditNested(v any) string {
	switch v := v.(type) {
	case nil:
		return "ninguno"
	case bool:
		if v {
			return "sí"
		}
		return "no"
	case []any:
		items := make([]string, len(v))
		for i, it := range v {
			items[i] = auditNested(it)
		}
		return strings.Join(items, ", ")
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		items := make([]string, len(keys))
		for i, k := range keys {
			label := strings.ReplaceAll(k, "_", " ")
			if l := auditDetailKeys[k]; l != "" {
				label = l
			}
			items[i] = label + ": " + auditNested(v[k])
		}
		return "(" + strings.Join(items, ", ") + ")"
	default:
		return fmt.Sprint(v)
	}
}

var auditDetailKeys = map[string]string{
	"primero": "primera cuenta de la instalación", "invitación": "con invitación", "todo": "todo a lo que tiene acceso",
	"responsable_org": "a cargo de la organización", "via": "vía", "alcances": "permisos",
	"tx": "cambio", "reverts": "revierte el cambio",
}

// auditValue pone en palabras los valores que se guardan como código.
func auditValue(key, v string) string {
	switch {
	case key == "rol" && authz.Role(v).Valid():
		return authz.Role(v).Label()
	case v == "recuperacion":
		return "código de recuperación"
	case v == "totp":
		return "app de autenticación"
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return vbase.Fecha(t)
	}
	return v
}

var auditKinds = map[string]string{
	"user": "cuenta", "project": "proyecto", "org": "organización", "organization": "organización", "team": "equipo", "token": "token",
	"invitation": "invitación", "session": "sesión", "passkey": "passkey", "identity": "identidad", "agent": "agente", "auth": "entrada",
	"oauth_app": "aplicación", "oauth_grant": "autorización", "signing_key": "clave de firma", "instance": "instalación", "audit": "auditoría",
	"sso_connection": "conexión SSO", "org_domain": "dominio", "scim_token": "token SCIM", "trust_policy": "identidad de CI",
	"webhook": "webhook", "issue": "issue", "comment": "comentario", "approval": "aprobación", "invoice": "factura",
	"import": "importación", "migration": "migración", "appeal": "apelación", "sanction": "sanción", "incident": "incidente",
}

// auditResource nombra el recurso de un evento en español: «cuenta ana».
func auditResource(kind, id string) string {
	if l := auditKinds[kind]; l != "" {
		kind = l
	}
	if _, err := uuid.Parse(id); err == nil { // un identificador interno no le dice nada a quien lee; la exportación lo lleva
		id = ""
	}
	if id == "recuperacion" { // «entrada por enlace de recuperación», no el código que se guarda
		id = "por enlace de recuperación"
	}
	return strings.TrimSpace(kind + " " + id)
}

// auditHref es la dirección de lo que un hecho dejó y aún se puede abrir: la propuesta, el cambio, las aprobaciones o el
// proyecto. "" cuando no hay a dónde ir (por ejemplo, un proyecto borrado).
func auditHref(org, action, kind, id string, raw []byte) string {
	var d struct {
		Proyecto  string `json:"proyecto"`
		Propuesta int    `json:"propuesta"`
		Tx        uint64 `json:"tx"`
		Source    uint64 `json:"source"`
		Tronco    string `json:"tronco"`
	}
	_ = json.Unmarshal(raw, &d) // un detalle de otra forma deja los campos vacíos: sin enlace
	if d.Proyecto == "" && kind == "project" && (action == audit.ProjectVisibility || action == audit.VisibilitySynced) {
		if _, err := uuid.Parse(id); err != nil {
			d.Proyecto = id
		}
	}
	if org == "" || d.Proyecto == "" {
		return ""
	}
	base := "/" + url.PathEscape(org) + "/" + url.PathEscape(d.Proyecto)
	switch {
	case (action == audit.ProposalMerged || action == audit.ProposalLandedUnmarked || action == audit.ProposalAutoMergeOn || action == audit.ProposalAutoMergeOff ||
		action == audit.ProposalVerdict || action == audit.ProposalVerdictWithdrawn || action == audit.ProposalVerdictDismissed) && d.Propuesta > 0:
		return base + "/propuestas/" + strconv.Itoa(d.Propuesta)
	case action == audit.ReviewWithdrawn && d.Tx > 0:
		return base + "/cambio/" + strconv.FormatUint(d.Tx, 10)
	case action == "code.revert" && d.Tx > 0 && d.Tronco != "": // la numeración es la del tronco de versión
		return ui.TrunkChangeHref(base, d.Tronco, d.Tx)
	case action == "code.revert" && d.Tx > 0:
		return base + "/cambio/" + strconv.FormatUint(d.Tx, 10)
	case action == "code.revert": // retenido por una zona protegida
		return base + "/aprobaciones"
	case action == "code.graft" && d.Source > 0: // el cambio de principal dice en qué troncos está
		return base + "/cambio/" + strconv.FormatUint(d.Source, 10)
	case strings.HasPrefix(action, "approval."):
		if d.Tronco != "" {
			return base + "/aprobaciones/historial?destino=" + url.QueryEscape(d.Tronco)
		}
		return base + "/aprobaciones/historial"
	case action == audit.ProjectVisibility || action == audit.VisibilitySynced:
		return base
	}
	return ""
}

// ---- exportación ----

// auditExport descarga los eventos que cumplen los filtros de la URL, en flujo (bloques de 1000), hasta el tope. La exportación
// se anota en la auditoría antes de enviar nada.
func (s *Server) auditExport(format string, instance bool) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		var org *store.Organization
		scope := "instalacion"
		if !instance {
			o, _, ok := s.loadOrg(w, r, c)
			if !ok {
				return
			}
			org, scope = &o, o.Slug
		}
		f, _, _ := auditFilterOf(r, time.Now())
		x, err := s.accounts.OpenAuditExport(r.Context(), c, org, f, format)
		if err != nil {
			if accounts.KindOf(err) == accounts.KindForbidden {
				s.fail(w, r, http.StatusForbidden, "Solo los dueños exportan la auditoría", "La exportación de una organización es de sus dueños; la de toda la instalación, de quien tiene el rol de administración.")
				return
			}
			s.auditFail(w, r, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", accounts.AuditContentType(format))
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="auditoria-%s-%s.%s"`, scope, time.Now().UTC().Format("20060102"), format))
		h.Set("Cache-Control", "no-store")
		h.Set("X-Jighub-Filas", strconv.Itoa(x.Total))
		h.Set("X-Jighub-Truncado", strconv.FormatBool(x.Truncated))
		rc := http.NewResponseController(w)
		if n, err := x.Write(r.Context(), w, format, func() { _ = rc.Flush() }); err != nil {
			slog.Error("exportación de la auditoría interrumpida", "ruta", r.URL.Path, "filas", n, "error", err)
		}
	}
}

// csvCell evita que una hoja de cálculo interprete como fórmula un texto que empieza por = + - @.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
