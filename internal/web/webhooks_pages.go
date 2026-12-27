package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/webhooks"
)

// Pantallas de webhooks: Ajustes de proyecto → Webhooks (project.settings) y Organización → Webhooks (org.settings, solo dueños).
// Las dos comparten lógica y vistas; solo cambia el alcance y las migas. El secreto de firma se muestra una sola vez.

func init() {
	vbase.AuditText(audit.OrgWebhookNotice, textos.CuentasTokensAuditWebhookOrg)
	vbase.AuditText(audit.OrgWebhookReview, textos.CuentasTokensAuditRevisar)
	vbase.AuditText(audit.WebhookRedelivered, textos.CuentasTokensAuditReenvio)
}

// hookCtx es lo que comparten los manejadores: quién pide, dónde y con qué alcance.
type hookCtx struct {
	w     http.ResponseWriter
	r     *http.Request
	u     store.User
	c     accounts.Caller
	scope webhooks.Scope
	base  string             // /org/proy/ajustes/webhooks o /orgs/org/webhooks
	Org   store.Organization `json:"-"`
	proj  *store.Project
	ref   *vbase.ProjectRef
	vm    vcuentas.WebhooksVM
}

func (h *hookCtx) mine(hk webhooks.Hook) bool {
	if h.proj != nil {
		return hk.ProjectID != nil && *hk.ProjectID == h.proj.ID
	}
	return hk.ProjectID == nil && hk.OrgID == h.Org.ID
}

func (s *Server) projHook(f func(*hookCtx)) http.HandlerFunc {
	return s.project(func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		ps, c, ok := s.settingsBase(w, r, ref, u, "webhooks", "Webhooks")
		if !ok {
			return
		}
		p := ref.Project
		hc := &hookCtx{w: w, r: r, u: *u, c: c, Org: ref.Org, proj: &p, ref: &ref, base: ref.Base() + "/ajustes/webhooks",
			scope: webhooks.Scope{OrgID: ref.Org.ID, ProjectID: &p.ID}}
		hc.vm = vcuentas.WebhooksVM{Page: ps.Page, PS: ps, Base: hc.base, Private: s.privateHooks(), Types: webhooks.Types, Max: webhooks.MaxPerScope}
		f(hc)
	})
}

func (s *Server) orgHook(f func(*hookCtx)) http.HandlerFunc {
	return s.acct(func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		org, role, ok := s.loadOrg(w, r, c)
		if !ok {
			return
		}
		if !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
			s.fail(w, r, http.StatusForbidden, textos.CuentasTokensHooksDuenos.T(r.Context()), textos.CuentasTokensHooksDuenosQue.T(r.Context()))
			return
		}
		ov := s.orgBase(w, r, u, c, org, role, "webhooks", "Webhooks")
		hc := &hookCtx{w: w, r: r, u: u, c: c, Org: org, base: "/orgs/" + org.Slug + "/webhooks", scope: webhooks.Scope{OrgID: org.ID}}
		hc.vm = vcuentas.WebhooksVM{Page: ov.Page, Org: true, OV: ov, Base: hc.base, Private: s.privateHooks(), Types: webhooks.Types, Max: webhooks.MaxPerScope}
		f(hc)
	})
}

// hookRefusal es el *accounts.Error de un «no» de internal/webhooks, que la web enseña en el idioma de quien mira.
type hookRefusal struct {
	refusal *accounts.Error
	cause   error
}

func (e *hookRefusal) Error() string                      { return e.refusal.Error() }
func (e *hookRefusal) Unwrap() error                      { return e.refusal }
func (e *hookRefusal) Mensaje(ctx context.Context) string { return auth.Mensaje(ctx, e.cause) }

