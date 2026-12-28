package web

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/social"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/web/vistas/vtrabajo"
)

// ---- perfil ----

func (s *Server) profileView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.render(w, r, http.StatusOK, vcuentas.ProfilePage(s.profileVM(w, r, u)))
}

// profileAgain devuelve «Editar perfil» con lo que la persona escribió y por qué no se guardó.
func (s *Server) profileAgain(w http.ResponseWriter, r *http.Request, u store.User, err error) {
	vm := s.profileVM(w, r, u)
	f := r.PostForm
	if f.Has("display_name") {
		in := profileInput(r, "display_name")
		vm.Account.DisplayName, vm.Account.Bio, vm.Account.Company, vm.Account.Location = in.DisplayName, in.Bio, in.Company, in.Location
	}
	if f.Has("visibilidad_perfil") {
		vm.Account.ProfileHidden = f.Get("oculto") == "on"
	}
	keepPresentation(&vm.Present, r)
	vm.FlashKind, vm.Flash = "peligro", notSaved(r.Context(), err)
	s.render(w, r, http.StatusUnprocessableEntity, vcuentas.ProfilePage(vm))
}

func (s *Server) profileVM(w http.ResponseWriter, r *http.Request, u store.User) vcuentas.ProfileVM {
	vm := vcuentas.ProfileVM{Page: s.pageFor(w, r, u, textos.CuentasEntrarPerfil.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasEntrarPerfil.T(r.Context())}), Account: u}
	vm.PhotoHash = s.photosNow(r.Context())[strings.ToLower(u.Handle)].Hash
	if t, ok := s.personTarget(r.Context(), u, u.Handle); ok {
		vm.Present = s.presentationVM(r, t)
	}
	return vm
}

// profileSave guarda la página «Editar perfil»: se valida todo antes de guardar nada. Un envío parcial solo toca lo que trae.
func (s *Server) profileSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	const back = "/ajustes/perfil"
	ctx := r.Context()
	var apply func(context.Context) error
	if r.PostForm.Has("readme") || r.PostForm.Has("fijado1") || r.PostForm.Has("estado") || r.PostForm.Has("enlace_url") {
		t, ok := s.personTarget(ctx, u, u.Handle)
		if !ok {
			s.notFound(w, r)
			return
		}
		var err error
		if apply, err = s.presentationParse(r, t); err != nil {
			s.profileAgain(w, r, u, err)
			return
		}
	}
	// rest guarda lo que no es nombre ni biografía; todo entra junto o no entra nada.
	rest := func(ctx context.Context) error {
		if apply != nil {
			if err := apply(ctx); err != nil {
				return err
			}
		}
		if !r.PostForm.Has("visibilidad_perfil") {
			return nil
		}
		return s.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: u.ID, ProfileHidden: r.PostFormValue("oculto") == "on", AgentPublic: u.AgentPublic, DeclaredModel: u.DeclaredModel})
	}
	var err error
	if r.PostForm.Has("display_name") {
		_, err = s.accounts.UpdateOwnProfileWith(ctx, c, profileInput(r, "display_name"), rest)
	} else {
		err = s.enTransaccion(ctx, rest)
	}
	if err != nil {
		s.profileAgain(w, r, u, err)
		return
	}
	s.finish(w, r, back, nil, textos.CuentasEntrarPerfilGuardado.T(r.Context()))
}

// ---- seguridad: passkeys y formas de entrada ----

