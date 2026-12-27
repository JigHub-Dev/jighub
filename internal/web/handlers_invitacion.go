package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// providerLinks son los botones de entrada social; invitation, si hay, es el secreto del enlace abierto y viaja en la ruta, con
// la misma protección que la de su página.
func (s *Server) providerLinks(invitation string) []vbase.ProviderLink {
	var out []vbase.ProviderLink
	for _, p := range s.social.All() {
		href := "/entrar/" + p.Name()
		if invitation != "" {
			href = "/invitacion/" + vbase.Escape(invitation) + "/con/" + p.Name()
		}
		out = append(out, vbase.ProviderLink{Name: p.Name(), Label: p.Label(), Href: href})
	}
	return out
}

// secretPage son las rutas de un enlace de invitación, que llevan su secreto en la dirección: ni se guardan ni salen como
// Referer (strict-origin y no no-referrer: esa dejaría los envíos sin Origin).
func secretPage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		w.Header().Set("Referrer-Policy", "strict-origin")
		h(w, r)
	}
}

// inviteGone es lo mismo para todo enlace que no vale, exista o no: solo cambia con o sin sesión, para decir por dónde se sale.
func (s *Server) inviteGone(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := textos.CuentasEmpresaInvitaYaSinSesion.T(ctx)
	if _, logged := s.currentUser(r); logged {
		out = textos.CuentasEmpresaInvitaYaConSesion.T(ctx)
	}
	s.fail(w, r, http.StatusNotFound, textos.CuentasEmpresaInvitaNoSirve.T(ctx), textos.CuentasEmpresaInvitaNoSirveCausa.T(ctx)+" "+
		out+" "+textos.CuentasEmpresaInvitaPideOtro.T(ctx))
}

// accessMsg es el aviso de quien acaba de recibir acceso a un proyecto: con un rol que entra cambios, cierra con dónde se
// aprende a traerlo y trabajar en él.
func accessMsg(msg, base string, role authz.Role) string {
	if role.AtLeast(authz.RoleContributor) {
		msg += ui.FlashLinkSep + base + "/primeros-pasos"
	}
	return msg
}

func (s *Server) inviteView(w http.ResponseWriter, r *http.Request) {
	s.renderInvite(w, r, http.StatusOK, nil)
}

func (s *Server) renderInvite(w http.ResponseWriter, r *http.Request, status int, with func(*vcuentas.InvitePage)) {
	token := r.PathValue("token")
	u, logged := s.currentUser(r)
	var viewer uuid.UUID
	if logged {
		viewer = u.ID
	}
	link, err := s.accounts.LookupInvitation(r.Context(), token, viewer)
	switch {
	case accounts.KindOf(err) == accounts.KindNotFound:
		s.inviteGone(w, r)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaInvitaNoAbierta.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	inv, org := link.Inv, link.Org
	vm := vcuentas.InvitePage{Title: textos.CuentasEmpresaInvitaTitulo.T(r.Context(), org.Name), Token: token, Org: org, Project: link.Project, Inviter: link.Inviter, Role: authz.Role(inv.Role),
		Note: inv.Note, Providers: s.providerLinks(token), Origin: s.origin, Terms: s.terms(), Step: vcuentas.InviteStepAccount}
	vm.AccessUntil, _ = accessDayIn(r.Context(), inv.AccessExpiresAt)
	if link.Project != nil {
		vm.Title = textos.CuentasEmpresaInvitaTitulo.T(r.Context(), link.Project.Name)
	}
	if logged {
		vm.Current = &u
		if vm.Held, err = s.heldRole(r.Context(), link, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaInvitaNoAbierta.T(r.Context()), auth.Mensaje(r.Context(), err))
			return
		}
	} else {
		// «Entrar» vuelve aquí por una galleta, no por la dirección.
		s.rememberReturn(w, "/invitacion/"+vbase.Escape(token))
		needs, err := s.auth.InvitationNeedsEmail(r.Context(), inv)
		switch {
		case errors.Is(err, auth.ErrInviteClosed), errors.Is(err, auth.ErrFull):
			vm.Closed, vm.Providers, vm.Terms = vbase.Capitalize(auth.Mensaje(r.Context(), err))+".", nil, ""
		case err != nil:
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaInvitaNoAbierta.T(r.Context()), auth.Mensaje(r.Context(), err))
			return
		case needs:
			vm.NeedsEmail, vm.Mail, vm.Step = true, s.accessMail != nil, vcuentas.InviteStepEmail
			if !r.URL.Query().Has("otro") {
				if email, verified, err := s.auth.PendingEmail(r.Context(), inviteProof(r), auth.CodeSignup); err == nil {
					vm.Email, vm.Step = email, vcuentas.InviteStepCode
					if verified {
						vm.Step = vcuentas.InviteStepAccount
					}
				}
			}
		}
	}
	_, vm.Flash = s.avisoTake(w, r)
	if with != nil {
		with(&vm)
	}
	s.render(w, r, status, vcuentas.InvitePageV(vm))
}