func hookErr(err error) error {
	refuse := func(kind accounts.Kind) error {
		return &hookRefusal{&accounts.Error{Kind: kind, Msg: err.Error()}, err}
	}
	var ue *webhooks.UnknownEventError
	var te *webhooks.TemplateError
	switch {
	case errors.As(err, &te), errors.Is(err, webhooks.ErrTemplateFormat), errors.As(err, &ue), errors.Is(err, webhooks.ErrName), errors.Is(err, webhooks.ErrURL), errors.Is(err, webhooks.ErrFormat), errors.Is(err, webhooks.ErrEvents), errors.Is(err, webhooks.ErrLabels), errors.Is(err, webhooks.ErrPaths), errors.Is(err, webhooks.ErrTrunks),
		errors.Is(err, webhooks.ErrTelegramToken), errors.Is(err, webhooks.ErrTelegramChat), errors.Is(err, webhooks.ErrTelegramURL), errors.Is(err, webhooks.ErrURLIsTelegram):
		return refuse(accounts.KindInvalid)
	case errors.Is(err, webhooks.ErrDailyScope), errors.Is(err, webhooks.ErrDailyHour), errors.Is(err, webhooks.ErrDailyZone):
		return refuse(accounts.KindInvalid)
	case errors.Is(err, webhooks.ErrDailyDenied):
		return refuse(accounts.KindForbidden)
	case errors.Is(err, webhooks.ErrLimit), errors.Is(err, webhooks.ErrOff):
		return refuse(accounts.KindConflict)
	case errors.Is(err, webhooks.ErrNotFound):
		return refuse(accounts.KindNotFound)
	case errors.Is(err, webhooks.ErrTooMany), errors.Is(err, webhooks.ErrQueueFull):
		return &hookRefusal{&accounts.Error{Kind: accounts.KindRate, Msg: err.Error(), Retry: time.Minute}, err} // finish: 429 con Retry-After
	}
	return err
}

func (s *Server) hookRow(ctx context.Context, h webhooks.Hook, base string) vcuentas.HookRow {
	row := vcuentas.HookRow{Hook: h, Href: base + "/" + h.ID.String()}
	if slices.Contains(h.Events, webhooks.Wildcard) {
		row.EventText = textos.CuentasTokensTodosEventos.T(ctx)
		for _, e := range h.Events {
			if webhooks.Explicit(e) {
				row.EventText = textos.CuentasTokensYAdemas.T(ctx, row.EventText, strings.ToLower(webhooks.TypeLabel(e)))
			}
		}
	} else {
		var names []string
		for _, e := range h.Events {
			names = append(names, webhooks.TypeName(ctx, e))
		}
		row.EventText = strings.Join(names, ", ")
	}
	if len(h.Labels) > 0 {
		row.EventText += textos.CuentasTokensSoloEtiqueta.T(ctx, textos.NombresEtiquetas(ctx, h.Labels))
	}
	if len(h.Paths) > 0 {
		row.EventText += textos.CuentasTokensSoloRutas.T(ctx, strings.Join(h.Paths, ", "))
	}
	if len(h.Trunks) > 0 {
		row.EventText += textos.CuentasTokensSoloTroncos.T(ctx, strings.Join(h.Trunks, ", "))
	}
	return row
}

// hookFromPath resuelve {id} y comprueba que el webhook es de este alcance (si no, 404: no se revela el de otro).
func (s *Server) hookFromPath(h *hookCtx) (webhooks.Hook, bool) {
	id, err := uuid.Parse(h.r.PathValue("id"))
	if err == nil {
		var hk webhooks.Hook
		if hk, err = s.hooks.Get(h.r.Context(), id); err == nil && h.mine(hk) {
			return hk, true
		}
	}
	s.notFound(h.w, h.r)
	return webhooks.Hook{}, false
}

func (s *Server) auditHook(h *hookCtx, action, id string) {
	oid := h.Org.ID
	detail := map[string]any{}
	if h.proj != nil {
		detail["proyecto"] = h.proj.Slug
	}
	s.audit.Log(h.r.Context(), audit.Event{OrgID: &oid, Action: action, ResourceKind: "webhook", ResourceID: id, IP: h.c.IP, Detail: detail}.By(h.c.Actor))
}

// ---- lista ----

func (s *Server) hookList(h *hookCtx) {
	list, err := s.hooks.List(h.r.Context(), h.scope)
	if err != nil {
		s.fail(h.w, h.r, http.StatusInternalServerError, textos.CuentasTokensNoLeimosHooks.T(h.r.Context()), err.Error())
		return
	}
	for _, x := range list {
		h.vm.Hooks = append(h.vm.Hooks, s.hookRow(h.r.Context(), x, h.base))
	}
	s.render(h.w, h.r, http.StatusOK, vcuentas.HookListPage(h.vm))
}