func (s *Server) securityView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vcuentas.SecurityVM{Page: s.pageFor(w, r, u, textos.CuentasEntrarSeguridad.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.CuentasEntrarSeguridad.T(ctx)})}
	creds, err := s.q.ListCredentials(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerPasskeys.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	ids, err := s.q.ListIdentities(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerFormas.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	for _, cr := range creds {
		vm.Passkeys = append(vm.Passkeys, vcuentas.PasskeyRow{ID: base64.RawURLEncoding.EncodeToString(cr.CredentialID), Name: cr.Name, Created: cr.CreatedAt.Time, LastUsed: cr.LastUsedAt.Time})
	}
	linked := map[string]bool{}
	for _, id := range ids {
		linked[id.Provider] = true
		label := id.Provider
		if p, ok := s.social.Get(id.Provider); ok {
			label = p.Label()
		} else if l, ok := s.ssoIdentityLabel(ctx, id.Provider); ok {
			label = l
		}
		email := ""
		if id.Email != nil {
			email = *id.Email
		}
		vm.Identities = append(vm.Identities, vcuentas.IdentityRow{ID: id.ID, Provider: id.Provider, Label: label, Login: id.Login, Email: email, Last: id.LastLoginAt.Time})
	}
	for _, p := range s.social.All() {
		if !linked[p.Name()] {
			vm.Linkable = append(vm.Linkable, vbase.ProviderLink{Name: p.Name(), Label: p.Label(), Href: "/ajustes/seguridad/vincular/" + p.Name()})
		}
	}
	vm.CanRemove = len(creds)+len(ids) > 1
	if vm.Owned, err = s.auth.Revocable(ctx, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerTokensMaq.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	rows, err := s.accounts.SecurityLog(ctx, c, accounts.SecurityLogFilter{}, 0, 12)
	switch {
	case accounts.KindOf(err) == accounts.KindForbidden:
		vm.LogHidden = true
	case err != nil:
		slog.ErrorContext(ctx, "seguridad: no se pudo leer la actividad de la cuenta", "error", err)
		vm.LogUnread = true
	}
	for _, a := range rows {
		row, _ := securityLogRow(ctx, u, a)
		vm.Activity = append(vm.Activity, row)
	}
	s.render(w, r, http.StatusOK, vcuentas.SecurityPage(vm))
}

func (s *Server) passkeyBegin(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.ownLimited(w, r, u) {
		return
	}
	id, creation, err := s.auth.BeginAddPasskey(r.Context(), u.ID)
	if err != nil {
		s.ceremonyFail(w, r, http.StatusInternalServerError, err, textos.CuentasEntrarPasskeySinEmpezar.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, creation)
}

func (s *Server) passkeyFinish(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.ownLimited(w, r, u) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	if err := s.auth.FinishAddPasskey(r.Context(), id, u.ID, r.URL.Query().Get("nombre"), c.IP, r); err != nil {
		s.ceremonyFail(w, r, http.StatusBadRequest, err, textos.CuentasEntrarPasskeySinTerminar.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	// Acaba de usar la passkey nueva en una sesión confirmada: no se le pide al instante siguiente.
	if err := s.auth.RaiseConfirmation(r.Context(), u.ID, sessionToken(r), auth.ProofPasskey); err != nil {
		slog.ErrorContext(r.Context(), "confirmar: no se pudo anotar la passkey nueva", "error", err)
	}
	s.avisoSet(w, "ok", textos.CuentasEntrarPasskeyAnadida.T(r.Context()))
	to := s.takeFactorReturn(w, r, u.ID) // venía del muro de dos pasos
	if to == "" {
		to = "/ajustes/seguridad"
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": to})
}

func (s *Server) passkeyRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	raw, err := base64.RawURLEncoding.DecodeString(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/seguridad", s.auth.RemovePasskey(r.Context(), u.ID, raw, c.IP), textos.CuentasEntrarPasskeyQuitada.T(r.Context()))
}

func (s *Server) identityRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/seguridad", s.auth.RemoveIdentity(r.Context(), u.ID, id, c.IP), textos.CuentasEntrarFormaDesvinculada.T(r.Context()))
}

// ---- tokens ----

var ttlChoices = []int{7, 30, 60, 90}

// projectOpts son los proyectos que la cuenta que pide puede leer (para limitar un token a algunos).
func (s *Server) projectOpts(r *http.Request, u store.User) ([]vbase.ProjectOpt, map[uuid.UUID]string) {
	opts, names, err := s.readProjectOpts(r, u)
	if err != nil {
		s.logErr(r, err)
	}
	return opts, names
}

// readProjectOpts es projectOpts para quien ofrece elegir: sin la lista no se puede limitar a un proyecto.
func (s *Server) readProjectOpts(r *http.Request, u store.User) ([]vbase.ProjectOpt, map[uuid.UUID]string, error) {
	names := map[uuid.UUID]string{}
	var opts []vbase.ProjectOpt
	visible, err := s.authz.VisibleProjects(r.Context(), authz.ActorOf(u))
	if err != nil {
		return nil, names, err
	}
	orgs := map[uuid.UUID]string{}
	for _, p := range visible {
		slug, ok := orgs[p.OrgID]
		if !ok {
			if o, err := s.q.GetOrg(r.Context(), p.OrgID); err == nil {
				slug = o.Slug
			}
			orgs[p.OrgID] = slug
		}
		label := ui.FullName(slug, p.Slug)
		names[p.ID] = label
		opts = append(opts, vbase.ProjectOpt{ID: p.ID, Label: label})
	}
	return opts, names, nil
}

// projectChoices son los proyectos que un formulario ofrece elegir. Si al abrirlo no se pueden leer ya respondió: sin opciones
// se toma por «no tienes ninguno». Un envío sigue su camino.
func (s *Server) projectChoices(w http.ResponseWriter, r *http.Request, u store.User) ([]vbase.ProjectOpt, bool) {
	opts, _, err := s.readProjectOpts(r, u)
	if err != nil {
		s.logErr(r, err)
		if r.Method == http.MethodGet {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerProyectos.T(r.Context()), textos.ErroresR2Recarga.T(r.Context()))
			return nil, false
		}
	}
	return opts, true
}

// permOpts son las casillas del formulario de un token. personal: es el token que la persona crea para sí, el único que admite
// los permisos de authz.PersonalOnly.
func permOpts(ctx context.Context, checked map[string]bool, personal bool) []vbase.PermOpt {
	var out []vbase.PermOpt
	offered := slices.Concat(authz.TokenGrantable, authz.TokenMarked)
	if personal {
		offered = slices.Concat(offered, authz.PersonalOnly)
	}
	for _, a := range offered {
		out = append(out, vbase.PermOpt{Action: string(a), Label: authz.ActionLabelIn(ctx, a), Checked: checked[string(a)]})
	}
	return out
}

// tokensVM arma la lista de tokens de `owner`; base es donde cuelgan los formularios.
func (s *Server) tokensVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, owner store.User, base string, pg vbase.Page) (vbase.TokensVM, error) {
	rows, err := s.tokens.List(r.Context(), c, owner)
	if err != nil {
		return vbase.TokensVM{}, err
	}
	opts, names, err := s.readProjectOpts(r, u)
	if err != nil {
		return vbase.TokensVM{}, err
	}
	vm := vbase.TokensVM{Page: pg, Owner: owner, Base: base, Perms: permOpts(r.Context(), map[string]bool{string(authz.ProjectRead): true}, owner.ID == u.ID), Projects: opts, TTLDays: ttlChoices}
	replaced := map[uuid.UUID]bool{} // los que ya tienen sucesor y solo esperan a apagarse
	for _, t := range rows {
		if t.RotatedFrom != nil {
			replaced[*t.RotatedFrom] = true
		}
	}
	now := time.Now()
	for _, t := range rows {
		row := vbase.TokenRow{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Created: t.CreatedAt.Time, Expires: t.ExpiresAt.Time, LastUsed: t.LastUsedAt.Time, Replaced: replaced[t.ID], Environments: t.DeployEnvironments}
		row.Expired = !row.Expires.After(now)
		row.Soon = !row.Expired && !row.Replaced && row.Expires.Sub(now) < agentTokenSoon
		have := map[string]bool{}
		for _, p := range t.Permissions {
			have[p] = true
		}
		row.Admin = have[string(authz.InstanceManage)]
		for _, a := range slices.Concat(authz.TokenGrantable, authz.TokenMarked, authz.PersonalOnly) { // en el orden del formulario, no el alfabético
			if have[string(a)] {
				row.Perms = append(row.Perms, authz.ActionLabelIn(r.Context(), a))
			}
		}
		for _, id := range t.ProjectIds {
			if n, ok := names[id]; ok {
				row.Projects = append(row.Projects, n)
			} else {
				row.Projects = append(row.Projects, textos.CuentasEntrarProyectoOculto.T(r.Context()))
			}
		}
		vm.Rows = append(vm.Rows, row)
	}
	// Los caducados, al final: siguen en la lista hasta que se revocan.
	slices.SortStableFunc(vm.Rows, func(a, b vbase.TokenRow) int { return expiredLast(a.Expired, b.Expired) })
	return vm, nil
}

func (s *Server) tokensView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	pg := s.pageFor(w, r, u, "Tokens", "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Tokens"})
	vm, err := s.tokensVM(w, r, u, c, u, "/ajustes/tokens", pg)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerTokens.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	vm.ShowAgents = true
	preloadTokenForm(&vm, r)
	s.render(w, r, http.StatusOK, vcuentas.TokensPage(vm))
}

// preloadTokenForm deja el formulario de un token nuevo marcado según la URL: ?nombre=…&permiso=project.read&permiso=project.propose&proyecto=org/proyecto.
// Solo marca; crear el token sigue siendo un envío de la persona. Los permisos que un token no puede llevar se ignoran.
func preloadTokenForm(vm *vbase.TokensVM, r *http.Request) {
	q := r.URL.Query()
	if n := strings.TrimSpace(q.Get("nombre")); n != "" && len(n) <= 80 {
		vm.Form.Name = n
	}
	if want := q["permiso"]; len(want) > 0 {
		set := map[string]bool{}
		for _, p := range want {
			if authz.IsTokenGrantable(authz.Action(p)) {
				set[p] = true
			}
		}
		if len(set) > 0 {
			vm.Perms = permOpts(r.Context(), set, true) // los de PersonalOnly nunca llegan marcados por una dirección
		}
	}
	for _, label := range q["proyecto"] {
		for i := range vm.Projects {
			if vm.Projects[i].Label == label {
				vm.Projects[i].Checked, vm.Some = true, true
			}
		}
	}
}

// parseTokenForm lee el formulario de un token nuevo.
func parseTokenForm(r *http.Request) tokens.CreateInput {
	in := tokens.CreateInput{Name: formVal(r, "nombre")}
	in.Environments = strings.FieldsFunc(formVal(r, "entornos"), func(c rune) bool { return c == ',' || c == ' ' })
	if d, err := strconv.Atoi(formVal(r, "dias")); err == nil && d > 0 {
		in.TTL = time.Duration(d) * 24 * time.Hour
	}
	for _, p := range r.PostForm["permiso"] {
		in.Permissions = append(in.Permissions, authz.Action(p))
	}
	if formVal(r, "alcance") == "algunos" {
		for _, p := range r.PostForm["proyecto"] {
			if id, err := uuid.Parse(p); err == nil {
				in.ProjectIDs = append(in.ProjectIDs, id)
			}
		}
		if len(in.ProjectIDs) == 0 {
			in.ProjectIDs = []uuid.UUID{uuid.Nil} // «algunos» sin elegir ninguno es un error, no «todos»
		}
	}
	return in
}

func (s *Server) tokenCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in := parseTokenForm(r)
	in.Owner = u
	raw, tok, err := s.tokens.Create(r.Context(), c, in)
	if err != nil {
		s.finish(w, r, "/ajustes/tokens", err, "")
		return
	}
	s.showTokenSecret(w, r, u, c, u, raw, tok.Name, "/ajustes/tokens")
}

