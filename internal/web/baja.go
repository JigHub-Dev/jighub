package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Ajustes → Tus datos → Borrar la cuenta (internal/accounts/baja.go). Ver qué pasará no pide nada; enviarlo pide «confirma
// que eres tú» y escribir el nombre de usuario.

const closeAccountPath = "/ajustes/borrar"

func init() {
	vbase.AuditLabels[audit.AccountDeleted] = textos.CuentasDatosAuditBorroCuenta.En(idioma.ES)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+closeAccountPath, s.acct(s.whenClosingOpen(s.closeAccountPage)))
		g.HandleFunc("POST "+closeAccountPath, s.acct(s.whenClosingOpen(s.fresh(s.closeAccountPost))))
	})
}

func (s *Server) whenClosingOpen(next func(http.ResponseWriter, *http.Request, store.User, accounts.Caller)) func(http.ResponseWriter, *http.Request, store.User, accounts.Caller) {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if vbase.ClosingOpen {
			next(w, r, u, c)
			return
		}
		status := http.StatusOK
		if r.Method != http.MethodGet {
			status = http.StatusServiceUnavailable
		}
		page := s.closingChrome(w, r, u)
		s.render(w, r, status, vcuentas.ClosingOffPage(page, s.cfg.AbuseContact))
	}
}

func (s *Server) closingChrome(w http.ResponseWriter, r *http.Request, u store.User) vbase.Page {
	ctx := r.Context()
	title := textos.CuentasDatosBorrarLaCuenta.T(ctx)
	return s.pageFor(w, r, u, title, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"},
		vbase.Crumb{Label: textos.CuentasDatosTusDatos.T(ctx), Href: myDataPath}, vbase.Crumb{Label: title})
}

func (s *Server) closeAccountPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	plan, err := s.accounts.PlanClosing(r.Context(), c, s.org.ID)
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudo preparar el borrado de la cuenta", "usuario", u.Handle, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerCuenta.T(r.Context()), textos.CuentasDatosFalloNuestro.T(r.Context()))
		return
	}
	noStore(w)
	vm := vcuentas.ClosingVM{Page: s.closingChrome(w, r, u), Plan: plan, JigIDs: map[uuid.UUID]string{}}
	for _, pr := range plan.Projects {
		vm.JigIDs[pr.Project.ID] = s.seenJigID(rls.WithOrg(r.Context(), pr.Project.OrgID), pr.Project)
	}
	s.render(w, r, http.StatusOK, vcuentas.CloseAccountPage(vm))
}

func (s *Server) closeAccountPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in := accounts.ClosingInput{Typed: formVal(r, "nombre"), Delete: map[uuid.UUID]bool{}, InstanceOrg: s.org.ID}
	for _, v := range r.PostForm["proyecto"] {
		if id, err := uuid.Parse(v); err == nil {
			in.Delete[id] = true
		}
	}
	// Qué quedó de cada proyecto borrado, con las mismas palabras que al borrarlo desde sus ajustes: la página final lo dice.
	var deleted, unsure []string
	if s.onb != nil {
		seen := func(p store.Project) string { return formVal(r, "jig_"+p.ID.String()) } // lo que vio al confirmar
		in.CheckProject = func(ctx context.Context, p store.Project) error {
			return s.onb.CheckSeen(rls.WithOrg(ctx, p.OrgID), p, seen(p))
		}
		in.DeleteProject = func(ctx context.Context, p store.Project) error {
			res, err := s.onb.Delete(rls.WithOrg(ctx, p.OrgID), c, p, p.Slug, seen(p))
			if err != nil {
				return err
			}
			deleted = append(deleted, deletedNoticeIn(r.Context(), p.Name, res, s.recoverHowIn(r.Context())...))
			if !res.Backup.Confirmed() {
				unsure = append(unsure, p.Name)
			}
			return nil
		}
	}
	if s.accessMail != nil {
		ctx, now := r.Context(), time.Now().UTC()
		when := now.Format("02/01/2006 15:04")
		if idioma.Actual(ctx) != idioma.ES {
			when = idioma.DiaHora(ctx, now)
		}
		in.Farewell = &accounts.Farewell{Subject: textos.CuentasDatosCorreoBorradaAsunto.T(ctx), Href: notify.FarewellHref,
			Body: textos.CuentasDatosCorreoBorradaCuerpo.T(ctx, u.Handle, when, s.origin)}
	}
	done, err := s.accounts.CloseAccount(r.Context(), c, in)
	if done.Projects > 0 {
		s.cache.drop("") // lo guardado por nombre de jig no puede salir en un proyecto nuevo con el mismo nombre
	}
	if err != nil {
		var ae *accounts.Error
		if errors.As(err, &ae) && done.Projects > 0 {
			msg := textos.CuentasDatosCuentaSigue.T(r.Context(), auth.Mensaje(r.Context(), err))
			if len(unsure) > 0 { // solo los nombres: el aviso viaja en una cookie
				msg += textos.CuentasDatosSinRespaldo.T(r.Context(), strings.Join(unsure, ", "))
			}
			err = &accounts.Error{Kind: ae.Kind, Msg: msg}
		}
		s.finish(w, r, closeAccountPath, err, "")
		return
	}
	s.accounts.NotifyRevokedRunners(r.Context(), done.Runners, "cuenta borrada en jighub") // idioma: no
	s.auth.SetCookie(w, auth.CookieName, "", -1)
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.AccountClosedPage(done.Handle, deleted))
}