// formEvents lee qué recibe el webhook: «excepciones» (lo que pide atención humana), «todos» o los marcados a mano, más los
// que se marcan aparte (webhooks.Explicit), con cualquiera de las tres.
func formEvents(r *http.Request) []string {
	var events []string
	switch r.PostFormValue("alcance") {
	case "todos":
		events = []string{webhooks.Wildcard}
	case "elegir":
		events = slices.Clone(r.PostForm["evento"])
	default:
		events = webhooks.ExceptionTypes()
	}
	return append(events, r.PostForm["aparte"]...)
}

// formLabels lee el campo «Etiquetas» (nombres separados por comas; una etiqueta no puede llevar comas).
func formLabels(r *http.Request) []string { return strings.Split(formVal(r, "etiquetas"), ",") }

// formPaths lee el campo «Rutas», separadas por comas.
func formPaths(r *http.Request) []string { return strings.Split(formVal(r, "rutas"), ",") }

// formTrunks lee el campo «Troncos», separados por comas.
func formTrunks(r *http.Request) []string { return strings.Split(formVal(r, "troncos"), ",") }

func prettyJSON(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return string(raw)
	}
	return string(b)
}

func (s *Server) hookCreate(h *hookCtx) {
	if !s.formOrFail(h.w, h.r) {
		return
	}
	format := formVal(h.r, "formato")
	events := formEvents(h.r)
	uid := h.u.ID
	hk, secret, err := s.hooks.Create(h.r.Context(), h.scope, &uid, webhooks.Input{Name: formVal(h.r, "nombre"), URL: formVal(h.r, "url"), Format: format, Events: events, Labels: formLabels(h.r), Paths: formPaths(h.r), Trunks: formTrunks(h.r),
		Chat: formVal(h.r, "chat"), Token: formVal(h.r, "token"), Template: formVal(h.r, "plantilla")})
	if err != nil {
		s.finish(h.w, h.r, h.base, hookErr(err), "")
		return
	}
	s.auditHook(h, audit.WebhookCreated, hk.ID.String())
	// El secreto solo se muestra aquí: la respuesta no se guarda en ninguna caché.
	h.vm.Hook = ptr(s.hookRow(h.r.Context(), hk, h.base))
	h.vm.Secret = secret
	h.w.Header().Set("Cache-Control", "no-store")
	s.hookDetailRender(h)
}

func ptr[T any](v T) *T { return &v }

// hookPreviewTemplate rellena la plantilla del formulario con un evento de muestra; no guarda ni envía nada.
func (s *Server) hookPreviewTemplate(h *hookCtx) {
	if !s.formOrFail(h.w, h.r) {
		return
	}
	body, err := s.hooks.Preview(formVal(h.r, "plantilla"), formVal(h.r, "muestra"))
	problem := ""
	if err != nil {
		problem = auth.Mensaje(h.r.Context(), err) // errores de validación: texto fijo y nombres de la propia plantilla
	}
	s.render(h.w, h.r, http.StatusOK, vcuentas.HookPreview(string(body), problem))
}

// ---- detalle ----

func (s *Server) hookDetail(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	h.vm.Hook = ptr(s.hookRow(h.r.Context(), hk, h.base))
	s.hookDetailRender(h)
}

// hookDailyDefaultHour es la hora que propone el formulario del parte diario.
const hookDailyDefaultHour = 9

func (s *Server) hookDetailRender(h *hookCtx) {
	if d := h.vm.Hook.Daily; d != nil {
		h.vm.DailyHour, h.vm.DailyZone = d.Hour, d.Zone
	} else if h.proj != nil {
		// La zona, la que la persona puso para su correo; si no se puede leer, UTC.
		_, sched, err := notify.DaySettings(h.r.Context(), s.q, h.u.ID)
		if err != nil {
			slog.WarnContext(h.r.Context(), "webhooks: zona del parte diario", "error", err)
		}
		h.vm.DailyHour, h.vm.DailyZone = hookDailyDefaultHour, cmp.Or(sched.Zone, "UTC")
	}
	var cur webhooks.Cursor
	if c := h.r.URL.Query().Get("despues"); c != "" {
		if at, id, ok := parseHookCursor(c); ok {
			cur = webhooks.Cursor{At: at, ID: id}
		}
	}
	days, err := s.hooks.HistoryDays(h.r.Context())
	if err != nil {
		slog.WarnContext(h.r.Context(), "webhooks: plazo del historial", "error", err)
		days = 0
	}
	h.vm.HistoryDays = days
	rows, next, err := s.hooks.Deliveries(h.r.Context(), h.vm.Hook.ID, cur, 20)
	if err != nil {
		s.fail(h.w, h.r, http.StatusInternalServerError, textos.CuentasTokensNoLeimosHist.T(h.r.Context()), err.Error())
		return
	}
	for _, d := range rows {
		dr := vcuentas.DeliveryRow{Delivery: d, EventLabel: webhooks.TypeName(h.r.Context(), d.EventType), Pretty: prettyJSON(d.Payload)}
		h.vm.Rows = append(h.vm.Rows, dr)
	}
	if next != nil {
		h.vm.Next = h.vm.Base + "/" + h.vm.Hook.ID.String() + "?despues=" + url.QueryEscape(next.At.UTC().Format(time.RFC3339Nano)+"|"+next.ID.String())
	}
	s.render(h.w, h.r, http.StatusOK, vcuentas.HookDetailPage(h.vm))
}

