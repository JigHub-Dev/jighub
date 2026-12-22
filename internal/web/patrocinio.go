package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/sponsors"
	"jighub/internal/store"
)

// Patrocinio, solo modelo e interfaz (internal/sponsors): una persona o una organización activa su página y otras personas
// registran compromisos. El proveedor de pagos es el de pruebas y no mueve dinero: todo se rotula «simulado». Un agente no
// patrocina ni recibe patrocinio; su página de patrocinio lleva a la de su responsable.

const sponsorFormRows = sponsors.MaxTiers

func (s *Server) registerPatrocinio(g *http.ServeMux) {
	g.HandleFunc("GET /u/{handle}/patrocinar", s.sponsorUserPage)
	g.HandleFunc("POST /u/{handle}/patrocinar", s.needUser(s.sponsorUserPost))
	g.HandleFunc("GET /orgs/{org}/patrocinar", s.sponsorOrgPage)
	g.HandleFunc("POST /orgs/{org}/patrocinar", s.needUser(s.sponsorOrgPost))
	g.HandleFunc("GET /ajustes/patrocinio", s.acct(s.sponsorSettings))
	g.HandleFunc("POST /ajustes/patrocinio", s.acct(s.sponsorSettingsSave))
	g.HandleFunc("POST /ajustes/patrocinio/{id}/cancelar", s.needUser(s.sponsorCancel))
	g.HandleFunc("GET /orgs/{org}/patrocinio", s.acct(s.sponsorOrgSettings))
	g.HandleFunc("POST /orgs/{org}/patrocinio", s.acct(s.sponsorOrgSettingsSave))
}

// spErr deja pasar el mensaje de un error de patrocinio; el resto se queda como fallo nuestro.
func spErr(err error) error {
	if err != nil && sponsors.IsUser(err) {
		return errString(err.Error())
	}
	return err
}

// ---------- vistas ----------

// TierVM es un nivel de una página de patrocinio.
type TierVM struct {
	ID          string
	Name        string
	Description string
	Amount      string // «5,00 EUR»
	Input       string // «5,00»
}

// SupporterVM es quien aparece en la lista pública.
type SupporterVM struct {
	Handle string
	Name   string
	Tier   string
	Since  time.Time
}

// SponsorListVM es la lista pública de patrocinadores de una página.
type SponsorListVM struct {
	Named     []SupporterVM
	Anonymous int
	Total     int
}

func sponsorListVM(l sponsors.PublicList) SponsorListVM {
	v := SponsorListVM{Anonymous: l.Anonymous, Total: l.Total()}
	for _, n := range l.Named {
		v.Named = append(v.Named, SupporterVM{Handle: n.Handle, Name: n.Name, Tier: n.Tier, Since: n.Since})
	}
	return v
}

// SponsorBoxVM es lo que un perfil o una portada muestra del patrocinio: el botón y, en perfiles, la lista pública.
type SponsorBoxVM struct {
	Href  string
	Label string
	List  SponsorListVM
}

// sponsorTargetHref es la página pública de patrocinio de una persona u organización (sin comprobar si está activa).
func sponsorUserHref(handle string) string { return "/u/" + handle + "/patrocinar" }
func sponsorOrgHref(slug string) string    { return "/orgs/" + slug + "/patrocinar" }

// activeProfile lee la página de patrocinio de un destino y dice si existe y está activa.
func (s *Server) activeProfile(ctx context.Context, t sponsors.Target) (sponsors.Profile, bool) {
	p, ok, err := s.sp.ProfileOf(ctx, t)
	return p, err == nil && ok && p.Active
}

// sponsorBoxFor arma el botón «Patrocinar» y la lista pública de un perfil. Un agente no recibe: apunta a quien responde por él.
// Devuelve nil si no hay página activa a la que llevar.
func (s *Server) sponsorBoxFor(ctx context.Context, who store.User) *SponsorBoxVM {
	target, href, label := sponsors.Target{User: &who}, sponsorUserHref(who.Handle), "Patrocinar"
	if who.Kind == "agent" {
		label = "Patrocinar a quien responde por este agente"
		switch {
		case who.ResponsibleUserID != nil:
			u, err := s.q.GetUser(ctx, *who.ResponsibleUserID)
			if err != nil || u.ProfileHidden {
				return nil
			}
			target, href = sponsors.Target{User: &u}, sponsorUserHref(u.Handle)
		case who.ResponsibleOrgID != nil:
			o, err := s.q.GetOrg(ctx, *who.ResponsibleOrgID)
			if err != nil {
				return nil
			}
			target, href = sponsors.Target{Org: &o}, sponsorOrgHref(o.Slug)
		default:
			return nil
		}
	}
	p, ok := s.activeProfile(ctx, target)
	if !ok {
		return nil
	}
	box := &SponsorBoxVM{Href: href, Label: label}
	if who.Kind != "agent" {
		if l, err := s.sp.Public(ctx, p.ID); err == nil {
			box.List = sponsorListVM(l)
		}
	}
	return box
}

