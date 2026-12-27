package web

import (
	"context"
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
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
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

// auditES es el contexto de lo que se escribe en español para quien no pasa un idioma.
var auditES = idioma.Con(context.Background(), string(idioma.ES))

func auditActionOptions(ctx context.Context) []vbase.AuditOption {
	out := make([]vbase.AuditOption, 0, len(vbase.AuditLabels)+1)
	for k := range vbase.AuditLabels {
		out = append(out, vbase.AuditOption{Value: k, Label: vbase.AuditLabelIn(ctx, k)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return append([]vbase.AuditOption{{Value: "", Label: textos.OrgAAny.T(ctx)}}, out...)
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
			warn = textos.OrgABadFrom.T(r.Context())
		}
		form.From = ""
	}
	if d, err := time.Parse("2006-01-02", form.To); err == nil {
		f.Until = d.AddDate(0, 0, 1) // «hasta» incluye ese día
	} else {
		if form.To != "" {
			warn = textos.OrgABadTo.T(r.Context())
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
	ovm := s.orgBase(w, r, u, c, org, role, "auditoria", textos.OrgAAuditLog.T(r.Context()))
	vm := vadmin.AuditVM{Page: ovm.Page, Org: &ovm, Base: "/orgs/" + org.Slug + "/auditoria"}
	s.auditPage(w, r, c, &org, vm)
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vadmin.AuditVM{Page: s.pageFor(w, r, u, textos.OrgAInstallAudit.T(ctx), "admin", vbase.Crumb{Label: textos.OrgAAdmin.T(ctx), Href: "/admin"}, vbase.Crumb{Label: textos.OrgAAuditLog.T(ctx)}), Base: "/admin/auditoria"}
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
	vm.Form, vm.Actions, vm.ExportCap = form, auditActionOptions(r.Context()), accounts.AuditExportCap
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
		vm.Window = textos.OrgAFromTo.T(r.Context(), form.From, form.To)
	} else {
		vm.Window = textos.OrgASinceDate.T(r.Context(), form.From)
	}
	if org != nil {
		if since, err := s.quota.AuditSince(r.Context(), org.ID, now); err != nil {
			slog.Error("auditoría: límite del plan", "org", org.Slug, "error", err)
		} else if !since.IsZero() {
			vm.Window += " " + textos.OrgAPlanSince.T(r.Context(), idioma.Dia(r.Context(), since.UTC()))
		}
	}
	for i, a := range rows {
		if i == page {
			vm.Next = withQ(vm.Base, "antes", strconv.FormatInt(rows[page-1].ID, 10))
			break
		}
		vm.Rows = append(vm.Rows, vbase.AuditRow{At: a.At.Time, Actor: a.ActorHandle, Kind: a.ActorKind, Action: vbase.AuditLabelIn(r.Context(), a.Action), Resource: auditResourceIn(r.Context(), a.ResourceKind, a.ResourceID),
			Result: a.Result, IP: a.Ip, Detail: auditDetailIn(r.Context(), a.Detail), OrgSlug: a.OrgSlug,
			Href: auditHref(a.OrgSlug, a.Action, a.ResourceKind, a.ResourceID, a.Detail)})
	}
	s.render(w, r, http.StatusOK, vadmin.AuditPage(vm))
}

func (s *Server) auditFail(w http.ResponseWriter, r *http.Request, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindForbidden:
		s.fail(w, r, http.StatusForbidden, textos.OrgAOnlyOwnersRead.T(r.Context()), textos.OrgAAuditWho.T(r.Context()))
	case accounts.KindInvalid:
		s.fail(w, r, http.StatusBadRequest, textos.OrgABadFilters.T(r.Context()), accounts.Mensaje(r.Context(), err))
	default:
		slog.Error("auditoría", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgAAuditUnread.T(r.Context()), textos.OrgAOurFault.T(r.Context()))
	}
}

func auditDetail(raw []byte) string { return auditDetailIn(auditES, raw) }

// auditDetailIn escribe el detalle guardado de un hecho en el idioma de ctx.
func auditDetailIn(ctx context.Context, raw []byte) string {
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
		label := auditDetailLabel(ctx, k)
		switch v := m[k].(type) {
		case bool:
			if !v {
				label += ": " + textos.OrgANo.T(ctx)
			}
		case []any:
			if len(v) == 0 {
				continue
			}
			items := make([]string, len(v))
			for i, it := range v {
				items[i] = auditNested(ctx, it)
			}
			label += ": " + strings.Join(items, ", ")
		case float64:
			if v == 0 { // «proyectos: 0» quiere decir que no se eligió ninguno: no aporta
				continue
			}
			label += fmt.Sprintf(": %v", v)
		case string:
			label += ": " + auditValue(ctx, k, v)
		default:
			label += ": " + auditNested(ctx, v)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " · ")
}

// auditNested escribe un valor compuesto como «clave: valor», sin la forma interna de Go.
func auditNested(ctx context.Context, v any) string {
	switch v := v.(type) {
	case nil:
		return textos.OrgANone.T(ctx)
	case bool:
		if v {
			return textos.OrgAYes.T(ctx)
		}
		return textos.OrgANo.T(ctx)
	case []any:
		items := make([]string, len(v))
		for i, it := range v {
			items[i] = auditNested(ctx, it)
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
			items[i] = auditDetailLabel(ctx, k) + ": " + auditNested(ctx, v[k])
		}
		return "(" + strings.Join(items, ", ") + ")"
	default:
		return fmt.Sprint(v)
	}
}

// auditDetailKeys son los nombres de las claves del detalle; una que no está se escribe como se guarda.
var auditDetailKeys = map[string]idioma.Texto{
	"primero":         textos.OrgAKeyFirst,        // idioma: no, clave guardada
	"invitación":      textos.OrgAKeyInvite,       // idioma: no, clave guardada
	"todo":            textos.OrgAKeyAll,          // idioma: no, clave guardada
	"responsable_org": textos.OrgAKeyRespOrg,      // idioma: no, clave guardada
	"via":             textos.OrgAKeyVia,          // idioma: no, clave guardada
	"alcances":        textos.OrgAKeyScopes,       // idioma: no, clave guardada
	"tx":              textos.OrgAKeyChange,       // idioma: no, clave guardada
	"reverts":         textos.OrgAKeyReverts,      // idioma: no, clave guardada
	"usuario":         textos.OrgAKeyUser,         // idioma: no, clave guardada
	"rol":             textos.OrgAKeyRole,         // idioma: no, clave guardada
	"proyecto":        textos.OrgAKeyProject,      // idioma: no, clave guardada
	"equipo":          textos.OrgAKeyTeam,         // idioma: no, clave guardada
	"antes":           textos.OrgAKeyBefore,       // idioma: no, clave guardada
	"después":         textos.OrgAKeyAfter,        // idioma: no, clave guardada
	"propuesto":       textos.OrgAKeyOffered,      // idioma: no, clave guardada
	"visibilidad":     textos.OrgAKeyVisibility,   // idioma: no, clave guardada
	"motivo":          textos.OrgAKeyReason,       // idioma: no, clave guardada
	"cuentas":         textos.OrgAKeyAccounts,     // idioma: no, clave guardada
	"origen":          textos.OrgAKeyOrigin,       // idioma: no, clave guardada
	"comprobacion":    textos.OrgAKeyCheck,        // idioma: no, clave guardada
	"caduca":          textos.OrgAKeyExpires,      // idioma: no, clave guardada
	"acción":          textos.OrgAKeyAction,       // idioma: no, clave guardada
	"por_peticion":    textos.OrgAKeyByRequest,    // idioma: no, clave guardada
	"rol_propio":      textos.OrgAKeyCustomRole,   // idioma: no, clave guardada
	"proyecto_de_jig": textos.OrgAKeyJigProject,   // idioma: no, clave guardada
	"método":          textos.OrgAKeyMethod,       // idioma: no, clave guardada
	"proveedor":       textos.OrgAKeyProvider,     // idioma: no, clave guardada
	"segundo_factor":  textos.OrgAKeySecondFactor, // idioma: no, clave guardada
}

func auditDetailLabel(ctx context.Context, k string) string {
	if t, ok := auditDetailKeys[k]; ok {
		return t.T(ctx)
	}
	if t, ok := textos.CuentasRegistroClaves[k]; ok {
		return t.T(ctx)
	}
	return strings.ReplaceAll(k, "_", " ")
}

// auditValue pone en palabras los valores que se guardan como código.
func auditValue(ctx context.Context, key, v string) string {
	switch {
	case key == "rol" && authz.Role(v).Valid():
		return authz.Role(v).LabelIn(ctx)
	case v == "recuperacion":
		return textos.OrgARecoveryCode.T(ctx)
	case v == "totp":
		return textos.OrgAAuthApp.T(ctx)
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		if idioma.Actual(ctx) == idioma.ES {
			return vbase.Fecha(t)
		}
		return idioma.Dia(ctx, t.Local())
	}
	return v
}

var auditKindTexts = map[string]idioma.Texto{
	"user":           textos.OrgAKindAccount,    // idioma: no, clave guardada
	"project":        textos.OrgAKindProject,    // idioma: no, clave guardada
	"org":            textos.OrgAKindOrg,        // idioma: no, clave guardada
	"organization":   textos.OrgAKindOrg,        // idioma: no, clave guardada
	"team":           textos.OrgAKindTeam,       // idioma: no, clave guardada
	"token":          textos.OrgAKindToken,      // idioma: no, clave guardada
	"invitation":     textos.OrgAKindInvitation, // idioma: no, clave guardada
	"session":        textos.OrgAKindSession,    // idioma: no, clave guardada
	"passkey":        textos.OrgAKindPasskey,    // idioma: no, clave guardada
	"identity":       textos.OrgAKindIdentity,   // idioma: no, clave guardada
	"agent":          textos.OrgAKindAgent,      // idioma: no, clave guardada
	"auth":           textos.OrgAKindAuth,       // idioma: no, clave guardada
	"oauth_app":      textos.OrgAKindApp,        // idioma: no, clave guardada
	"oauth_grant":    textos.OrgAKindGrant,      // idioma: no, clave guardada
	"signing_key":    textos.OrgAKindSigningKey, // idioma: no, clave guardada
	"instance":       textos.OrgAKindInstance,   // idioma: no, clave guardada
	"audit":          textos.OrgAKindAudit,      // idioma: no, clave guardada
	"sso_connection": textos.OrgAKindSSO,        // idioma: no, clave guardada
	"org_domain":     textos.OrgAKindDomain,     // idioma: no, clave guardada
	"scim_token":     textos.OrgAKindScimToken,  // idioma: no, clave guardada
	"trust_policy":   textos.OrgAKindCIIdentity, // idioma: no, clave guardada
	"webhook":        textos.OrgAKindWebhook,    // idioma: no, clave guardada
	"issue":          textos.OrgAKindIssue,      // idioma: no, clave guardada
	"comment":        textos.OrgAKindComment,    // idioma: no, clave guardada
	"approval":       textos.OrgAKindApproval,   // idioma: no, clave guardada
	"invoice":        textos.OrgAKindInvoice,    // idioma: no, clave guardada
	"import":         textos.OrgAKindImport,     // idioma: no, clave guardada
	"migration":      textos.OrgAKindMigration,  // idioma: no, clave guardada
	"appeal":         textos.OrgAKindAppeal,     // idioma: no, clave guardada
	"sanction":       textos.OrgAKindSanction,   // idioma: no, clave guardada
	"incident":       textos.OrgAKindIncident,   // idioma: no, clave guardada
}

// auditKinds son los mismos nombres en español. Otras zonas añaden los suyos aquí.
var auditKinds = func() map[string]string {
	m := make(map[string]string, len(auditKindTexts))
	for k, t := range auditKindTexts {
		m[k] = t.En(idioma.ES)
	}
	return m
}()

// auditResource nombra el recurso de un evento en español: «cuenta ana».
func auditResource(kind, id string) string { return auditResourceIn(auditES, kind, id) }

// auditResourceIn es auditResource en el idioma de ctx.
func auditResourceIn(ctx context.Context, kind, id string) string {
	if l := auditKinds[kind]; l != "" {
		if t, ok := auditKindTexts[kind]; ok && t.En(idioma.ES) == l {
			l = t.T(ctx)
		}
		kind = l
	}
	if _, err := uuid.Parse(id); err == nil { // un identificador interno no le dice nada a quien lee; la exportación lo lleva
		id = ""
	}
	if id == "recuperacion" { // «entrada por enlace de recuperación», no el código que se guarda
		id = textos.OrgAByRecoveryLink.T(ctx)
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
				s.fail(w, r, http.StatusForbidden, textos.OrgAOnlyOwnerExport.T(r.Context()), textos.OrgAExportWho.T(r.Context()))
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
