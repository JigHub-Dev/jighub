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

var auditLabels = map[string]string{
	"incident.claim": "Tomó un incidente", "incident.release": "Soltó un incidente", "incident.note": "Escribió una nota de incidente", "incident.note.delete": "Borró una nota de incidente",
	"incident.queue": "Mandó un incidente a la cola", "incident.queue_auto": "Cambió que los incidentes vayan solos a la cola",
	"auth.login.passkey": "Entró con passkey", "auth.login.github": "Entró con GitHub", "auth.login.google": "Entró con Google",
	"auth.login.recovery": "Entró con enlace de recuperación", "auth.login.failed": "Entrada fallida", "auth.logout": "Salió",
	"auth.login.new_device": "Entró desde un dispositivo nuevo", "auth.session.revoked": "Cerró una sesión", "auth.session.revoked_others": "Cerró las demás sesiones",
	"auth.access.closed":        "Cerró sesiones y accesos desde el servidor",
	"instance.import.forgotten": "Cerró lo que dejó una importación sin terminar",
	"project.restore.closed":    "Cerró un proyecto borrado que volvió con un respaldo",
	"project.restore.kept":      "Se salvó un proyecto borrado al restaurar un respaldo",
	"instance.restore.purged":   "Volvió a eliminar lo que un respaldo había traído de vuelta",
	"instance.notice.set":       "Puso un aviso en la instalación", "instance.notice.cleared": "Quitó el aviso de la instalación",
	"instance.alerts.changed": "Cambió los avisos de la instalación",
	"instance.limits.changed": "Cambió un límite de peticiones", "instance.usage.read": "Sacó el informe de uso de la instalación",
	"instance.signin_notice.updated": "Cambió el aviso de la pantalla de entrada",
	"instance.inactive.policy":       "Cambió la desactivación de cuentas inactivas", "instance.inactive.disabled": "Desactivó cuentas inactivas",
	"instance.maintenance.on": "Puso la instalación en solo lectura", "instance.maintenance.off": "Quitó el modo de solo lectura",
	"auth.signup": "Creó su cuenta", "auth.passkey.added": "Añadió una passkey", "auth.passkey.removed": "Quitó una passkey",
	"auth.identity.linked": "Vinculó una forma de entrada", "auth.identity.unlinked": "Desvinculó una forma de entrada",
	"token.created": "Creó un token", "token.revoked": "Revocó un token", "token.rotated": "Rotó un token",
	"token.exchanged": "Cambió un token por uno de jigd", "token.rejected": "Token rechazado", "signing_key.rotated": "Rotó la clave de firma",
	"org.created": "Creó la organización", "org.member.added": "Añadió un miembro", "org.member.role": "Cambió el rol de un miembro",
	"org.member.removed": "Quitó a un miembro", "account.access.cut": "Cortó lo guardado de una cuenta que salió", "org.invitation.created": "Creó una invitación", "org.invitation.used": "Se usó una invitación", "org.invitation.claimed": "Creó su cuenta con una invitación",
	"org.invitation.revoked": "Anuló una invitación", "org.invitation.rejected": "Rechazó una invitación", "team.created": "Creó un equipo", "team.deleted": "Borró un equipo",
	"team.member.added": "Añadió a un equipo", "team.member.removed": "Quitó de un equipo", "team.parent.set": "Cambió el equipo padre", "team.updated": "Cambió un equipo (nombre, descripción o reparto de revisiones)", "team.provider.allow": "Permitió que el proveedor de identidad llene un equipo",
	audit.TeamJoined: "Entró en un equipo", "team.join.requested": "Pidió entrar a un equipo", "team.join.cancelled": "Anuló su petición de entrar a un equipo", "team.join.rejected": "Rechazó una petición de entrar a un equipo",
	"team.maintainer.added": "Nombró un mantenedor de equipo", "team.maintainer.removed": "Quitó un mantenedor de equipo", "project.created": "Registró un proyecto",
	"project.role.set": "Dio acceso a un proyecto", "project.role.removed": "Quitó un acceso", audit.ProjectRoleExpiry: "Cambió la caducidad de un acceso", audit.ProjectRoleExpired: "Retiró un acceso que caducó", "project.visibility": "Cambió la visibilidad",
	"project.jig.doubt": "El proyecto de jig se volvió a crear por fuera: quedó en duda", "project.jig.relinked": "Volvió a enlazar el proyecto de jig", "project.jig.unlinked": "Desligó el proyecto de jig: era otro",
	"project.updated": "Cambió el proyecto", audit.ProjectSections: "Encendió o apagó secciones del proyecto", "project.dependency.dismissed": "Descartó un aviso de dependencia", "project.dependency.reopened": "Reabrió un aviso de dependencia", "project.deleted": "Borró un proyecto", audit.ProjectTransferred: "Traspasó un proyecto", "proposal.merged": "Unió una propuesta", audit.ProposalLandedUnmarked: "Entró en el tronco una propuesta que no quedó marcada como unida", audit.ProposalAutoMergeOn: "Dejó pedido unir una propuesta cuando pase", audit.ProposalAutoMergeOff: "Se quitó la unión automática de una propuesta", audit.ProposalVerdict: "Revisó una propuesta", audit.ProposalVerdictWithdrawn: "Retiró su veredicto de una propuesta", audit.ReviewWithdrawn: "Retiró su visto bueno de un cambio", audit.ProposalVerdictDismissed: "Descartó un veredicto de una propuesta", audit.ProposalReviewSettings: "Cambió los ajustes de revisión de un proyecto", "code.revert": "Revirtió un cambio", audit.ProjectRenamed: "Cambió la dirección de un proyecto", audit.OrgRenamed: "Cambió el nombre de la organización", audit.AccountRenamed: "Cambió su nombre de usuario", "code.graft": "Llevó un cambio a una versión", "agent.created": "Creó un agente", "agent.updated": "Cambió el perfil de un agente",
	"agent.disabled": "Cambió el estado de un agente", "access.denied": "Acceso denegado",
	"project.visibility.sync": "Sincronizó la visibilidad con jig", "project.derive": "Derivó un proyecto", "project.pull_upstream": "Trajo lo nuevo del original", "project.presentation": "Cambió la presentación del proyecto", "project.cover.set": "Subió la imagen del proyecto", "project.cover.remove": "Quitó la imagen del proyecto", "project.discussion.category": "Cambió las categorías de discusiones", "project.discussion.inactivity": "Cambió el cierre de discusiones sin actividad",
	"approval.approve": "Aprobó un cambio", "approval.reject": "Rechazó un cambio", "approval.withdraw": "Retiró un cambio retenido", "tropiezo.resolve": "Marcó un tropiezo como resuelto", "moderation.resolve": "Resolvió un reporte", "moderation.block": "Bloqueó una cuenta",
	"moderation.appeal.resolve": "Resolvió una apelación", "moderation.org.block": "Bloqueó una cuenta en la organización", "moderation.org.unblock": "Quitó un bloqueo de la organización",
	"moderation.account.hide": "Ocultó en bloque lo de una cuenta", "moderation.account.show": "Restauró en bloque lo de una cuenta",
	"moderation.org.held.setting": "Cambió la retención de primeras contribuciones en la organización",
	"moderation.org.limit.set":    "Limitó la interacción en la organización", "moderation.org.limit.lift": "Quitó el límite de interacción de la organización",
	"org.list.create": "Creó una lista de la organización", "org.list.update": "Cambió una lista de la organización", "org.list.delete": "Borró una lista de la organización",
	"audit.exported": "Exportó la auditoría", "user.disabled": "Desactivó una cuenta", "user.enabled": "Reactivó una cuenta",
	"instance.admin.granted": "Dio el rol de administración", "instance.admin.revoked": "Quitó el rol de administración",
	"storage.limit.set": "Cambió el tope de espacio de una persona", "storage.limit.cleared": "Devolvió una persona al tope de espacio de la instalación",
	"automation.created": "Creó una automatización", "automation.paused": "Pausó una automatización", "automation.enabled": "Encendió una automatización", "automation.updated": "Cambió una automatización",
	"automation.deleted": "Borró una automatización", "automation.disabled": "jighub apagó una automatización",
	"agent.limit.set": "Cambió el tope de agentes de una persona", "agent.limit.cleared": "Devolvió una persona al tope de agentes de la instalación",
}

