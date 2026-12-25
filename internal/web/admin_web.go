package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/novedad"

	"github.com/jackc/pgx/v5"
	"jighub/internal/politica"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// Administración de la instalación (`/admin`): solo para el administrador de la instalación (adminOnly). Las lecturas y los
// cambios pasan por accounts.Service, que decide con Can y deja el evento de auditoría.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin", s.adminOnly(s.adminHome))
		g.HandleFunc("POST /admin/lecturas", s.adminOnly(s.fresh(s.adminPublicReads)))
		g.HandleFunc("POST /admin/claves/rotar", s.adminOnly(s.adminRotateKeys))
		g.HandleFunc("GET /admin/cuentas", s.adminOnly(s.adminAccounts))
		g.HandleFunc("POST /admin/cuentas/{handle}/desactivar", s.adminOnly(s.adminDisable(true)))
		g.HandleFunc("POST /admin/cuentas/{handle}/reactivar", s.adminOnly(s.adminDisable(false)))
		g.HandleFunc("POST /admin/cuentas/{handle}/administrador", s.adminOnly(s.adminSetAdmin))
		g.HandleFunc("POST /admin/cuentas/{handle}/correo", s.adminOnly(s.fresh(s.adminSetEmail)))
		g.HandleFunc("GET /admin/organizaciones", s.adminOnly(s.adminOrgs))
		g.HandleFunc("GET /admin/organizaciones/{org}", s.adminOnly(s.adminOrg))
	})
}

const adminCopiesShown = 50

func (s *Server) unclaimedCopies(ctx context.Context) (vm vadmin.AdminCopiesVM) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	copies, _, err := s.space.UnclaimedCopies(ctx)
	if err != nil {
		slog.WarnContext(ctx, "administración: no se pudo preguntar por las copias", "error", err)
		return vadmin.AdminCopiesVM{Error: true}
	}
	var total int64
	for i, c := range copies {
		total += c.Bytes
		if i >= adminCopiesShown {
			vm.More++
			continue
		}
		row := vadmin.AdminCopy{Project: c.Project, Size: quota.Size(c.Bytes), Until: "no caduca"}
		if c.ExpiresMs != nil {
			row.Until = "hasta el " + fechaLarga(time.UnixMilli(*c.ExpiresMs))
		}
		vm.Rows = append(vm.Rows, row)
	}
	vm.Total = quota.Size(total)
	return vm
}

func (s *Server) adminPage(w http.ResponseWriter, r *http.Request, u store.User, title, crumb string) vbase.Page {
	return s.pageFor(w, r, u, title+" · Administración", "admin", vbase.Crumb{Label: "Administración", Href: "/admin"}, vbase.Crumb{Label: crumb})
}

func (s *Server) adminFail(w http.ResponseWriter, r *http.Request, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindForbidden:
		s.notFound(w, r)
	case accounts.KindNotFound:
		s.notFound(w, r)
	case accounts.KindInvalid:
		s.fail(w, r, http.StatusBadRequest, "No entendimos esa petición", err.Error())
	default:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la administración", "Es un fallo nuestro; mira el registro del servidor.")
	}
}

func (s *Server) adminHome(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ov, err := s.accounts.AdminOverview(r.Context(), c)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	vm := vadmin.AdminHomeVM{Page: s.adminPage(w, r, u, "Panel", "Panel"), Ov: ov, Mode: string(s.cfg.Mode), Signup: adminSignup(s.signupPolicy(r.Context())), Version: Version, KeyMax: durationEs(tokens.KeyMaxAge)}
	vm.DBOK, vm.DBMs, vm.JigdOK, vm.JigdMs = s.pingBackends(r.Context())
	vm.Reads = s.adminReads(r.Context())
	vm.Install = installNotice(r, s.installSteps(r.Context(), u, ov.Projects, ov.Persons, vm.JigdOK))
	vm.OAuthReg = s.oauthRegistrationVM(r.Context())
	vm.Copies = s.unclaimedCopies(r.Context())
	if !ov.KeyCreated.IsZero() {
		age := time.Since(ov.KeyCreated)
		vm.HasKey, vm.KeyAge, vm.KeyOld = true, durationEs(age), age > tokens.KeyMaxAge
	}
	vm.Update = s.publishedVersion(r.Context())
	if s.vigia != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		vm.Health, vm.Channels = s.vigia.Mirar(ctx), s.vigia.Canales()
	}
	if v, err := s.q.GetInstanceSetting(r.Context(), unappliedKey); err == nil {
		_, vm.Unapplied, _ = strings.Cut(v, " ")
	}
	s.render(w, r, http.StatusOK, vadmin.AdminHomePage(vm))
}

func (s *Server) publishedVersion(ctx context.Context) vadmin.AdminUpdateVM {
	if s.cfg.UpdateCheckURL == "" {
		return vadmin.AdminUpdateVM{}
	}
	st, err := novedad.Read(ctx, s.pool)
	if err != nil {
		slog.Warn("admin: no se pudo leer la versión publicada", "error", err)
		return vadmin.AdminUpdateVM{On: true, Error: true}
	}
	vm := vadmin.AdminUpdateVM{On: true, Version: st.Version, Notes: st.Notes, Newer: novedad.Newer(Version, st.Version)}
	if !st.Checked.IsZero() {
		vm.Age = durationEs(time.Since(st.Checked))
	}
	return vm
}