func (s *Server) tokenRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/ajustes/tokens", s.tokens.Revoke(r.Context(), c, id), textos.CuentasEntrarTokenRevocado.T(r.Context()))
}

func (s *Server) tokenRotate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	raw, tok, err := s.tokens.Rotate(r.Context(), c, id, 0)
	if err != nil {
		s.finish(w, r, "/ajustes/tokens", err, "")
		return
	}
	s.showTokenSecret(w, r, u, c, u, raw, tok.Name, "/ajustes/tokens")
}

// showTokenSecret muestra el secreto una sola vez (nunca se guarda en claro ni queda en caché).
func (s *Server) showTokenSecret(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, owner store.User, raw, name, base string) {
	noStore(w)
	if conservado(r) {
		entered(w, "si")
	}
	if owner.ID == u.ID {
		pg := vbase.Page{Title: textos.CuentasEntrarTokenNuevo.T(r.Context()), User: &u, Active: "ajustes", Crumbs: []vbase.Crumb{{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, {Label: "Tokens", Href: base}, {Label: textos.CuentasEntrarTokenNuevo.T(r.Context())}}}
		vm, err := s.tokensVM(w, r, u, c, owner, base, pg)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerTokens.T(r.Context()), auth.Mensaje(r.Context(), err))
			return
		}
		vm.Secret, vm.SecretName, vm.ShowAgents = raw, name, true
		s.render(w, r, http.StatusOK, vcuentas.TokensPage(vm))
		return
	}
	vm, ok := s.agentVMFor(w, r, u, c, owner, "")
	if !ok {
		return
	}
	vm.Tokens.Secret, vm.Tokens.SecretName = raw, name
	s.render(w, r, http.StatusOK, vcuentas.AgentPage(vm))
}

