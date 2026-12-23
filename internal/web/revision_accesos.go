package web

// Revisión periódica de accesos (internal/accounts/revision_accesos.go): lo que lleva tiempo sin usarse, con confirmación.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/accesos/revision", s.acct(s.accessReviewPage))
		g.HandleFunc("POST /orgs/{org}/accesos/revision", s.acct(s.accessReviewRemove))
		g.HandleFunc("POST /orgs/{org}/accesos/recordatorio", s.acct(s.accessReviewReminder))
	})
	auditLabels[audit.AccessReviewApplied] = "Retiró accesos sin usar desde la revisión"
	auditLabels[audit.AccessReminderToggle] = "Cambió el recordatorio de revisión de accesos"
	machinePermLabel["org.access.review"] = "retirar accesos sin usar"
}

// AccessReviewVM es la página de revisión. Selected son los elegidos, a falta de confirmar; Results, lo que pasó.
type AccessReviewVM struct {
	OrgVM
	Review   accounts.AccessReview
	Selected []accounts.ReviewItem
	Results  []accounts.ReviewResult
}

func (s *Server) reviewTools() accounts.ReviewTools {
	var t accounts.ReviewTools
	if s.tokens != nil {
		t.AgentToken = func(ctx context.Context, c accounts.Caller, _ store.Organization, id uuid.UUID) error {
			return s.tokens.Revoke(ctx, c, id)
		}
	}
	if s.oauth != nil {
		t.App = func(ctx context.Context, c accounts.Caller, org store.Organization, id uuid.UUID) error {
			return s.oauth.UninstallOrg(ctx, c, org.ID, id)
		}
	}
	if s.runners != nil {
		t.Runner = func(ctx context.Context, c accounts.Caller, _ store.Organization, id uuid.UUID) error {
			_, _, err := s.runners.Revoke(ctx, c, id)
			return err
		}
	}
	return t
}

// loadAccessReview arma la página; ok falso: ya se contestó.
func (s *Server) loadAccessReview(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, days string) (AccessReviewVM, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return AccessReviewVM{}, false
	}
	n, _ := strconv.Atoi(days)
	review, err := s.accounts.Review(r.Context(), c, org, n, s.reviewTools())
	if err != nil {
		if msg, shown := s.accessPageError(w, r, err); shown {
			s.fail(w, r, http.StatusBadRequest, "No pudimos armar la revisión", msg)
		}
		return AccessReviewVM{}, false
	}
	return AccessReviewVM{OrgVM: s.orgBase(w, r, u, c, org, role, "accesos", "Revisión de accesos"), Review: review}, true
}

func (s *Server) accessReviewPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, ok := s.loadAccessReview(w, r, u, c, r.URL.Query().Get("dias"))
	if !ok {
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, accessReviewView(vm))
}

// accessReviewRemove pide primero confirmación, enseñando lo elegido, y con confirmar=si retira.
func (s *Server) accessReviewRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	days := r.PostFormValue("dias")
	vm, ok := s.loadAccessReview(w, r, u, c, days)
	if !ok {
		return
	}
	keys := r.PostForm["clave"]
	back := "/orgs/" + vm.Org.Slug + "/accesos/revision?dias=" + strconv.Itoa(vm.Review.Days)
	if len(keys) == 0 {
		s.finish(w, r, back, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Elige qué retirar."}, "")
		return
	}
	noStore(w)
	if r.PostFormValue("confirmar") != "si" {
		wanted := map[string]bool{}
		for _, k := range keys {
			wanted[k] = true
		}
		for _, it := range vm.Review.Items() {
			if wanted[it.Key] && it.Blocked == "" {
				vm.Selected = append(vm.Selected, it)
			}
		}
		if len(vm.Selected) == 0 {
			s.finish(w, r, back, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Nada de lo elegido se puede retirar ya."}, "")
			return
		}
		s.render(w, r, http.StatusOK, accessReviewConfirmView(vm))
		return
	}
	results, err := s.accounts.RemoveUnused(r.Context(), c, vm.Org, vm.Review.Days, keys, true, s.reviewTools())
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	// La lista se vuelve a leer: lo retirado ya no sale.
	if vm.Review, err = s.accounts.Review(r.Context(), c, vm.Org, vm.Review.Days, s.reviewTools()); err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	vm.Results = results
	s.render(w, r, http.StatusOK, accessReviewView(vm))
}

func (s *Server) accessReviewReminder(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := r.PostFormValue("activo") == "si"
	msg := "Recordatorio apagado."
	if on {
		msg = "Recordatorio encendido."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/accesos/revision", s.accounts.SetAccessReminder(r.Context(), c, org, on), msg)
}

func reviewLastUse(it accounts.ReviewItem) string {
	if it.LastUsed == nil {
		return "Sin uso anotado"
	}
	return it.LastUsed.UTC().Format(accounts.AccessDateLayout)
}

func reviewGiven(it accounts.ReviewItem) string {
	if it.Since == nil {
		return ""
	}
	return it.Since.UTC().Format(accounts.AccessDateLayout)
}

func reviewWhat(it accounts.ReviewItem) string {
	if l, ok := credentialLabels[it.Kind]; ok {
		return l
	}
	if it.Agent {
		return "Agente, " + it.Role
	}
	return "Persona, " + it.Role
}

func reviewName(it accounts.ReviewItem) string {
	if _, credential := credentialLabels[it.Kind]; !credential {
		return "@" + it.Account
	}
	if it.Account != "" {
		return it.Name + " (@" + it.Account + ")"
	}
	return it.Name
}
