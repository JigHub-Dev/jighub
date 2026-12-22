package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/store"
)

// Identidad de CI (docs/CUENTAS-Y-PERMISOS.md, «Identidad de CI»): políticas de confianza que dejan a un trabajo de CI cambiar su
// token OIDC por uno corto de jighub. Dos pantallas con el mismo cuerpo: Proyecto → Ajustes → Identidad de CI (políticas de ese
// proyecto, y las de toda la organización que lo cubren, de solo lectura) y Organización → Agentes → Identidad de CI (todas las de
// la organización y las de toda ella). El intercambio vive en internal/tokens; las mutaciones, en internal/accounts (ci.go).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/ci", s.project(s.ciProjectPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/ci", s.project(s.ciProjectCreate))
		p.HandleFunc("POST /{org}/{proj}/ajustes/ci/probar", s.project(s.ciProjectTest))
		p.HandleFunc("POST /{org}/{proj}/ajustes/ci/{id}/estado", s.project(s.ciProjectState))
		p.HandleFunc("POST /{org}/{proj}/ajustes/ci/{id}/borrar", s.project(s.ciProjectDelete))
		p.HandleFunc("POST /{org}/{proj}/ajustes/ci/{id}/confirmar", s.project(s.ciProjectConfirm))
		g.HandleFunc("GET /orgs/{org}/identidad-ci", s.acct(s.ciOrgPage))
		g.HandleFunc("POST /orgs/{org}/identidad-ci", s.acct(s.ciOrgCreate))
		g.HandleFunc("POST /orgs/{org}/identidad-ci/probar", s.acct(s.ciOrgTest))
		g.HandleFunc("POST /orgs/{org}/identidad-ci/{id}/estado", s.acct(s.ciOrgState))
		g.HandleFunc("POST /orgs/{org}/identidad-ci/{id}/borrar", s.acct(s.ciOrgDelete))
		g.HandleFunc("POST /orgs/{org}/identidad-ci/{id}/confirmar", s.acct(s.ciOrgConfirm))
	})
	for k, v := range map[string]string{
		audit.CITrustCreated:   "Creó una política de identidad de CI",
		audit.CITrustConfirmed: "Confirmó una política de identidad de CI",
		audit.CITrustExpired:   "Caducó una política de CI: quien respondía por ella ya no puede",
		audit.CITrustUpdated:   "Pausó o reactivó una política de identidad de CI",
		audit.CITrustDeleted:   "Borró una política de identidad de CI",
		audit.CITrustTested:    "Probó las políticas de identidad de CI con un token de muestra",
		audit.CIExchange:       "Un trabajo de CI cambió su token OIDC por uno de jighub",
	} {
		auditLabels[k] = v
	}
}

// wireCI activa el intercambio del token OIDC de CI en /oauth/token con el cliente OIDC del SSO (misma defensa contra SSRF).
func (s *Server) wireCI() {
	if s.accounts.SSO != nil && s.accounts.SSO.Client != nil {
		s.exch.CI = s.accounts.SSO.Client
	}
}

// CIVM es el cuerpo de las dos pantallas de identidad de CI.
type CIVM struct {
	Base      string // dirección de la pantalla, sin barra final
	Project   *store.Project
	Org       store.Organization
	Policies  []CIPolicyRow
	Agents    []string
	Events    []CIEventRow
	Issuers   []citrust.Issuer
	Perms     []CIPermOpt
	Val       map[string]string // lo escrito en el formulario de alta si falló
	ValPerms  map[string]bool
	Test      *accounts.CITestResult
	HubURL    string // dirección pública de esta instalación: la audiencia sugerida
	Audience  string
	TokenURL  string
	DPoP      bool
	GitHubYML string
	GitLabYML string
	TTLMax    int
	HasOrgTab bool // quien mira es dueño de la organización: enlace a la pantalla de la organización
	// AccessHref es Ajustes → Acceso del proyecto (donde se le da un rol al agente); vacío en la pantalla de la organización.
	AccessHref string
}