// ---- agentes ----

func (s *Server) agentsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vbase.AgentsVM{Page: s.pageFor(w, r, u, textos.ComunAgentes.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.ComunAgentes.T(ctx)}), Base: "/ajustes/agentes",
		Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer}}
	agents, err := s.q.ListAgentsOfUser(ctx, &u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerAgentes.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	for _, a := range agents {
		vm.Agents = append(vm.Agents, vbase.AgentRow{User: a, Responsible: textos.CuentasEntrarTu.T(ctx), Href: "/ajustes/agentes/" + a.Handle})
	}
	s.summarizeAgents(r, c, vm.Agents)
	vm.Needs, vm.OnlyNeeds = s.agentsDay(r, u, vm.Agents), r.URL.Query().Get("ver") == "atencion"
	vm.Incoming, vm.IncomingUnread = s.incomingAgents(r, u)
	orgs, _ := s.q.ListOrgsForUser(ctx, u.ID)
	for _, o := range orgs { // el espacio propio ya es «Yo»
		if s.authz.Can(ctx, c.Actor, authz.OrgAgentCreate, authz.OrgRes(o.ID)) && !s.isOwnSpace(ctx, u, o.ID) {
			vm.Orgs = append(vm.Orgs, store.Organization{ID: o.ID, Slug: o.Slug, Name: o.Name})
		}
	}
	s.proyectosDeAlta(r, u, c, &vm)
	vm.Usage = s.usoCuenta(ctx, c, "agent_creations", textos.TopesUsoAgentes, true)
	s.render(w, r, http.StatusOK, vcuentas.AgentsPage(vm))
}

