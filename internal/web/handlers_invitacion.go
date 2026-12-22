package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// providerLinks son los botones de entrada social; invitation, si hay, viaja al proveedor y de vuelta.
func (s *Server) providerLinks(invitation string) []ProviderLink {
	var out []ProviderLink
	for _, p := range s.social.All() {
		href := "/entrar/" + p.Name()
		if invitation != "" {
			href += "?invitacion=" + escape(invitation)
		}
		out = append(out, ProviderLink{Name: p.Name(), Label: p.Label(), Href: href})
	}
	return out
}

func (s *Server) inviteView(w http.ResponseWriter, r *http.Request) {
	s.renderInvite(w, r, http.StatusOK, nil)
}

// Pasos de la invitación para quien no tiene cuenta: las que no son de la administración piden antes demostrar el correo.
const (
	inviteStepEmail   = "correo"
	inviteStepCode    = "codigo"
	inviteStepAccount = "cuenta"

	inviteCodeCookie = "jighub_codigo_invitacion"
)

func (s *Server) renderInvite(w http.ResponseWriter, r *http.Request, status int, with func(*InvitePage)) {
	token := r.PathValue("token")
	inv, org, err := s.accounts.LookupInvitation(r.Context(), token)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Esa invitación ya no sirve", "Las invitaciones valen una vez y vencen a los 7 días. Pídele otra a quien administra la organización.")
		return
	}
	vm := InvitePage{Title: "Invitación a " + org.Name, Token: token, Org: org, Role: authz.Role(inv.Role), Note: inv.Note, Providers: s.providerLinks(token), Origin: s.origin, Terms: s.terms(), Step: inviteStepAccount}
	if u, ok := s.currentUser(r); ok {
		vm.Current = &u
	} else {
		needs, err := s.auth.InvitationNeedsEmail(r.Context(), inv)
		switch {
		case errors.Is(err, auth.ErrInviteClosed), errors.Is(err, auth.ErrFull):
			vm.Closed, vm.Providers, vm.Terms = capitalize(err.Error())+".", nil, ""
		case err != nil:
			s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir la invitación", err.Error())
			return
		case needs:
			noStore(w)
			vm.NeedsEmail, vm.Mail, vm.Step = true, s.accessMail != nil, inviteStepEmail
			if !r.URL.Query().Has("otro") {
				if email, verified, err := s.auth.PendingEmail(r.Context(), inviteProof(r), auth.CodeSignup); err == nil {
					vm.Email, vm.Step = email, inviteStepCode
					if verified {
						vm.Step = inviteStepAccount
					}
				}
			}
		}
	}
	_, vm.Flash = s.avisoTake(w, r)
	if with != nil {
		with(&vm)
	}
	s.render(w, r, status, invitePage(vm))
}

// inviteProof es el código de correo que este navegador pidió desde una invitación.
func inviteProof(r *http.Request) uuid.UUID {
	c, err := r.Cookie(inviteCodeCookie)
	if err != nil {
		return uuid.Nil
	}
	id, _ := uuid.Parse(c.Value)
	return id
}

// inviteMailStep es lo común de pedir y escribir el código: solo para una invitación que pide correo. Si no, a su página, que lo cuenta.
func (s *Server) inviteMailStep(w http.ResponseWriter, r *http.Request) bool {
	inv, _, err := s.accounts.LookupInvitation(r.Context(), r.PathValue("token"))
	needs := false
	if err == nil {
		needs, err = s.auth.InvitationNeedsEmail(r.Context(), inv)
	}
	if err != nil || !needs || s.accessMail == nil {
		http.Redirect(w, r, "/invitacion/"+escape(r.PathValue("token")), http.StatusSeeOther)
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
		s.auth.SetCookie(w, inviteCodeCookie, id.String(), auth.CodeTTL+auth.VerifiedTTL)
		http.Redirect(w, r, "/invitacion/"+escape(r.PathValue("token")), http.StatusSeeOther)
	case http.StatusInternalServerError:
	default:
		s.renderInvite(w, r, status, func(vm *InvitePage) { vm.Step, vm.Email, vm.Error = inviteStepEmail, formVal(r, "email"), problem })
	}
}

func (s *Server) inviteCode(w http.ResponseWriter, r *http.Request) {
	if !s.inviteMailStep(w, r) {
		return
	}
	page := "/invitacion/" + escape(r.PathValue("token"))
	err := s.auth.CheckEmailCode(r.Context(), inviteProof(r), auth.CodeSignup, formVal(r, "codigo"), clientIP(r))
	if reason := auth.DoorReason(err); reason != "" {
		s.rechazo(r, reason)
	}
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrBadCode):
		s.renderInvite(w, r, http.StatusUnprocessableEntity, func(vm *InvitePage) { vm.Error = "Ese código no es correcto. Revisa el último correo que te llegó." })
		return
	case errors.Is(err, auth.ErrThrottled):
		s.renderInvite(w, r, limitStatus(w, r, err, http.StatusTooManyRequests), func(vm *InvitePage) { vm.Error = capitalize(err.Error()) + "." })
		return
	case errors.Is(err, auth.ErrCodeExpired):
		s.auth.SetCookie(w, inviteCodeCookie, "", -1)
		s.avisoSet(w, "aviso", "Ese código ya no sirve: venció o se probó demasiadas veces. Pide otro.")
	default:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar el código", err.Error())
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
	case errors.Is(err, auth.ErrInviteClosed), errors.Is(err, auth.ErrFull), errors.Is(err, auth.ErrNeedProvenEmail):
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
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La petición no se entiende."})
		return
	}
	id, creation, err := s.auth.BeginInvitedRegistration(r.Context(), r.PathValue("token"), req.Handle, req.DisplayName, inviteProof(r))
	if err != nil {
		s.ceremonyFail(w, r, inviteError(w, r, err), err, ceremonyNotStarted)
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
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	user, token, err := s.auth.FinishInvitedRegistration(r.Context(), id, r, clientOf(r), nil)
	if err != nil {
		s.ceremonyFail(w, r, inviteError(w, r, err), err, ceremonyNotDone)
		return
	}
	s.auth.SetCookie(w, inviteCodeCookie, "", -1)
	s.startSession(w, token)
	s.newAccount(r, user, viaSignupInvitation)
	s.writeJSON(w, http.StatusOK, map[string]string{"redirect": newAccountDest(r)})
}

// inviteAccept suma a la cuenta que ya entró a la organización de la invitación.
func (s *Server) inviteAccept(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	token := r.PathValue("token")
	org, err := s.accounts.AcceptInvitation(r.Context(), c, token)
	if err != nil {
		s.finish(w, r, "/invitacion/"+escape(token), err, "")
		return
	}
	s.finish(w, r, "/proyectos", nil, "Ahora eres parte de "+strings.TrimSpace(org.Name)+".")
}