// ciVal es lo escrito en el formulario o, si no hay nada, el valor por defecto.
func ciVal(vm CIVM, key, def string) string {
	if v, ok := vm.Val[key]; ok && v != "" {
		return v
	}
	return def
}

// ciSecs dice si la opción de m minutos es la elegida: la escrita, o la máxima por defecto.
func ciSecs(vm CIVM, m int) bool {
	if v := vm.Val["segundos"]; v != "" {
		return v == strconv.Itoa(m*60)
	}
	return m*60 == vm.TTLMax
}

// CIPolicyRow es una política de la lista.
type CIPolicyRow struct {
	ID        uuid.UUID
	Name      string
	Issuer    string
	Kind      string
	KindLabel string
	Audience  string
	Agent     string
	Scope     string // «Todos los proyectos» o «proyecto»
	ScopeHref string
	Subjects  []string
	Extra     []string
	Perms     []string
	TTL       int
	Enabled   bool
	Inherited bool
	LastUsed  time.Time
	Expires   time.Time
	Stale     string // por qué no vale hasta confirmarla; vacío si vale
}

// CIPermOpt es un permiso que la política puede dar.
type CIPermOpt struct {
	Action  string
	Label   string
	Checked bool
}

// CIEventRow es un evento reciente.
type CIEventRow struct {
	At      time.Time
	Label   string
	Policy  string
	Subject string
	Denied  bool
}

func (s *Server) ciVM(r *http.Request, c accounts.Caller, t accounts.CITarget, base string) (CIVM, error) {
	ctx := r.Context()
	vm := CIVM{Base: base, Project: t.Project, Org: t.Org, Issuers: citrust.Known, Val: map[string]string{}, ValPerms: map[string]bool{},
		HubURL: strings.TrimRight(s.cfg.BaseURL, "/"), TokenURL: strings.TrimRight(s.cfg.BaseURL, "/") + "/oauth/token", DPoP: s.exch.RequireDPoP,
		TTLMax: int(citrust.MaxTTL / time.Second)}
	vm.Audience = vm.HubURL
	if t.Project != nil {
		vm.AccessHref = strings.TrimSuffix(base, "/ci") + "/acceso"
	}
	pols, err := s.accounts.CIPolicies(ctx, c, t)
	if err != nil {
		return vm, err
	}
	for _, p := range pols {
		row := CIPolicyRow{ID: p.ID, Name: p.Name, Issuer: p.Issuer, Kind: p.IssuerKind, KindLabel: ciKindLabel(p.IssuerKind), Audience: p.Audience, Agent: p.AgentHandle,
			Perms: p.Permissions, TTL: int(p.TtlSeconds), Enabled: p.Enabled, Inherited: p.Inherited, Scope: "Todos los proyectos de la organización"}
		row.Subjects = p.Conditions["sub"]
		_, extra := p.Conditions.Lines()
		if extra != "" {
			row.Extra = strings.Split(extra, "\n")
		}
		if p.ProjectSlug != "" {
			row.Scope, row.ScopeHref = t.Org.Slug+"/"+p.ProjectSlug, "/"+t.Org.Slug+"/"+p.ProjectSlug+"/ajustes/ci"
		}
		if p.LastUsedAt.Valid {
			row.LastUsed = p.LastUsedAt.Time
		}
		row.Expires = p.ExpiresAt.Time
		switch {
		case p.CreatedBy == nil:
			row.Stale = "Sin confirmar"
		case !p.ExpiresAt.Time.After(time.Now()):
			row.Stale = "Caducada"
		}
		vm.Policies = append(vm.Policies, row)
	}
	agents, err := s.accounts.CIAgents(ctx, c, t)
	if err != nil {
		return vm, err
	}
	for _, a := range agents {
		vm.Agents = append(vm.Agents, a.Handle)
	}
	evs, err := s.accounts.CIEvents(ctx, c, t, pols)
	if err != nil {
		return vm, err
	}
	names := map[string]string{}
	for _, p := range pols {
		names[p.ID.String()] = p.Name
	}
	for _, e := range evs {
		row := CIEventRow{At: e.At, Label: auditLabel(e.Action), Policy: e.Policy, Subject: e.Subject, Denied: e.Result == audit.Denied}
		if row.Policy == "" {
			row.Policy = names[e.Resource]
		}
		vm.Events = append(vm.Events, row)
	}
	for _, a := range citrust.Grantable {
		vm.Perms = append(vm.Perms, CIPermOpt{Action: string(a), Label: authz.ActionLabel(a), Checked: a == authz.ProjectRead || a == authz.ProjectChecks})
	}
	project := ""
	if t.Project != nil {
		project = t.Project.Slug
	}
	vm.GitHubYML, vm.GitLabYML = ciExamples(vm.HubURL, vm.Audience, t.Org.Slug, project)
	return vm, nil
}