func (s *Server) agentCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in := accounts.AgentInput{Handle: formVal(r, "handle"), DisplayName: formVal(r, "nombre"), Bio: formVal(r, "bio")}
	back, next := "/ajustes/agentes", "/ajustes/agentes/"
	if slug := formVal(r, "responsable"); slug != "" && slug != "yo" {
		org, err := s.q.GetOrgBySlug(r.Context(), slug)
		if err != nil {
			s.notFound(w, r)
			return
		}
		in.Org = &org
		in.OrgRole = authz.Role(formVal(r, "rol"))
		next = "/orgs/" + org.Slug + "/agentes/"
	}
	x, why, ok := s.pedidoDeAlta(w, r, u, c, in.Org)
	if !ok {
		return
	}
	if why != "" {
		s.finish(w, r, back, &accounts.Error{Kind: accounts.KindForbidden, Msg: why}, "")
		return
	}
	a, err := s.accounts.CreateAgent(r.Context(), c, in)
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.terminarAlta(w, r, u, c, a, next+a.Handle, x, textos.CuentasEntrarAgenteCreado.T(r.Context()))
}

// loadAgent resuelve el agente de la ruta (de /ajustes/agentes/{handle} o /orgs/{org}/agentes/{handle}) y comprueba que
// quien pide lo gestiona. Un agente ajeno responde 404, no 403.
func (s *Server) loadAgent(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.User, string, bool) {
	a, err := s.q.GetUserByHandle(r.Context(), r.PathValue("handle"))
	if err != nil || a.Kind != "agent" || !s.authz.Can(r.Context(), c.Actor, authz.AgentManage, authz.AgentRes(a)) {
		s.notFound(w, r)
		return a, "", false
	}
	base := "/ajustes/agentes/" + a.Handle
	if slug := r.PathValue("org"); slug != "" {
		base = "/orgs/" + slug + "/agentes/" + a.Handle
	}
	return a, base, true
}