// sponsorBoxForOrg es lo mismo para el perfil de una organización.
func (s *Server) sponsorBoxForOrg(ctx context.Context, org store.Organization) *SponsorBoxVM {
	p, ok := s.activeProfile(ctx, sponsors.Target{Org: &org})
	if !ok {
		return nil
	}
	box := &SponsorBoxVM{Href: sponsorOrgHref(org.Slug), Label: "Patrocinar"}
	if l, err := s.sp.Public(ctx, p.ID); err == nil {
		box.List = sponsorListVM(l)
	}
	return box
}

// sponsorHrefForProject es el enlace de «Patrocinar» en la portada de un proyecto: la página de su organización, si está activa.
func (s *Server) sponsorHrefForProject(ctx context.Context, org store.Organization) string {
	if _, ok := s.activeProfile(ctx, sponsors.Target{Org: &org}); ok {
		return sponsorOrgHref(org.Slug)
	}
	return ""
}

// ---------- página pública: /u/{handle}/patrocinar y /orgs/{org}/patrocinar ----------

// MineVM es el compromiso vigente de quien mira con esta página.
type MineVM struct {
	ID       string
	Tier     string
	Amount   string
	Period   string
	Privacy  string
	Since    time.Time
	Provider string
}

// SponsorPageVM es la página pública de patrocinio.
type SponsorPageVM struct {
	Page
	Name        string
	Handle      string // «@ana» o la organización
	ProfileHref string
	Action      string
	Headline    string
	Body        string
	Currency    string
	Tiers       []TierVM
	List        SponsorListVM
	LoggedIn    bool
	CanSponsor  bool
	Why         string // por qué no puede, si no puede
	Mine        *MineVM
	ManageHref  string // enlace a gestionar la propia página
}

func periodLabel(p string) string {
	switch p {
	case sponsors.PeriodMonthly:
		return "cada mes"
	case sponsors.PeriodYearly:
		return "cada año"
	}
	return "una sola vez"
}

func privacyLabel(p string) string {
	if p == sponsors.Anonymous {
		return "anónimo"
	}
	return "público"
}

func tierVMs(p sponsors.Profile) []TierVM {
	out := make([]TierVM, len(p.Tiers))
	for i, t := range p.Tiers {
		out[i] = TierVM{ID: t.ID.String(), Name: t.Name, Description: t.Description, Amount: sponsors.FormatAmount(t.AmountMinor, p.Currency), Input: sponsors.InputAmount(t.AmountMinor, p.Currency)}
	}
	return out
}

func (s *Server) sponsorUserPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, up, who) {
		s.notFound(w, r)
		return
	}
	if who.Kind == "agent" { // lo recibe su responsable
		switch {
		case who.ResponsibleUserID != nil:
			if u, err := s.q.GetUser(ctx, *who.ResponsibleUserID); err == nil && !u.ProfileHidden {
				http.Redirect(w, r, sponsorUserHref(u.Handle), http.StatusSeeOther)
				return
			}
		case who.ResponsibleOrgID != nil:
			if o, err := s.q.GetOrg(ctx, *who.ResponsibleOrgID); err == nil {
				http.Redirect(w, r, sponsorOrgHref(o.Slug), http.StatusSeeOther)
				return
			}
		}
		s.notFound(w, r)
		return
	}
	s.sponsorPage(w, r, up, sponsors.Target{User: &who}, "@"+who.Handle, "/u/"+who.Handle, sponsorUserHref(who.Handle))
}

func (s *Server) sponsorOrgPage(w http.ResponseWriter, r *http.Request) {
	viewer, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &viewer
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.sponsorPage(w, r, up, sponsors.Target{Org: &org}, org.Name, "/"+org.Slug, sponsorOrgHref(org.Slug))
}