func ciKindLabel(kind string) string {
	if k, ok := citrust.KnownByKey(kind); ok {
		return k.Label
	}
	return "Emisor propio"
}

// ciExamples son los trabajos de ejemplo, listos para copiar. El token vive minutos y no se guarda en ningún secreto. Es un token
// para jigd: la API de jighub no lo acepta, por eso la variable se llama JIGD_TOKEN. pipefail: sin él, un canje rechazado dejaba
// la variable vacía y el paso en verde.
func ciExamples(hub, aud, org, project string) (github, gitlab string) {
	// La petición nombra lo que pide: la organización y, para una política de proyecto, el proyecto.
	what := "-d jighub_org=" + org
	if project != "" {
		what += " -d jighub_project=" + project
	}
	github = `permissions:
  id-token: write   # deja pedir el token OIDC del trabajo
  contents: read

jobs:
  checks:
    runs-on: ubuntu-latest
    steps:
      - name: Token para jigd
        run: |
          set -o pipefail
          OIDC=$(curl -sSf -H "Authorization: Bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
            "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=` + aud + `" | jq -r .value)
          TOKEN=$(curl -sSf ` + hub + `/oauth/token \
            -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
            -d subject_token_type=urn:ietf:params:oauth:token-type:jwt \
            ` + what + ` \
            --data-urlencode "subject_token=$OIDC" | jq -r .access_token)
          echo "::add-mask::$TOKEN"
          echo "JIGD_TOKEN=$TOKEN" >> "$GITHUB_ENV"`
	gitlab = `checks:
  id_tokens:
    JIGHUB_OIDC:
      aud: ` + aud + `
  script:
    - |
      set -o pipefail
      JIGD_TOKEN=$(curl -sSf ` + hub + `/oauth/token \
        -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
        -d subject_token_type=urn:ietf:params:oauth:token-type:jwt \
        ` + what + ` \
        --data-urlencode "subject_token=$JIGHUB_OIDC" | jq -r .access_token)
      export JIGD_TOKEN`
	return github, gitlab
}

// ciFormValues recuerda lo escrito para no perderlo si el alta falla.
func ciFormValues(r *http.Request, vm *CIVM) {
	for _, k := range []string{"nombre", "emisor", "emisor_url", "audiencia", "sub", "extra", "agente", "segundos"} {
		vm.Val[k] = formVal(r, k)
	}
	vm.Val["sub"], vm.Val["extra"] = r.PostFormValue("sub"), r.PostFormValue("extra")
	for _, p := range r.PostForm["permiso"] {
		vm.ValPerms[p] = true
	}
	if len(r.PostForm["permiso"]) > 0 {
		for i := range vm.Perms {
			vm.Perms[i].Checked = vm.ValPerms[vm.Perms[i].Action]
		}
	}
}