func (s *Server) agentVMFor(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, a store.User, base string) (vbase.AgentVM, bool) {
	ctx := r.Context()
	if base == "" {
		base = "/ajustes/agentes/" + a.Handle
		if a.ResponsibleOrgID != nil {
			if o, err := s.q.GetOrg(ctx, *a.ResponsibleOrgID); err == nil {
				base = "/orgs/" + o.Slug + "/agentes/" + a.Handle
			}
		}
	}
	crumbs := []vbase.Crumb{{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, {Label: textos.ComunAgentes.T(ctx), Href: "/ajustes/agentes"}, {Label: a.Handle}}
	a.HaltReason, a.PauseReason = claves.Redact(a.HaltReason), claves.Redact(a.PauseReason)
	vm := vbase.AgentVM{Agent: a, Base: base, Hours: s.agentHoursSummary(ctx, a.ID), Trunks: s.agentTrunksSummary(ctx, a.ID),
		Queue: s.agentQueueRulesSummary(ctx, a.ID)}
	switch {
	case a.ResponsibleOrgID != nil:
		o, err := s.q.GetOrg(ctx, *a.ResponsibleOrgID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerResponsable.T(r.Context()), auth.Mensaje(r.Context(), err))
			return vm, false
		}
		vm.Org, vm.Resp = &o, textos.CuentasEntrarLaOrganizacion.T(ctx, o.Name)
		vm.OrgBound = s.orgBound(ctx, a)
		vm.PhotoHash = s.photosNow(ctx)[strings.ToLower(a.Handle)].Hash
		crumbs = []vbase.Crumb{{Label: textos.ComunOrganizaciones.T(ctx), Href: "/orgs"}, {Label: o.Name, Href: "/orgs/" + o.Slug}, {Label: textos.ComunAgentes.T(ctx), Href: "/orgs/" + o.Slug + "/agentes"}, {Label: a.Handle}}
	case a.ResponsibleUserID != nil:
		vm.Resp = textos.CuentasEntrarTuMayuscula.T(ctx)
		if *a.ResponsibleUserID != u.ID {
			if ru, err := s.q.GetUser(ctx, *a.ResponsibleUserID); err == nil {
				vm.Resp = "@" + ru.Handle
			}
		}
	}
	vm.Page = s.pageFor(w, r, u, textos.CuentasEntrarAgenteDe.T(ctx, a.Handle), "ajustes", crumbs...)
	s.agentTransferState(ctx, u, &vm)
	if a.PausedBy != nil {
		if by, err := s.q.GetUser(ctx, *a.PausedBy); err == nil {
			vm.PausedBy = by.Handle
		}
	}
	access, err := s.q.ListProjectAccessOfUser(ctx, &a.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerAccesosAgente.T(r.Context()), auth.Mensaje(r.Context(), err))
		return vm, false
	}
	for _, ac := range access {
		vm.Access = append(vm.Access, vbase.AgentRoleRow{Project: ui.FullName(ac.OrgSlug, ac.ProjectSlug), Href: "/" + ac.OrgSlug + "/" + ac.ProjectSlug, Role: authz.Role(ac.Role), Via: ac.Via})
	}
	tv, err := s.tokensVM(w, r, u, c, a, base+"/tokens", vm.Page)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinLeerTokensAgente.T(r.Context()), auth.Mensaje(r.Context(), err))
		return vm, false
	}
	vm.Tokens = tv
	vm.Limits = s.agentLimitsVM(ctx, a)
	if a.DisabledAt.Valid {
		vm.Left = s.leftBehind(ctx, c.Actor, leftQuery{Accounts: []uuid.UUID{a.ID}, Sending: true})[a.ID]
	}
	s.conexionDeAgente(r, u, c, a, &vm)
	return vm, true
}

func (s *Server) agentView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	vm, ok := s.agentVMFor(w, r, u, c, a, base)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.AgentPage(vm))
}

func (s *Server) agentSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.UpdateAgent(r.Context(), c, a, profileInput(r, "nombre"))
	s.finish(w, r, base, err, textos.CuentasEntrarPerfilAgenteGuardado.T(r.Context()))
}

func (s *Server) agentToggle(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	off := formVal(r, "estado") == "desactivar"
	msg := textos.CuentasEntrarAgenteReactivado.T(r.Context())
	if off {
		msg = textos.CuentasEntrarAgenteDesactivado.T(r.Context())
	}
	s.finish(w, r, base, s.accounts.SetAgentDisabled(r.Context(), c, a, off), msg)
}

func (s *Server) agentTokenCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	in := parseTokenForm(r)
	in.Owner = a
	raw, tok, err := s.tokens.Create(r.Context(), c, in)
	if err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	s.showTokenSecret(w, r, u, c, a, raw, tok.Name, base)
}

func (s *Server) agentTokenRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	_, base, ok := s.loadAgent(w, r, c)
	id, err := uuid.Parse(r.PathValue("id"))
	if !ok || err != nil {
		if ok {
			s.notFound(w, r)
		}
		return
	}
	s.finish(w, r, base, s.tokens.Revoke(r.Context(), c, id), textos.CuentasEntrarTokenRevocado.T(r.Context()))
}

func (s *Server) agentTokenRotate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	id, err := uuid.Parse(r.PathValue("id"))
	if !ok || err != nil {
		if ok {
			s.notFound(w, r)
		}
		return
	}
	raw, tok, err := s.tokens.Rotate(r.Context(), c, id, 0)
	if err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	s.showTokenSecret(w, r, u, c, a, raw, tok.Name, base)
}

// ---- entrada social ----

// linkState marca el state de una ceremonia de «Vincular». Solo decide adónde se vuelve y qué se dice si no sale, también con
// la ceremonia ya vencida; a qué cuenta se vincula lo dice la ceremonia. El punto no sale en un state al azar (base64url).
const linkState = "v."