func parseHookCursor(c string) (time.Time, uuid.UUID, bool) {
	at, id, ok := strings.Cut(c, "|")
	if !ok {
		return time.Time{}, uuid.Nil, false
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	u, err2 := uuid.Parse(id)
	return t, u, err == nil && err2 == nil
}

// ---- acciones ----

func (s *Server) hookUpdate(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok || !s.formOrFail(h.w, h.r) {
		return
	}
	events := formEvents(h.r)
	_, err := s.hooks.Update(h.r.Context(), hk.ID, webhooks.Input{Name: formVal(h.r, "nombre"), URL: formVal(h.r, "url"), Format: formVal(h.r, "formato"), Events: events, Labels: formLabels(h.r), Paths: formPaths(h.r), Trunks: formTrunks(h.r),
		Chat: formVal(h.r, "chat"), Token: formVal(h.r, "token"), Template: formVal(h.r, "plantilla")})
	if err == nil {
		s.auditHook(h, audit.WebhookUpdated, hk.ID.String())
	}
	s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), textos.CuentasTokensGuardados.T(h.r.Context()))
}

func (s *Server) hookToggle(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok || !s.formOrFail(h.w, h.r) {
		return
	}
	on := formVal(h.r, "activo") == "si"
	_, err := s.hooks.SetActive(h.r.Context(), hk.ID, on)
	if err == nil {
		s.auditHook(h, audit.WebhookUpdated, hk.ID.String())
	}
	msg := textos.CuentasTokensApagado.T(h.r.Context())
	if on {
		msg = textos.CuentasTokensEncendido.T(h.r.Context())
	}
	s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), msg)
}

// hookDaily enciende o apaga el parte diario al chat. Queda a nombre de quien lo guarda.
func (s *Server) hookDaily(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok || !s.formOrFail(h.w, h.r) {
		return
	}
	var d *webhooks.Daily
	msg := textos.CuentasTokensParteApagado.T(h.r.Context())
	if formVal(h.r, "parte") == "si" {
		hour, err := strconv.Atoi(formVal(h.r, "hora"))
		if err != nil {
			hour = -1
		}
		d = &webhooks.Daily{Hour: hour, Zone: formVal(h.r, "zona")}
		msg = textos.CuentasTokensParteEncendido.T(h.r.Context())
	}
	_, err := s.hooks.SetDaily(h.r.Context(), hk.ID, h.u.ID, d)
	if err == nil {
		s.auditHook(h, audit.WebhookUpdated, hk.ID.String())
	}
	s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), msg)
}

func (s *Server) hookRotate(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	secret, err := s.hooks.RotateSecret(h.r.Context(), hk.ID)
	if err != nil {
		s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), "")
		return
	}
	s.auditHook(h, audit.WebhookSecret, hk.ID.String())
	cur, _ := s.hooks.Get(h.r.Context(), hk.ID)
	h.vm.Hook = ptr(s.hookRow(h.r.Context(), cur, h.base))
	h.vm.Secret = secret
	h.w.Header().Set("Cache-Control", "no-store")
	s.hookDetailRender(h)
}

func (s *Server) hookPing(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	d, err := s.hooks.SendPing(h.r.Context(), hk.ID, h.Org, h.proj, h.u.Handle)
	if err != nil {
		s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), "")
		return
	}
	s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), nil, textos.CuentasTokensPruebaEnviada.T(h.r.Context(), d.ID.String()[:8]))
}