// heldRole es el rol que la cuenta ya tiene y hace que aceptar no le dé nada: cualquiera en la organización, o en el proyecto
// uno directo igual o mayor. Vacío, puede aceptar.
func (s *Server) heldRole(ctx context.Context, l accounts.Link, user uuid.UUID) (authz.Role, error) {
	var role string
	var err error
	if l.Project == nil {
		role, err = s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: l.Org.ID, UserID: user})
	} else {
		role, err = s.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: l.Project.ID, Member: user})
		if err == nil && !authz.Role(role).AtLeast(authz.Role(l.Inv.Role)) {
			return authz.RoleNone, nil
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return authz.RoleNone, nil
	}
	return authz.Role(role), err
}

// inviteProof es el código de correo que este navegador pidió desde una invitación.
func inviteProof(r *http.Request) uuid.UUID {
	c, err := r.Cookie(vcuentas.InviteCodeCookie)
	if err != nil {
		return uuid.Nil
	}
	id, _ := uuid.Parse(c.Value)
	return id
}

// inviteMailStep es lo común de pedir y escribir el código: solo para una invitación que pide correo. Si no, a su página, que lo cuenta.
func (s *Server) inviteMailStep(w http.ResponseWriter, r *http.Request) bool {
	link, err := s.accounts.LookupInvitation(r.Context(), r.PathValue("token"), uuid.Nil)
	needs := false
	if err == nil {
		needs, err = s.auth.InvitationNeedsEmail(r.Context(), link.Inv)
	}
	if err != nil || !needs || s.accessMail == nil {
		http.Redirect(w, r, "/invitacion/"+vbase.Escape(r.PathValue("token")), http.StatusSeeOther)
		return false
	}
	return s.formOrFail(w, r)
}

func (s *Server) inviteEmail(w http.ResponseWriter, r *http.Request) {
	if !s.inviteMailStep(w, r) {
		return
	}
	id, status, problem, _ := s.requestCode(w, r, auth.CodeSignup)
	switch status {
	case 0:
		s.auth.SetCookie(w, vcuentas.InviteCodeCookie, id.String(), auth.CodeTTL+auth.VerifiedTTL)
		http.Redirect(w, r, "/invitacion/"+vbase.Escape(r.PathValue("token")), http.StatusSeeOther)
	case http.StatusInternalServerError:
	default:
		s.renderInvite(w, r, status, func(vm *vcuentas.InvitePage) {
			vm.Step, vm.Email, vm.Error = vcuentas.InviteStepEmail, formVal(r, "email"), problem
		})
	}
}

