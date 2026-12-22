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
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Ajustes → Tus datos → Borrar la cuenta (internal/accounts/baja.go). Ver qué pasará no pide nada; enviarlo pide «confirma
// que eres tú» y escribir el nombre de usuario.

const closeAccountPath = "/ajustes/borrar"

// closingOpen enciende el borrado. Está apagado hasta que la revisión de seguridad relea sus arreglos: la pantalla y el envío
// dicen que todavía no se puede y la privacidad no lo ofrece. Encenderlo es cambiar esto y nada más.
var closingOpen = false

// ClosingVM es la pantalla de borrado.
type ClosingVM struct {
	Page
	Plan   accounts.ClosingPlan
	JigIDs map[uuid.UUID]string // por proyecto del plan: el id de jig que se enseña, viaja con la confirmación
}

func init() {
	auditLabels[audit.AccountDeleted] = "Borró su cuenta"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+closeAccountPath, s.acct(s.whenClosingOpen(s.closeAccountPage)))
		g.HandleFunc("POST "+closeAccountPath, s.acct(s.whenClosingOpen(s.fresh(s.closeAccountPost))))
	})
}

// mentions y slugs ponen los nombres de una lista en una frase.
func mentions(handles []string) string {
	out := make([]string, len(handles))
	for i, h := range handles {
		out[i] = "@" + h
	}
	return strings.Join(out, ", ")
}

func slugs(orgs []store.Organization) []string {
	out := make([]string, len(orgs))
	for i, o := range orgs {
		out[i] = o.Slug
	}
	return out
}

func (s *Server) whenClosingOpen(next func(http.ResponseWriter, *http.Request, store.User, accounts.Caller)) func(http.ResponseWriter, *http.Request, store.User, accounts.Caller) {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if closingOpen {
			next(w, r, u, c)
			return
		}
		status := http.StatusOK
		if r.Method != http.MethodGet {
			status = http.StatusServiceUnavailable
		}
		page := s.pageFor(w, r, u, "Borrar la cuenta", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Tus datos", Href: myDataPath}, Crumb{Label: "Borrar la cuenta"})
		s.render(w, r, status, closingOffPage(page, s.cfg.AbuseContact))
	}
}

func (s *Server) closeAccountPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	plan, err := s.accounts.PlanClosing(r.Context(), c, s.org.ID)
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudo preparar el borrado de la cuenta", "usuario", u.Handle, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tu cuenta", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	noStore(w)
	vm := ClosingVM{Page: s.pageFor(w, r, u, "Borrar la cuenta", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Tus datos", Href: myDataPath}, Crumb{Label: "Borrar la cuenta"}), Plan: plan, JigIDs: map[uuid.UUID]string{}}
	for _, pr := range plan.Projects {
		vm.JigIDs[pr.Project.ID] = s.seenJigID(rls.WithOrg(r.Context(), pr.Project.OrgID), pr.Project)
	}
	s.render(w, r, http.StatusOK, closeAccountPage(vm))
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
			deleted = append(deleted, deletedNotice(p.Name, res, s.recoverHow()...))
			if !res.Backup.Confirmed() {
				unsure = append(unsure, p.Name)
			}
			return nil
		}
	}
	if s.accessMail != nil {
		in.Farewell = &accounts.Farewell{Subject: "se borró tu cuenta", Href: notify.FarewellHref,
			Body: "La cuenta @" + u.Handle + " se borró el " + time.Now().UTC().Format("02/01/2006 15:04") + " UTC. No hay que hacer nada más.\n\n" +
				"Si no fuiste tú, escribe a quien administra esta instalación: " + s.origin + "\n"}
	}
	done, err := s.accounts.CloseAccount(r.Context(), c, in)
	if done.Projects > 0 {
		s.cache.drop("") // lo guardado por nombre de jig no puede salir en un proyecto nuevo con el mismo nombre
	}
	if err != nil {
		var ae *accounts.Error
		if errors.As(err, &ae) && done.Projects > 0 {
			msg := "La cuenta sigue: se borraron algunos proyectos y falló el siguiente. " + ae.Msg
			if len(unsure) > 0 { // solo los nombres: el aviso viaja en una cookie
				msg += " Sin respaldo confirmado: " + strings.Join(unsure, ", ") + "."
			}
			err = &accounts.Error{Kind: ae.Kind, Msg: msg}
		}
		s.finish(w, r, closeAccountPath, err, "")
		return
	}
	s.accounts.NotifyRevokedRunners(r.Context(), done.Runners, "cuenta borrada en jighub")
	s.auth.SetCookie(w, auth.CookieName, "", -1)
	noStore(w)
	s.render(w, r, http.StatusOK, accountClosedPage(done.Handle, deleted))
}