func (s *Server) hookDelete(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	err := s.hooks.Delete(h.r.Context(), hk.ID)
	if err == nil {
		s.auditHook(h, audit.WebhookDeleted, hk.ID.String())
	}
	s.finish(h.w, h.r, h.base, hookErr(err), textos.CuentasTokensBorrado.T(h.r.Context()))
}

func (s *Server) hookRedeliver(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	did, err := uuid.Parse(h.r.PathValue("entrega"))
	if err == nil {
		var d webhooks.Delivery
		if d, err = s.hooks.GetDelivery(h.r.Context(), did); err == nil && d.WebhookID == hk.ID {
			_, err = s.hooks.Redeliver(h.r.Context(), did)
			s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), textos.CuentasTokensReenviada.T(h.r.Context()))
			return
		}
	}
	s.notFound(h.w, h.r)
}

// hookRedeliverFailed vuelve a mandar las que no llegaron en las últimas 24 horas, como la API sin `since`.
func (s *Server) hookRedeliverFailed(h *hookCtx) {
	hk, ok := s.hookFromPath(h)
	if !ok {
		return
	}
	ctx := h.r.Context()
	batch, err := s.hooks.RedeliverFailed(ctx, hk.ID, time.Now().Add(-24*time.Hour), false)
	msg := textos.WebhookWebReenviadas.T(ctx, len(batch.Sent))
	switch {
	case len(batch.Sent) == 0:
		msg = textos.WebhookWebSinFallidas.T(ctx)
	case batch.Remaining > 0 || batch.More:
		msg = textos.WebhookWebQuedan.T(ctx, len(batch.Sent), batch.Remaining)
	}
	s.finish(h.w, h.r, h.base+"/"+hk.ID.String(), hookErr(err), msg)
}

func (s *Server) routesWebhooksProject(p *http.ServeMux) {
	b := "/{org}/{proj}/ajustes/webhooks"
	p.HandleFunc("GET "+b, s.projHook(s.hookList))
	p.HandleFunc("POST "+b, s.projHook(s.hookCreate))
	p.HandleFunc("POST "+b+"/vista-previa", s.projHook(s.hookPreviewTemplate))
	p.HandleFunc("GET "+b+"/{id}", s.projHook(s.hookDetail))
	p.HandleFunc("POST "+b+"/{id}", s.projHook(s.hookUpdate))
	p.HandleFunc("POST "+b+"/{id}/activo", s.projHook(s.hookToggle))
	p.HandleFunc("POST "+b+"/{id}/parte", s.projHook(s.hookDaily))
	p.HandleFunc("POST "+b+"/{id}/secreto", s.projHook(s.hookRotate))
	p.HandleFunc("POST "+b+"/{id}/prueba", s.projHook(s.hookPing))
	p.HandleFunc("POST "+b+"/{id}/borrar", s.projHook(s.hookDelete))
	p.HandleFunc("POST "+b+"/{id}/entregas/{entrega}/reenviar", s.projHook(s.hookRedeliver))
	p.HandleFunc("POST "+b+"/{id}/reenviar-fallidas", s.projHook(s.hookRedeliverFailed))
}

func (s *Server) routesWebhooksOrg(g *http.ServeMux) {
	b := "/orgs/{org}/webhooks"
	g.HandleFunc("GET "+b, s.orgHook(s.hookList))
	g.HandleFunc("POST "+b, s.orgHook(s.hookCreate))
	g.HandleFunc("POST "+b+"/vista-previa", s.orgHook(s.hookPreviewTemplate))
	g.HandleFunc("GET "+b+"/{id}", s.orgHook(s.hookDetail))
	g.HandleFunc("POST "+b+"/{id}", s.orgHook(s.hookUpdate))
	g.HandleFunc("POST "+b+"/{id}/activo", s.orgHook(s.hookToggle))
	g.HandleFunc("POST "+b+"/{id}/secreto", s.orgHook(s.hookRotate))
	g.HandleFunc("POST "+b+"/{id}/prueba", s.orgHook(s.hookPing))
	g.HandleFunc("POST "+b+"/{id}/borrar", s.orgHook(s.hookDelete))
	g.HandleFunc("POST "+b+"/{id}/entregas/{entrega}/reenviar", s.orgHook(s.hookRedeliver))
	g.HandleFunc("POST "+b+"/{id}/reenviar-fallidas", s.orgHook(s.hookRedeliverFailed))
}