// linkReturn dice si este retorno viene de «Vincular» y hay sesión abierta.
func (s *Server) linkReturn(r *http.Request) (store.User, bool) {
	if !strings.HasPrefix(r.URL.Query().Get("state"), linkState) {
		return store.User{}, false
	}
	return s.currentUser(r)
}

// returnedAgain atiende el retorno que llega sin ceremonia y ya había salido bien (recargado o pedido dos veces).
func (s *Server) returnedAgain(w http.ResponseWriter, r *http.Request, p social.Provider) bool {
	if r.URL.Query().Get("code") == "" {
		return false
	}
	u, linking := s.linkReturn(r)
	if !linking {
		return s.alreadyIn(w, r)
	}
	ids, err := s.q.ListIdentities(r.Context(), u.ID)
	if err != nil || !slices.ContainsFunc(ids, func(i store.Identity) bool { return i.Provider == p.Name() }) {
		return false
	}
	noStore(w)
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	http.Redirect(w, r, "/ajustes/seguridad", http.StatusSeeOther)
	return true
}

func (s *Server) providerOr404(w http.ResponseWriter, r *http.Request) (social.Provider, bool) {
	p, ok := s.social.Get(r.PathValue("provider"))
	if !ok {
		s.notFound(w, r)
	}
	return p, ok
}

func (s *Server) beginSocial(w http.ResponseWriter, r *http.Request, p social.Provider, link *uuid.UUID, invitation string) {
	st := social.NewState()
	if link != nil {
		st.State = linkState + st.State
		st.Reauth = true // que el proveedor pregunte qué cuenta vincular, no que tome la que tenga abierta
	}
	id, err := s.auth.BeginOAuth(r.Context(), auth.OAuthData{Provider: p.Name(), State: st.State, Nonce: st.Nonce, Verifier: st.Verifier, LinkUser: link, Invitation: invitation})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEntrarSinEmpezar.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	to, err := p.AuthURL(r.Context(), social.RedirectURL(s.cfg.BaseURL, p.Name()), st)
	if err != nil {
		s.fail(w, r, http.StatusBadGateway, textos.CuentasEntrarSinHablarCon.T(r.Context(), p.Label()), auth.Mensaje(r.Context(), err))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 10*time.Minute)
	s.sendOut(w, r, to, textos.CuentasEntrarTeLlevamos.T(r.Context(), p.Label()))
}

