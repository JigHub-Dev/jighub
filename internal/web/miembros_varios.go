package web

// Sumar (o invitar) a varias cuentas que ya existen de una vez. Es la suma de una en una repetida: los mismos permisos, topes,
// cuotas, invitaciones y avisos; no se manda nada que la suma de una no mande. Nunca nombra dueños.

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/miembros/varios", s.acct(s.orgMembersAddMany))
	})
}

// maxAddMany es cuántos nombres van de una vez.
const maxAddMany = 100

// handleList parte lo pegado en nombres de usuario: separados por espacios, líneas, comas o punto y coma, con o sin @.
func handleList(s string) []string {
	var out []string
	for _, h := range strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
		h = strings.ToLower(strings.TrimPrefix(h, "@"))
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

func (s *Server) orgMembersAddMany(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	back := "/orgs/" + org.Slug + "/miembros"
	handles, role := handleList(r.PostFormValue("usuarios")), authz.Role(formVal(r, "rol"))
	var err error
	switch {
	case !s.authz.Can(ctx, c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID)):
		err = &accounts.Error{Kind: accounts.KindForbidden, Msg: textos.OrgDOnlyOwnerAdds.T(ctx)}
	case !role.Valid() || role == authz.RoleOwner:
		err = &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.OrgDChooseNonOwner.T(ctx)}
	case len(handles) == 0:
		err = &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.OrgDNeedUsername.T(ctx)}
	case len(handles) > maxAddMany:
		err = &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.OrgDMaxHundred.T(ctx)}
	}
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	var res accounts.BulkResult
	done := textos.OrgDDoneAdded.T(ctx)
	if s.invitesAccepted() {
		done = textos.OrgDDoneInvited.T(ctx)
	}
	for i, handle := range handles {
		target, _ := s.q.GetUserByHandle(ctx, handle)
		_, err := s.addOrgMember(r, u, c, org, target.ID, handle, role)
		var ae *accounts.Error
		switch {
		case err == nil:
			res.Done = append(res.Done, target.ID)
			continue
		case !errors.As(err, &ae):
			s.bulkFailed(w, r, back, done, res, err)
			return
		}
		res.Skipped = append(res.Skipped, accounts.BulkSkip{Handle: handle, Why: accounts.Mensaje(ctx, ae)})
		// Sin sitio o sin cupo de invitaciones, los que siguen tampoco caben.
		if ae.Kind == accounts.KindQuota || ae.Kind == accounts.KindRate {
			for _, rest := range handles[i+1:] {
				res.Skipped = append(res.Skipped, accounts.BulkSkip{Handle: rest, Why: textos.OrgDNotTried.T(ctx)})
			}
			break
		}
	}
	kind := "ok"
	if len(res.Skipped) > 0 {
		kind = "aviso"
	}
	s.avisoSet(w, kind, membersBulkMessage(ctx, done, "@", res)+s.tokensInherit(ctx, nil, res.Done...))
	http.Redirect(w, r, back, http.StatusSeeOther)
}