// AuditVM es la pantalla de auditoría de una organización (Org) o de toda la instalación (Org nil).
type AuditVM struct {
	Page
	Org       *OrgVM
	Base      string // «/orgs/acme/auditoria» o «/admin/auditoria»
	Rows      []AuditRow
	Form      AuditForm
	Actions   []AuditOption
	Active    bool   // hay algún filtro puesto
	MoreOpen  bool   // algún filtro de «Más filtros» está puesto
	Next      string // enlace a la página siguiente
	CSV       string
	JSONL     string
	ExportCap int
	Window    string
}

// AuditOption es una opción de un desplegable.
type AuditOption struct{ Value, Label string }

// AuditForm son los valores del formulario de filtros tal como se muestran.
type AuditForm struct{ Text, Action, Result, From, To, Actor, Kind, ID string }

var auditResults = []AuditOption{{"", "Cualquiera"}, {"ok", "Correcto"}, {"denegado", "Denegado"}, {"error", "Con error"}}

func auditActionOptions() []AuditOption {
	out := make([]AuditOption, 0, len(auditLabels)+1)
	for k, v := range auditLabels {
		out = append(out, AuditOption{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return append([]AuditOption{{"", "Cualquiera"}}, out...)
}

func auditLabel(action string) string {
	if l := auditLabels[action]; l != "" {
		return l
	}
	return action
}

// auditFilterOf lee los filtros de la URL. Una fecha mal escrita se ignora y se avisa.
func auditFilterOf(r *http.Request, now time.Time) (accounts.AuditFilter, AuditForm, string) {
	q := r.URL.Query()
	form := AuditForm{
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

// query devuelve los filtros puestos como parámetros de URL, en orden fijo (sin la fecha inicial por defecto).
func (a AuditForm) query(defaultFrom string) url.Values {
	v := url.Values{}
	put := func(k, val string) {
		if val != "" {
			v.Set(k, val)
		}
	}
	put("q", a.Text)
	put("accion", a.Action)
	put("resultado", a.Result)
	put("actor", a.Actor)
	put("tipo", a.Kind)
	put("id", a.ID)
	if a.From != defaultFrom {
		put("desde", a.From)
	}
	put("hasta", a.To)
	return v
}

func (s *Server) orgAudit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ovm := s.orgBase(w, r, u, c, org, role, "auditoria", "Auditoría")
	vm := AuditVM{Page: ovm.Page, Org: &ovm, Base: "/orgs/" + org.Slug + "/auditoria"}
	s.auditPage(w, r, c, &org, vm)
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm := AuditVM{Page: s.pageFor(w, r, u, "Auditoría de la instalación", "admin", Crumb{Label: "Administración", Href: "/admin"}, Crumb{Label: "Auditoría"}), Base: "/admin/auditoria"}
	s.auditPage(w, r, c, nil, vm)
}

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request, c accounts.Caller, org *store.Organization, vm AuditVM) {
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
	qs := form.query(defFrom)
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
		vm.Rows = append(vm.Rows, AuditRow{At: a.At.Time, Actor: a.ActorHandle, Kind: a.ActorKind, Action: auditLabel(a.Action), Resource: auditResource(a.ResourceKind, a.ResourceID),
			Result: a.Result, IP: a.Ip, Detail: auditDetail(a.Detail), OrgSlug: a.OrgSlug,
			Href: auditHref(a.OrgSlug, a.Action, a.ResourceKind, a.ResourceID, a.Detail)})
	}
	s.render(w, r, http.StatusOK, auditPage(vm))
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
				items[i] = fmt.Sprint(it)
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
			label += fmt.Sprintf(": %v", v)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " · ")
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
		return fecha(t)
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