func (s *Server) sponsorPage(w http.ResponseWriter, r *http.Request, up *store.User, t sponsors.Target, handle, profileHref, action string) {
	ctx := r.Context()
	p, ok, err := s.sp.ProfileOf(ctx, t)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la página de patrocinio", err.Error())
		return
	}
	manage := t.User != nil && up != nil && up.ID == t.User.ID
	if t.Org != nil {
		if !s.orgShown(ctx, *t.Org, up) { // una organización privada no publica nada
			s.notFound(w, r)
			return
		}
		manage = up != nil && s.authz.Can(ctx, authz.ActorOf(*up), authz.OrgSettings, authz.OrgRes(t.Org.ID))
	}
	if !ok || !p.Active {
		if !manage { // una página que no está activa no existe para el resto
			s.notFound(w, r)
			return
		}
	}
	vm := SponsorPageVM{Name: t.Label(), Handle: handle, ProfileHref: profileHref, Action: action, Headline: p.Headline, Body: p.Body, Currency: p.Currency,
		Tiers: tierVMs(p), LoggedIn: up != nil}
	vm.Page = s.liteUser(w, r, up, "", "Patrocinar a "+t.Label(), Crumb{Label: t.Label(), Href: profileHref}, Crumb{Label: "Patrocinar"})
	if t.Org != nil {
		vm.ManageHref = "/orgs/" + t.Org.Slug + "/patrocinio"
	} else {
		vm.ManageHref = "/ajustes/patrocinio"
	}
	if !manage {
		vm.ManageHref = ""
	}
	if ok && p.Active {
		if l, err := s.sp.Public(ctx, p.ID); err == nil {
			vm.List = sponsorListVM(l)
		}
	}
	switch {
	case !ok || !p.Active:
		vm.Why = "Esta página todavía no está activa: nadie puede patrocinar hasta que la actives."
	case up == nil:
		vm.Why = "Entra con tu cuenta para registrar un compromiso."
	case up.Kind == "agent":
		vm.Why = "Un agente no patrocina: lo hace quien responde por él."
	case t.User != nil && up.ID == t.User.ID:
		vm.Why = "Es tu propia página."
	default:
		vm.CanSponsor = true
		if t.User != nil {
			if blocked, _ := s.com.Blocked(ctx, *up, *t.User); blocked {
				vm.CanSponsor, vm.Why = false, "Hay un bloqueo entre las dos cuentas."
			}
		}
		if live, err := s.q.GetLiveSponsorship(ctx, store.GetLiveSponsorshipParams{SponsorID: up.ID, ProfileID: p.ID}); err == nil {
			vm.Mine = &MineVM{ID: live.ID.String(), Tier: live.TierName, Amount: sponsors.FormatAmount(live.AmountMinor, live.Currency), Period: periodLabel(live.Period),
				Privacy: privacyLabel(live.Privacy), Since: live.CreatedAt.Time, Provider: live.Provider}
		}
	}
	s.render(w, r, http.StatusOK, sponsorPageT(vm))
}

func (s *Server) sponsorUserPost(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, &u, who) {
		s.notFound(w, r)
		return
	}
	to := sponsorUserHref(who.Handle)
	if who.Kind == "agent" {
		s.finish(w, r, to, spErr(sponsors.ErrAgent), "")
		return
	}
	if blocked, _ := s.com.Blocked(ctx, u, who); blocked {
		s.finish(w, r, to, errString("Hay un bloqueo entre las dos cuentas."), "")
		return
	}
	s.sponsorCommit(w, r, u, sponsors.Target{User: &who}, "@"+who.Handle, to, nil)
}

func (s *Server) sponsorOrgPost(w http.ResponseWriter, r *http.Request, u store.User) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	// Una organización que no se ve responde como una que no existe.
	if !s.orgShown(r.Context(), org, &u) {
		s.notFound(w, r)
		return
	}
	s.sponsorCommit(w, r, u, sponsors.Target{Org: &org}, org.Name, sponsorOrgHref(org.Slug), &org.ID)
}

// sponsorCommit lee el formulario y registra el compromiso simulado.
func (s *Server) sponsorCommit(w http.ResponseWriter, r *http.Request, u store.User, t sponsors.Target, label, to string, orgID *uuid.UUID) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	p, ok, err := s.sp.ProfileOf(ctx, t)
	if err != nil || !ok {
		s.finish(w, r, to, spErr(sponsors.ErrInactive), "")
		return
	}
	in := sponsors.SponsorInput{Sponsor: u, ProfileID: p.ID, Period: formVal(r, "periodicidad"), Privacy: formVal(r, "privacidad"), Message: formVal(r, "mensaje"), Target: label}
	switch lv := formVal(r, "nivel"); lv {
	case "", "otro":
	default:
		id, perr := uuid.Parse(lv)
		if perr != nil {
			s.finish(w, r, to, spErr(sponsors.ErrTier), "")
			return
		}
		in.TierID = &id
	}
	if in.TierID == nil {
		amount, perr := sponsors.ParseAmount(formVal(r, "monto"), p.Currency)
		if perr != nil {
			s.finish(w, r, to, spErr(perr), "")
			return
		}
		in.AmountMinor = amount
	}
	row, err := s.sp.Sponsor(ctx, in)
	if err == nil {
		ev := audit.Event{OrgID: orgID, Action: "sponsor.commit", ResourceKind: "sponsorship", ResourceID: row.ID.String(), IP: clientIP(r),
			Detail: map[string]any{"simulado": true, "periodicidad": row.Period, "privacidad": row.Privacy}}
		s.audit.Log(ctx, ev.By(authz.ActorOf(u)))
	}
	s.finish(w, r, to, spErr(err), "Compromiso registrado como simulado: no se movió dinero. Lo gestionas en Ajustes → Patrocinio.")
}