func (s *Server) inviteCode(w http.ResponseWriter, r *http.Request) {
	if !s.inviteMailStep(w, r) {
		return
	}
	page := "/invitacion/" + vbase.Escape(r.PathValue("token"))
	err := s.auth.CheckEmailCode(r.Context(), inviteProof(r), auth.CodeSignup, formVal(r, "codigo"), clientIP(r))
	if reason := auth.DoorReason(err); reason != "" {
		s.rechazo(r, reason)
	}
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrBadCode):
		s.renderInvite(w, r, http.StatusUnprocessableEntity, func(vm *vcuentas.InvitePage) {
			vm.Error = textos.CuentasEmpresaInvitaCodigoMalo.T(r.Context())
		})
		return
	case errors.Is(err, auth.ErrThrottled):
		s.renderInvite(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), func(vm *vcuentas.InvitePage) { vm.Error = vbase.Capitalize(auth.Mensaje(r.Context(), err)) + "." })
		return
	case errors.Is(err, auth.ErrCodeExpired):
		s.auth.SetCookie(w, vcuentas.InviteCodeCookie, "", -1)
		s.avisoSet(w, "aviso", textos.CuentasEmpresaInvitaCodigoMuerto.T(r.Context()))
	default:
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaInvitaNoComprobado.T(r.Context()), auth.Mensaje(r.Context(), err))
		return
	}
	http.Redirect(w, r, page, http.StatusSeeOther)
}

// inviteError es el estado HTTP de un alta con invitación que no pasó.
func inviteError(w http.ResponseWriter, r *http.Request, err error) int {
	switch {
	case errors.Is(err, auth.ErrHandleUnavailable):
		return http.StatusConflict
	case errors.Is(err, auth.ErrDayFull):
		return limitStatus(w, r, err, http.StatusTooManyRequests)
	case errors.Is(err, auth.ErrInviteClosed), errors.Is(err, auth.ErrFull), errors.Is(err, auth.ErrNeedProvenEmail), errors.Is(err, auth.ErrDomainNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, auth.ErrThrottled):
		return limitStatus(w, r, err, http.StatusTooManyRequests)
	}
	return http.StatusBadRequest
}

type inviteBeginRequest struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
}

func (s *Server) inviteBegin(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	var req inviteBeginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CuentasEmpresaInvitaNoEntendida.T(r.Context())})
		return
	}
	id, creation, err := s.auth.BeginInvitedRegistration(r.Context(), r.PathValue("token"), req.Handle, req.DisplayName, inviteProof(r), clientIP(r))
	if err != nil {
		s.ceremonyFail(w, r, inviteError(w, r, err), err, textos.CuentasEntrarPasskeySinEmpezar.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, auth.CeremonyCookie, id.String(), 5*time.Minute)
	s.writeJSON(w, http.StatusOK, creation)
}

func (s *Server) inviteFinish(w http.ResponseWriter, r *http.Request) {
	if s.rateLimited(w, r) {
		return
	}
	id, err := s.ceremonyID(r)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": auth.Mensaje(r.Context(), err)})
		return
	}
	user, token, err := s.auth.FinishInvitedRegistration(r.Context(), id, r, clientOf(r), nil)
	if err != nil {
		s.ceremonyFail(w, r, inviteError(w, r, err), err, textos.CuentasEntrarPasskeySinTerminar.T(r.Context()))
		return
	}
	s.auth.SetCookie(w, vcuentas.InviteCodeCookie, "", -1)
	s.startSession(w, token)
	s.newAccount(r, user, viaSignupInvitation)
	s.setReturnCookie(w, "", -1)
	// La cuenta existe y el enlace es suyo, pero no tiene nada hasta que lo acepte.
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": "/invitacion/" + vbase.Escape(r.PathValue("token"))})
}

// inviteAccept es el «Aceptar» de quien ya entró: lo único que da lo que ofrece el enlace.
func (s *Server) inviteAccept(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	token := r.PathValue("token")
	link, err := s.accounts.AcceptInvitation(r.Context(), c, token)
	switch {
	case accounts.KindOf(err) == accounts.KindNotFound:
		s.inviteGone(w, r)
	case err != nil:
		s.finish(w, r, "/invitacion/"+vbase.Escape(token), err, "")
	case link.Project != nil:
		base := vbase.ProjectRef{Org: link.Org, Project: *link.Project}.Base()
		s.finish(w, r, base+"/", nil, accessMsg(textos.CuentasEmpresaInvitaAccesoA.T(r.Context(), link.Project.Name), base, authz.Role(link.Inv.Role)))
	default:
		s.finish(w, r, "/proyectos", nil, textos.CuentasEmpresaInvitaParte.T(r.Context(), strings.TrimSpace(link.Org.Name)))
	}
}