func ciInput(r *http.Request) accounts.CIPolicyInput {
	in := accounts.CIPolicyInput{Name: formVal(r, "nombre"), IssuerKey: formVal(r, "emisor"), IssuerURL: formVal(r, "emisor_url"), Audience: formVal(r, "audiencia"),
		Subject: r.PostFormValue("sub"), Extra: r.PostFormValue("extra"), AgentHandle: formVal(r, "agente")}
	in.TTLSeconds, _ = strconv.Atoi(formVal(r, "segundos"))
	for _, p := range r.PostForm["permiso"] {
		in.Permissions = append(in.Permissions, authz.Action(p))
	}
	return in
}

// ciShared son las dos pantallas: lo único que cambia es el destino, su dirección y cómo se pinta el marco.
type ciShared struct {
	target accounts.CITarget
	base   string
	caller accounts.Caller
	render func(vm CIVM, flashKind, flash string, status int)
	w      http.ResponseWriter
	r      *http.Request
}

const ciFault = "No se pudo completar. Es un fallo nuestro; inténtalo de nuevo."

func (s *Server) ciGet(sh ciShared) {
	vm, err := s.ciVM(sh.r, sh.caller, sh.target, sh.base)
	if err != nil {
		s.fail(sh.w, sh.r, accounts.HTTPStatus(err), "No pudimos leer la identidad de CI", err.Error())
		return
	}
	sh.render(vm, "", "", http.StatusOK)
}

func (s *Server) ciCreate(sh ciShared) {
	// Una política de confianza deja que trabajos de fuera pidan tokens: es crear un acceso.
	if !s.formOrFail(sh.w, sh.r) || !s.ciConfirmed(sh) {
		return
	}
	_, err := s.accounts.CreateCITrust(sh.r.Context(), sh.caller, sh.target, ciInput(sh.r))
	if err == nil {
		s.finish(sh.w, sh.r, sh.base, nil, "Política creada. Los trabajos de CI que la cumplan ya pueden pedir un token.")
		return
	}
	vm, verr := s.ciVM(sh.r, sh.caller, sh.target, sh.base)
	if verr != nil {
		s.finish(sh.w, sh.r, sh.base, err, "")
		return
	}
	ciFormValues(sh.r, &vm)
	sh.render(vm, "peligro", messageFor(sh.r.Context(), err, ciFault), accounts.HTTPStatus(err)) // se queda en la página con lo escrito
}

func (s *Server) ciTest(sh ciShared) {
	if !s.formOrFail(sh.w, sh.r) {
		return
	}
	res, err := s.accounts.CITest(sh.r.Context(), sh.caller, sh.target, sh.r.PostFormValue("token"))
	vm, verr := s.ciVM(sh.r, sh.caller, sh.target, sh.base)
	if verr != nil {
		s.finish(sh.w, sh.r, sh.base, verr, "")
		return
	}
	noStore(sh.w) // la respuesta enseña claims del token de muestra
	if err != nil {
		sh.render(vm, "peligro", messageFor(sh.r.Context(), err, ciFault), accounts.HTTPStatus(err))
		return
	}
	vm.Test = &res
	sh.render(vm, "", "", http.StatusOK)
}

func (s *Server) ciState(sh ciShared) {
	id, err := uuid.Parse(sh.r.PathValue("id"))
	if err != nil || !s.formOrFail(sh.w, sh.r) {
		if err != nil {
			s.notFound(sh.w, sh.r)
		}
		return
	}
	on := formVal(sh.r, "activa") == "si"
	if on && !s.ciConfirmed(sh) { // pausar corta accesos y no lo pide
		return
	}
	msg := "Política pausada: sus trabajos de CI ya no pueden pedir tokens."
	if on {
		msg = "Política reactivada."
	}
	s.finish(sh.w, sh.r, sh.base, s.accounts.SetCITrustEnabled(sh.r.Context(), sh.caller, sh.target, id, on), msg)
}

func (s *Server) ciDelete(sh ciShared) {
	id, err := uuid.Parse(sh.r.PathValue("id"))
	if err != nil {
		s.notFound(sh.w, sh.r)
		return
	}
	if !s.formOrFail(sh.w, sh.r) {
		return
	}
	s.finish(sh.w, sh.r, sh.base, s.accounts.DeleteCITrust(sh.r.Context(), sh.caller, sh.target, id), "Política borrada.")
}