func (s *Server) sponsorCancel(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	row, err := s.sp.Cancel(r.Context(), u, id)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{Action: "sponsor.cancel", ResourceKind: "sponsorship", ResourceID: row.ID.String(), IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.finish(w, r, local(r.PostFormValue("volver"), "/ajustes/patrocinio"), spErr(err), "Compromiso simulado cancelado.")
}

// ---------- ajustes: gestionar la propia página ----------

// TierRowVM es una fila del formulario de niveles (siempre hay sponsorFormRows filas, las vacías para añadir).
type TierRowVM struct {
	N           int
	Name        string
	Amount      string
	Description string
}

// SponsorRowVM es un compromiso en una lista de ajustes.
type SponsorRowVM struct {
	ID        string
	Who       string // a quién (compromisos hechos) o quién (recibidos)
	WhoHref   string
	Tier      string
	Amount    string
	Period    string
	Privacy   string
	Simulated bool
	Cancelled bool
	At        time.Time
	Message   string
}

// SponsorSettingsVM es la pantalla de gestión de una página de patrocinio, de una persona o de una organización.
type SponsorSettingsVM struct {
	Page
	Owner      string // «tu página» o «la página de Acme»
	IsOrg      bool
	OrgPrivate bool // una organización privada no puede activar la página
	Action     string
	PublicHref string
	Exists     bool
	Active     bool
	Headline   string
	Body       string
	Currency   string
	Currencies []string
	Rows       []TierRowVM
	Received   []SponsorRowVM
	Made       []SponsorRowVM
	Org        *OrgVM // la organización, en /orgs/{org}/patrocinio
}

func (s *Server) sponsorSettingsVM(ctx context.Context, pg Page, t sponsors.Target, owner, action, publicHref string) SponsorSettingsVM {
	vm := SponsorSettingsVM{Page: pg, Owner: owner, Action: action, PublicHref: publicHref, Currencies: sponsors.Currencies, Currency: "USD", IsOrg: t.Org != nil, OrgPrivate: t.Org != nil && t.Org.Private}
	p, ok, _ := s.sp.ProfileOf(ctx, t)
	vm.Exists = ok
	if ok {
		vm.Active, vm.Headline, vm.Body, vm.Currency = p.Active, p.Headline, p.Body, p.Currency
		for i, tr := range p.Tiers {
			vm.Rows = append(vm.Rows, TierRowVM{N: i, Name: tr.Name, Amount: sponsors.InputAmount(tr.AmountMinor, p.Currency), Description: tr.Description})
		}
		if rec, err := s.sp.Received(ctx, p.ID); err == nil {
			for _, r := range rec {
				who := r.SponsorName + " (@" + r.SponsorHandle + ")"
				row := SponsorRowVM{ID: r.ID.String(), Who: who, WhoHref: "/u/" + r.SponsorHandle, Tier: r.TierName, Amount: sponsors.FormatAmount(r.AmountMinor, r.Currency),
					Period: periodLabel(r.Period), Privacy: privacyLabel(r.Privacy), Simulated: r.State == sponsors.StateSimulated, At: r.CreatedAt.Time, Message: r.Message}
				if r.SponsorHidden {
					row.Privacy = "anónimo (perfil oculto)"
				}
				vm.Received = append(vm.Received, row)
			}
		}
	}
	// Siempre hay dos filas vacías para añadir un nivel (hasta el máximo); al guardar aparecen dos más.
	for n := len(vm.Rows) + 2; len(vm.Rows) < min(n, sponsorFormRows); {
		vm.Rows = append(vm.Rows, TierRowVM{N: len(vm.Rows)})
	}
	return vm
}

func (s *Server) sponsorMade(ctx context.Context, vm *SponsorSettingsVM, u store.User) {
	rows, err := s.sp.Made(ctx, u.ID)
	if err != nil {
		return
	}
	for _, r := range rows {
		who, href := "@"+r.TargetHandle, "/u/"+r.TargetHandle
		if r.TargetOrgSlug != "" {
			who, href = r.TargetOrgName, "/"+r.TargetOrgSlug
		}
		vm.Made = append(vm.Made, SponsorRowVM{ID: r.ID.String(), Who: who, WhoHref: href, Tier: r.TierName, Amount: sponsors.FormatAmount(r.AmountMinor, r.Currency),
			Period: periodLabel(r.Period), Privacy: privacyLabel(r.Privacy), Simulated: r.State == sponsors.StateSimulated, Cancelled: r.State == sponsors.StateCancelled, At: r.CreatedAt.Time, Message: r.Message})
	}
}

func (s *Server) sponsorSettings(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	pg := s.pageFor(w, r, u, "Patrocinio", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Patrocinio"})
	vm := s.sponsorSettingsVM(ctx, pg, sponsors.Target{User: &u}, "tu página", "/ajustes/patrocinio", sponsorUserHref(u.Handle))
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, "Un agente no tiene página de patrocinio", "La recibe quien responde por él.")
		return
	}
	s.sponsorMade(ctx, &vm, u)
	s.render(w, r, http.StatusOK, sponsorSettingsPage(vm))
}