// pingBackends mide la base y jigd con el mismo sondeo que /salud, con tope de 3 s.
func (s *Server) pingBackends(ctx context.Context) (dbOK bool, dbMs int64, jigdOK bool, jigdMs int64) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	t := time.Now()
	dbOK, dbMs = s.pool.Ping(ctx) == nil, time.Since(t).Milliseconds()
	t = time.Now()
	jigdOK, jigdMs = s.jd.Call(ctx, "ping", nil, nil) == nil, time.Since(t).Milliseconds()
	return
}

func durationEs(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days >= 2:
		return strconv.Itoa(days) + " días"
	case d >= time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h"
	}
	return "menos de una hora"
}

func (s *Server) adminRotateKeys(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.AdminRotateKeys(r.Context(), c, s.keys.Rotate)
	s.finish(w, r, "/admin", err, "Clave de firma nueva publicada: se firma con ella dentro de 10 minutos. La anterior sigue publicada 24 horas para que jigd valide lo que ya firmó.")
}

// adminReads lee cómo está el interruptor. Sin poder leerlo se muestra apagado y sin poder encenderlo.
func (s *Server) adminReads(ctx context.Context) (vm vadmin.AdminReadsVM) {
	v, err := s.q.GetInstanceSetting(ctx, politica.SettingPublicReads)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return vadmin.AdminReadsVM{Blocked: "No se pudo leer el ajuste. Recarga en unos segundos."}
	}
	vm.On = v == "true"
	switch limits, err := politica.Read(ctx, s.q); {
	case err != nil:
		vm.Blocked = "No se pudieron leer las reglas de la instalación. Recarga en unos segundos."
	case limits.PrivateMode:
		vm.Blocked = "La instalación está en modo privado: sin cuenta no se ve nada."
	case limits.MaxVisibility != politica.Public:
		vm.Blocked = "La instalación no permite proyectos públicos."
	}
	return vm
}

func (s *Server) adminPublicReads(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	on := r.PostFormValue("lecturas") == "encender"
	pending, err := s.accounts.SetPublicReads(r.Context(), c, on)
	msg := "Apagado: jig ya no deja leer sin cuenta."
	if on {
		msg = "Encendido. Falta aplicarlo en el servidor: ejecuta la orden «lecturas aplicar» de tu instalación."
	}
	if pending > 0 {
		msg = fmt.Sprintf("Guardado. jig no confirmó %d proyecto(s); se reintenta solo en unos segundos.", pending)
		if on {
			msg += " Falta además ejecutar en el servidor la orden «lecturas aplicar»."
		}
	}
	s.finish(w, r, "/admin", err, msg)
}

// ---- cuentas ----

func adminAccountQuery(q, kind, state string, recent bool, page int) string {
	v := url.Values{}
	if recent {
		v.Set("alta", "24h")
	}
	for k, val := range map[string]string{"q": q, "tipo": kind, "estado": state} {
		if val != "" {
			v.Set(k, val)
		}
	}
	if page > 0 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return "/admin/cuentas"
	}
	return "/admin/cuentas?" + v.Encode()
}

func (s *Server) adminAccounts(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	q := r.URL.Query()
	form := vadmin.AdminAccountsVM{Q: strings.TrimSpace(q.Get("q")), Kind: q.Get("tipo"), State: q.Get("estado"), Recent: q.Get("alta") == "24h"}
	page, _ := strconv.Atoi(q.Get("pagina"))
	if page < 0 {
		page = 0
	}
	kind := map[string]string{"persona": "person", "agente": "agent"}[form.Kind]
	if kind == "" {
		form.Kind = ""
	}
	switch form.State {
	case "activa", "desactivada", "administradora":
	default:
		form.State = ""
	}
	rows, more, err := s.accounts.AdminAccounts(r.Context(), c, accounts.AccountFilter{Text: form.Q, Kind: kind, State: form.State, Recent: form.Recent}, page)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	vm := form
	vm.Page = s.adminPage(w, r, u, "Cuentas", "Cuentas")
	vm.Active = form.Q != "" || form.Kind != "" || form.State != "" || form.Recent
	vm.Return = adminAccountQuery(form.Q, form.Kind, form.State, form.Recent, page)
	if page > 0 {
		vm.Prev = adminAccountQuery(form.Q, form.Kind, form.State, form.Recent, page-1)
	}
	if more {
		vm.Next = adminAccountQuery(form.Q, form.Kind, form.State, form.Recent, page+1)
	}
	vm.MailOn = s.vivo.Mail
	for _, a := range rows {
		vm.Rows = append(vm.Rows, vadmin.AdminAccountRow{Handle: a.Handle, Name: a.DisplayName, Kind: a.Kind, Disabled: a.DisabledAt.Valid, Admin: a.IsInstanceAdmin,
			Self: a.ID == u.ID, Orgs: int(a.Orgs), Sessions: int(a.Sessions), Tokens: int(a.Tokens), Created: a.CreatedAt.Time})
	}
	s.render(w, r, http.StatusOK, vadmin.AdminAccountsPage(vm))
}