// ---- proyecto ----

func (s *Server) ciProject(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (ciShared, ProjectSettingsVM, bool) {
	ps, c, ok := s.settingsBase(w, r, ref, u, "ci", "Identidad de CI")
	if !ok {
		return ciShared{}, ps, false
	}
	base := ref.Base() + "/ajustes/ci"
	sh := ciShared{target: accounts.CITarget{Org: ref.Org, Project: &ref.Project}, base: base, caller: c, w: w, r: r}
	sh.render = func(vm CIVM, kind, flash string, status int) {
		vm.HasOrgTab = s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(ref.Org.ID))
		if flash != "" {
			ps.FlashKind, ps.Flash = kind, flash
		}
		s.render(w, r, status, ciProjectView(ciProjectVM{PS: ps, CI: vm}))
	}
	return sh, ps, true
}

func (s *Server) ciProjectPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciGet(sh)
	}
}

func (s *Server) ciProjectCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciCreate(sh)
	}
}

func (s *Server) ciProjectTest(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciTest(sh)
	}
}

func (s *Server) ciProjectState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciState(sh)
	}
}

func (s *Server) ciProjectDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciDelete(sh)
	}
}

func (s *Server) ciConfirm(sh ciShared) {
	id, err := uuid.Parse(sh.r.PathValue("id"))
	if err != nil {
		s.notFound(sh.w, sh.r)
		return
	}
	if !s.formOrFail(sh.w, sh.r) || !s.ciConfirmed(sh) {
		return
	}
	s.finish(sh.w, sh.r, sh.base, s.accounts.ConfirmCITrust(sh.r.Context(), sh.caller, sh.target, id), "Política confirmada: ahora respondes tú por ella, durante 90 días.")
}

func (s *Server) ciProjectConfirm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if sh, _, ok := s.ciProject(w, r, ref, u); ok {
		s.ciConfirm(sh)
	}
}

// ciConfirmed es «confirma que eres tú» (confirmar.go) para las dos pantallas de identidad de CI.
func (s *Server) ciConfirmed(sh ciShared) bool {
	u, ok := s.currentUser(sh.r)
	return ok && s.requireConfirmed(sh.w, sh.r, u)
}

// ---- organización ----

func (s *Server) ciOrg(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (ciShared, bool) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return ciShared{}, false
	}
	base := "/orgs/" + org.Slug + "/identidad-ci"
	sh := ciShared{target: accounts.CITarget{Org: org}, base: base, caller: c, w: w, r: r}
	sh.render = func(vm CIVM, kind, flash string, status int) {
		role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
		ov := s.orgBase(w, r, u, c, org, role, "agentes", "Identidad de CI")
		ov.Crumbs = []Crumb{{Label: "Organizaciones", Href: "/orgs"}, {Label: org.Name, Href: "/orgs/" + org.Slug}, {Label: "Agentes", Href: "/orgs/" + org.Slug + "/agentes"}, {Label: "Identidad de CI"}}
		if flash != "" {
			ov.FlashKind, ov.Flash = kind, flash
		}
		s.render(w, r, status, ciOrgView(ciOrgVM{OrgVM: ov, CI: vm}))
	}
	return sh, true
}

func (s *Server) ciOrgPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciGet(sh)
	}
}

func (s *Server) ciOrgCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciCreate(sh)
	}
}

func (s *Server) ciOrgTest(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciTest(sh)
	}
}

func (s *Server) ciOrgState(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciState(sh)
	}
}

func (s *Server) ciOrgDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciDelete(sh)
	}
}

func (s *Server) ciOrgConfirm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if sh, ok := s.ciOrg(w, r, u, c); ok {
		s.ciConfirm(sh)
	}
}

type ciProjectVM struct {
	PS ProjectSettingsVM
	CI CIVM
}

type ciOrgVM struct {
	OrgVM
	CI CIVM
}