// sponsorInputFrom lee el formulario de gestión.
func sponsorInputFrom(r *http.Request) (sponsors.ProfileInput, error) {
	in := sponsors.ProfileInput{Active: r.PostFormValue("activa") == "on", Headline: formVal(r, "titular"), Body: formVal(r, "texto"), Currency: formVal(r, "moneda")}
	for i := 0; i < sponsorFormRows; i++ {
		n := strconv.Itoa(i)
		name, amount, desc := formVal(r, "nivel_nombre_"+n), formVal(r, "nivel_monto_"+n), formVal(r, "nivel_desc_"+n)
		if name == "" && amount == "" && desc == "" {
			continue
		}
		minor, err := sponsors.ParseAmount(amount, in.Currency)
		if err != nil {
			return in, errString("El monto del nivel «" + name + "» no es válido: un número mayor que cero con los decimales de la moneda.")
		}
		in.Tiers = append(in.Tiers, sponsors.TierInput{Name: name, Description: desc, AmountMinor: minor})
	}
	return in, nil
}

func (s *Server) sponsorSettingsSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	to := "/ajustes/patrocinio"
	if !c.Actor.IsHuman() {
		s.fail(w, r, http.StatusForbidden, "Eso lo hace una persona", "Un agente no tiene página de patrocinio.")
		return
	}
	in, err := sponsorInputFrom(r)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	p, err := s.sp.Save(r.Context(), sponsors.Target{User: &u}, in)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{Action: "sponsor.profile", ResourceKind: "sponsor_profile", ResourceID: p.ID.String(), IP: clientIP(r), Detail: map[string]any{"activa": p.Active}}.By(c.Actor))
	}
	s.finish(w, r, to, spErr(err), "Página de patrocinio guardada.")
}

func (s *Server) sponsorOrgSettings(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.authz.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.fail(w, r, http.StatusForbidden, "Eso lo hace quien administra la organización", "La página de patrocinio la gestionan sus dueños.")
		return
	}
	ov := s.orgBase(w, r, u, c, org, role, "patrocinio", "Patrocinio")
	vm := s.sponsorSettingsVM(ctx, ov.Page, sponsors.Target{Org: &org}, "la página de "+org.Name, "/orgs/"+org.Slug+"/patrocinio", sponsorOrgHref(org.Slug))
	vm.Org = &ov
	s.render(w, r, http.StatusOK, sponsorSettingsPage(vm))
}

func (s *Server) sponsorOrgSettingsSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	to := "/orgs/" + org.Slug + "/patrocinio"
	if !s.authz.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.fail(w, r, http.StatusForbidden, "Eso lo hace quien administra la organización", "La página de patrocinio la gestionan sus dueños.")
		return
	}
	in, err := sponsorInputFrom(r)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	p, err := s.sp.Save(ctx, sponsors.Target{Org: &org}, in)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "sponsor.profile", ResourceKind: "sponsor_profile", ResourceID: p.ID.String(), IP: clientIP(r), Detail: map[string]any{"activa": p.Active}}.By(c.Actor))
	}
	s.finish(w, r, to, spErr(err), "Página de patrocinio guardada.")
}