// adminBackTo valida a dónde vuelve un formulario: solo la lista de cuentas.
func adminBackTo(r *http.Request) string {
	b := r.PostFormValue("volver")
	if b == "/admin/cuentas" || strings.HasPrefix(b, "/admin/cuentas?") {
		return b
	}
	return "/admin/cuentas"
}

func (s *Server) adminDisable(disabled bool) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if !s.formOrFail(w, r) {
			return
		}
		t, err := s.accounts.AdminSetDisabled(r.Context(), c, r.PathValue("handle"), disabled)
		msg := "Cuenta @" + t.Handle + " reactivada. Sus tokens revocados siguen revocados: tendrá que crear otros."
		if disabled {
			msg = "Cuenta @" + t.Handle + " desactivada: se cerraron sus sesiones y se revocaron sus tokens."
		}
		s.finish(w, r, adminBackTo(r), err, msg)
	}
}

func (s *Server) adminSetAdmin(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	grant := r.PostFormValue("cargo") == "dar"
	if grant && !s.requireConfirmed(w, r, u) {
		return
	}
	t, err := s.accounts.AdminSetInstanceAdmin(r.Context(), c, r.PathValue("handle"), grant)
	msg := "@" + t.Handle + " ya no administra la instalación."
	if grant {
		msg = "@" + t.Handle + " ahora administra la instalación."
	}
	s.finish(w, r, adminBackTo(r), err, msg)
}

// adminSetEmail cambia la dirección de avisos de una persona (la salida cuando no hay correo saliente para confirmarla).
func (s *Server) adminSetEmail(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	email := formVal(r, "correo")
	t, changed, err := s.accounts.AdminSetNoticeEmail(r.Context(), c, r.PathValue("handle"), email)
	msg := "Esa ya era la dirección de avisos de @" + t.Handle + "."
	switch {
	case !changed:
	case email == "":
		msg = "Quitaste la dirección de avisos de @" + t.Handle + ". La anterior y la de su cuenta reciben un aviso."
	default:
		msg = "Dirección de avisos de @" + t.Handle + " cambiada. La anterior, la nueva y la de su cuenta reciben un aviso."
	}
	if err == nil && changed && !s.vivo.Mail {
		msg += " Sin correo saliente, los avisos quedan en «Para mirar» y en la cola."
	}
	s.finish(w, r, adminBackTo(r), err, msg)
}

// ---- organizaciones ----

func (s *Server) adminOrgs(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := s.accounts.AdminOrgs(r.Context(), c, q)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	ownerless := r.URL.Query().Get("sin-dueno") != ""
	if ownerless {
		rows = slices.DeleteFunc(rows, func(o store.AdminListOrgsRow) bool { return o.Owners != "" })
	}
	s.render(w, r, http.StatusOK, vadmin.AdminOrgsPage(vadmin.AdminOrgsVM{Page: s.adminPage(w, r, u, "Organizaciones", "Organizaciones"), Rows: rows, Q: q, Ownerless: ownerless}))
}

func (s *Server) adminOrg(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, members, err := s.accounts.AdminOrg(r.Context(), c, r.PathValue("org"))
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	pg := s.pageFor(w, r, u, org.Name+" · Administración", "admin", vbase.Crumb{Label: "Administración", Href: "/admin"}, vbase.Crumb{Label: "Organizaciones", Href: "/admin/organizaciones"}, vbase.Crumb{Label: org.Name})
	vm := vadmin.AdminOrgVM{Page: pg, Org: org, Members: members}
	if vm.Networks, err = accounts.NetworksOfOrg(r.Context(), s.q, org); err != nil {
		s.adminFail(w, r, err)
		return
	}
	vm.Space = s.adminOrgSpace(r.Context(), org.ID)
	if s.billing.Enabled() {
		sum, plans, err := s.billing.AdminPlan(r.Context(), c, org)
		if err != nil {
			s.adminFail(w, r, err)
			return
		}
		vm.Plan, vm.InUse = sum.Plan.Key, sum.Plan.Name
		for _, p := range plans {
			vm.Plans = append(vm.Plans, vbase.AuditOption{Value: p.Key, Label: p.Name})
		}
	}
	s.render(w, r, http.StatusOK, vadmin.AdminOrgPage(vm))
}

// adminSignup explica JIGHUB_SIGNUP como .env.example y docs/CUENTAS-Y-PERMISOS.md. Un valor desconocido cuenta como cerrado.
func adminSignup(policy string) string {
	switch policy {
	case auth.SignupInvite:
		return "invite: solo se crean cuentas con invitación. La de la administración crea la cuenta sin más; la de otra persona pide antes demostrar el correo."
	case auth.SignupOpen:
		return "open: cualquiera crea su cuenta con su correo, GitHub o Google. Las invitaciones, como en invite."
	}
	return "closed: solo la administración de la instalación crea cuentas. El enlace de otra persona solo sirve a quien ya tiene una."
}