// socialAsk no empieza nada: un enlace (de un correo o de otra web) no puede abrir sesión ni crear una cuenta. La ceremonia la
// empieza el botón, que envía un formulario desde jighub.
func (s *Server) socialAsk(w http.ResponseWriter, r *http.Request) {
	p, ok := s.providerOr404(w, r)
	if !ok {
		return
	}
	vm := vcuentas.SocialAskVM{AuthPage: vbase.AuthPage{Title: textos.CuentasEntrarCon.T(r.Context(), p.Label()), Origin: s.origin, Terms: s.terms()},
		Creates: s.signupPolicy(r.Context()) == auth.SignupOpen}
	for _, l := range s.providerLinks("") {
		if l.Name == p.Name() {
			vm.Provider = l
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vtrabajo.SocialAskPage(vm))
}

func (s *Server) socialStart(w http.ResponseWriter, r *http.Request) {
	p, ok := s.providerOr404(w, r)
	if !ok {
		return
	}
	if s.entryLimited(w, r) {
		return
	}
	invitation := r.PathValue("token") // solo en /invitacion/{token}/con/{provider}
	if invitation != "" {
		s.rememberReturn(w, "/invitacion/"+vbase.Escape(invitation)) // al volver del proveedor, a aceptar
	}
	s.beginSocial(w, r, p, nil, invitation)
}

func (s *Server) socialLink(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	p, ok := s.providerOr404(w, r)
	if !ok || !s.confirmedFor(w, r, u, "/ajustes/seguridad") { // lo que sigue sale del sitio: no hay envío que guardar
		return
	}
	s.beginSocial(w, r, p, &u.ID, "")
}

// loginFailed registra una entrada fallida y vuelve, con el motivo, a la pantalla desde la que se empezó: entryPage, o
// Entrar y seguridad si se estaba vinculando.
func (s *Server) loginFailed(w http.ResponseWriter, r *http.Request, provider string, why error) {
	s.audit.Log(r.Context(), audit.Event{Action: audit.LoginFailed, ResourceKind: "auth", ResourceID: provider, Result: audit.Denied, IP: clientIP(r), ActorKind: "person",
		Detail: map[string]any{"motivo": why.Error()}})
	to, msg, generic := entryPage(r), auth.Mensaje(r.Context(), why), textos.CuentasEntrarSinCompletarCon
	if _, linking := s.linkReturn(r); linking {
		to, generic = "/ajustes/seguridad", textos.CuentasEntrarSinVincular
	}
	if !isUserFacing(why) {
		msg = generic.T(r.Context(), provider)
	}
	s.avisoSet(w, "peligro", msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) socialCallback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.providerOr404(w, r)
	if !ok {
		return
	}
	if s.entryLimited(w, r) {
		return
	}
	ctx := r.Context()
	id, err := s.ceremonyID(r)
	if err != nil {
		if !s.returnedAgain(w, r, p) {
			s.loginFailed(w, r, p.Label(), err)
		}
		return
	}
	d, err := s.auth.TakeOAuth(ctx, id)
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	if err == nil && d.Confirm != nil { // «confirma que eres tú»: ni entra ni vincula
		s.socialConfirm(w, r, p, d)
		return
	}
	q := r.URL.Query()
	if err != nil && s.returnedAgain(w, r, p) {
		return
	}
	switch {
	case err != nil:
		s.loginFailed(w, r, p.Label(), err)
		return
	case d.Provider != p.Name() || d.State == "" || q.Get("state") != d.State:
		s.loginFailed(w, r, p.Label(), errString(textos.CuentasEntrarState.T(r.Context())))
		return
	case q.Get("error") != "":
		to, msg := entryPage(r), textos.CuentasEntrarNoAutorizo
		if d.LinkUser != nil {
			to, msg = "/ajustes/seguridad", textos.CuentasEntrarNoSeVinculo
		}
		s.avisoSet(w, "aviso", msg.T(r.Context(), p.Label()))
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	case q.Get("code") == "":
		s.loginFailed(w, r, p.Label(), errString(textos.CuentasEntrarFaltaCodigo.T(r.Context())))
		return
	}
	if d.LinkUser != nil {
		if cu, ok := s.currentUser(r); !ok || cu.ID != *d.LinkUser {
			s.loginFailed(w, r, p.Label(), errString(textos.CuentasEntrarVinculoOtra.T(r.Context())))
			return
		}
	}
	prof, err := p.Profile(ctx, social.RedirectURL(s.cfg.BaseURL, p.Name()), q.Get("code"), social.State{State: d.State, Nonce: d.Nonce, Verifier: d.Verifier})
	if err != nil {
		s.loginFailed(w, r, p.Label(), err)
		return
	}
	out, err := s.auth.LoginWithProfile(ctx, prof, d, auth.SocialOptions{
		Policy: s.cfg.Signup, UserAgent: r.UserAgent(), IP: clientIP(r), NoFirst: true, AllowNew: s.auth.AllowNewAccount,
		OnCreate: func(ctx context.Context, q *store.Queries, u store.User, first bool) error {
			if first { // el primero de la instalación es dueño de su organización
				return q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: s.org.ID, UserID: u.ID, Role: string(authz.RoleOwner)})
			}
			return nil
		},
	})
	if err != nil {
		if d.LinkUser != nil {
			if errors.Is(err, auth.ErrIdentityTaken) { // dice cómo resolverlo
				err = errString(textos.CuentasEntrarEnOtraCuenta.T(r.Context(), p.Label(), prof.Login))
			}
			s.finish(w, r, "/ajustes/seguridad", err, "")
			return
		}
		s.loginFailed(w, r, p.Label(), err)
		return
	}
	if out.Linked {
		s.finish(w, r, "/ajustes/seguridad", nil, textos.CuentasEntrarVinculado.T(r.Context(), p.Label()))
		return
	}
	if out.Pending != uuid.Nil { // la cuenta tiene verificación en dos pasos: sin sesión hasta presentar el código
		s.beginSecondFactorPage(w, r, out.Pending)
		return
	}
	s.startSession(w, out.Token)
	if out.Created {
		s.newAccount(r, out.User, viaSignupProvider)
	}
	if out.Created && !d.Invited() && s.needsOrg(ctx, out.User) {
		s.avisoSet(w, "info", textos.CuentasEntrarCuentaLista.T(r.Context()))
		http.Redirect(w, r, "/orgs", http.StatusSeeOther)
		return
	}
	dest := "/" // que devuelve a lo que se venía a abrir
	if out.Created {
		dest = newAccountDest(r)
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

type errString string

func (e errString) Error() string { return string(e) }
