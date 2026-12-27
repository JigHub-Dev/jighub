package web

// «Con los marcados» de la lista de miembros: cambiar el rol, quitarlos, o sumarlos a un equipo y sacarlos de él
// (internal/accounts/miembros_lote.go). Solo en la web. Quitar en bloque pide confirmar quién eres.

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/miembros/lote", s.acct(s.orgMembersBulk))
	})
}

// membersBulkReasons es cuántas cuentas sin cambiar se nombran en el aviso (viaja en una cookie).
const membersBulkReasons = 5

func (s *Server) orgMembersBulk(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	back := "/orgs/" + org.Slug + "/miembros"
	var ids []uuid.UUID
	for _, v := range r.PostForm["cuenta"] {
		if id, err := uuid.Parse(v); err == nil {
			ids = append(ids, id)
		}
	}
	ctx := r.Context()
	what, arg, _ := strings.Cut(formVal(r, "accion"), ":")
	var res accounts.BulkResult
	var err error
	done := textos.OrgDDoneChanged.T(ctx)
	switch what {
	case "rol":
		res, err = s.accounts.BulkMemberRole(ctx, c, org, ids, authz.Role(arg))
	case "quitar":
		if formVal(r, "seguro") != "si" {
			s.avisoSet(w, "aviso", textos.OrgDConfirmBulkRemove.T(ctx))
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		if !s.requireConfirmed(w, r, u) {
			return
		}
		res, err = s.accounts.BulkRemoveMembers(ctx, c, org, ids)
		done = textos.OrgDDoneRemoved.T(ctx)
	case "sumar", "sacar":
		team, perr := uuid.Parse(arg)
		if perr != nil {
			s.notFound(w, r)
			return
		}
		res, err = s.accounts.BulkTeamMembers(ctx, c, org, team, ids, what == "sumar")
		done = textos.OrgDDoneToTeam.T(ctx)
		if what == "sacar" {
			done = textos.OrgDDoneFromTeam.T(ctx)
		}
	default:
		err = &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.OrgDChooseBulkAction.T(ctx)}
	}
	if err != nil {
		s.bulkFailed(w, r, back, done, res, err)
		return
	}
	msg, kind := membersBulkMessage(ctx, done, "@", res), "ok"
	if len(res.Skipped) > 0 {
		kind = "aviso"
	}
	if what != "quitar" {
		msg += s.tokensInherit(ctx, nil, res.Done...)
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// bulkFailed contesta un cambio en bloque que se cortó: si ya había cambiado cuentas, el aviso dice cuántas.
func (s *Server) bulkFailed(w http.ResponseWriter, r *http.Request, back, done string, res accounts.BulkResult, err error) {
	if len(res.Done) == 0 {
		s.finish(w, r, back, err, "")
		return
	}
	ctx := r.Context()
	why := accounts.Mensaje(ctx, err)
	if !isUserFacing(err) {
		why = messageFor(ctx, err, textos.OrgDRestFailed.T(ctx))
	}
	s.avisoSet(w, "peligro", textos.OrgDBeforeFailure.T(ctx, done, len(res.Done), why))
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// bulkMessage es membersBulkMessage en español.
func bulkMessage(done, mark string, res accounts.BulkResult) string {
	return membersBulkMessage(textos.EntregaAES(), done, mark, res)
}

// membersBulkMessage: mark es lo que va delante de cada nombre sin cambiar ("@" en las cuentas).
func membersBulkMessage(ctx context.Context, done, mark string, res accounts.BulkResult) string {
	msg := textos.OrgDBulkCount.T(ctx, done, len(res.Done))
	if len(res.Skipped) == 0 {
		return msg
	}
	msg += textos.OrgDBulkSkipped.T(ctx, len(res.Skipped))
	for i, x := range res.Skipped {
		if i == membersBulkReasons {
			msg += textos.OrgDBulkMore.T(ctx, len(res.Skipped)-membersBulkReasons)
			break
		}
		msg += " " + mark + x.Handle + ": " + strings.TrimSuffix(x.WhyIn(ctx), ".") + "."
	}
	return msg
}
