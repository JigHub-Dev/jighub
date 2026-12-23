package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Importar issues desde GitHub, GitLab, Gitea o Forgejo (docs/ISSUES.md, «Importar issues desde GitHub, GitLab y Gitea»). Solo quien tiene
// project.settings. La importación corre en una goroutine con su estado en memoria (internal/issueimport): el token del
// formulario vive solo ahí.

const (
	auditIssuesImportStart  = "issues.import.start"
	auditIssuesImportFinish = "issues.import.finish"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}/issues/importar"
		p.HandleFunc("GET "+b, s.project(s.issueImportForm))
		p.HandleFunc("POST "+b, s.project(s.issueImportStart))
		// La importación va en `importar/run/{id}`: `importar/{id}` chocaba con `issues/{n}/vivo` y Go no arrancaba el servidor.
		p.HandleFunc("GET "+b+"/run/{id}", s.project(s.issueImportRun))
		p.HandleFunc("GET "+b+"/run/{id}/estado", s.project(s.issueImportStatus))
		p.HandleFunc("POST "+b+"/run/{id}/cancelar", s.project(s.issueImportCancel))
	})
}

// importManager crea el gestor la primera vez que hace falta.
func (s *Server) importManager() *issueimport.Manager {
	s.impMu.Lock()
	defer s.impMu.Unlock()
	if s.imp == nil {
		s.imp = issueimport.NewManager(s.issues)
		s.imp.AllowPrivate = s.cfg.ImportAllowPrivate || s.cfg.Dev
		s.imp.OnFinish = s.issueImportFinished
		s.imp.Pictures = importedPictures{s}
	}
	return s.imp
}

// AllowPrivateImport deja importar desde un GitLab de la red interna (las pruebas usan uno local).
func (s *Server) AllowPrivateImport() { s.importManager().AllowPrivate = true }

// SetGitHubAPI apunta la importación a otra API (las pruebas y la verificación a mano usan un servidor local).
func (s *Server) SetGitHubAPI(base string) { s.importManager().GitHubBase = base }

func (s *Server) issueImportFinished(r issueimport.Run) {
	res := audit.OK
	if r.Status == issueimport.Failed {
		res = audit.Failed
	}
	detail := map[string]any{
		"origen": r.Kind, "servidor": r.Server, "repo": r.Repo, "estado": r.Status, "importados": r.Created, "actualizados": r.Updated, "sin_cambios": r.Unchanged,
		"comentarios": r.Comments, "relaciones": r.Relations, "imagenes": r.Pictures, "archivos": r.Files, "errores": r.Failed, "con_token": r.Authenticated, "incluye_cerrados": r.IncludeClosed,
	}
	kind := "person"
	if r.ByAgent {
		kind = "agent"
	}
	s.audit.Log(rls.WithOrg(context.Background(), r.OrgID), audit.Event{
		OrgID: &r.OrgID, ActorID: r.ByID, ActorKind: kind, Action: auditIssuesImportFinish, ResourceKind: "project", ResourceID: r.ProjectID.String(),
		Result: res, Detail: detail,
	})
}

// issueSourceTools es lo que la API usa para importar lo mismo que esta pantalla (api/issues_importar.go).
func (s *Server) issueSourceTools() api.IssueSourceTools {
	return api.IssueSourceTools{Manager: s.importManager, Check: s.importCheck,
		// s.mig se conecta después de armar la API (SetMigrations): se mira en cada petición.
		Claim: func(ctx context.Context, account uuid.UUID) (func(), error) {
			if s.mig == nil {
				return func() {}, nil
			}
			return s.mig.Claim(ctx, account)
		}}
}

// IssueImportVM es el dato del formulario de importación.
type IssueImportVM struct {
	Page
	Base          string
	Kind          string // github | gitlab | gitea
	Repo          string
	Server        string // servidor de GitLab (vacío es gitlab.com) o de Gitea/Forgejo
	IncludeClosed bool
	Last          *issueimport.Run
}

// IssueImportRunVM es el dato de la página de avance.
type IssueImportRunVM struct {
	Page
	Base string
	Run  issueimport.Run
}

func (s *Server) importGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if !s.authz.Can(r.Context(), authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.deny(w, r, ref)
		return false
	}
	noStore(w)
	return true
}

func (s *Server) issueImportForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	pg, err := s.issuePage0(r.Context(), ref, u, "Importar issues", Crumb{Label: "Importar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	q := r.URL.Query()
	vm := IssueImportVM{
		Page: pg, Base: ref.Base() + "/issues", Kind: importKind(q.Get("origen")), Repo: strings.TrimSpace(q.Get("repo")),
		Server: strings.TrimSpace(q.Get("servidor")), IncludeClosed: q.Get("cerrados") != "no",
	}
	if last, ok := s.importManager().Latest(ref.Project.ID); ok {
		vm.Last = &last
	}
	s.render(w, r, http.StatusOK, issueImportView(vm))
}

func (s *Server) issueImportStart(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	if s.refuseFull(w, r, u) || !s.formOrFail(w, r) {
		return
	}
	kind, repo, server := importKind(r.PostFormValue("origen")), formVal(r, "repo"), formVal(r, "servidor")
	closed := r.PostFormValue("cerrados") == "on"
	// El token no se copia a ninguna variable que sobreviva a la petición: pasa al gestor y de ahí al cliente de esa importación.
	if s.mig != nil { // con una migración viva no arranca; el turno se retiene hasta que la importación queda anotada
		release, err := s.mig.Claim(r.Context(), u.ID)
		if accounts.KindOf(err) != 0 {
			s.finish(w, r, ref.Base()+"/issues/importar?origen="+kind, errString(err.Error()), "")
			return
		} else if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		defer release()
	}
	run, err := s.importManager().Start(r.Context(), convProject(ref), issueimport.StartInput{
		Check: s.importCheck(u.ID, ref.Project.ID),
		Kind:  kind, Repo: repo, Server: server, Token: r.PostFormValue("token"), IncludeClosed: closed, By: u.Handle, ByID: u.ID, From: tope.OriginKey(clientIP(r)),
	})
	back := ref.Base() + "/issues/importar?origen=" + kind + "&repo=" + qs(importEcho(repo))
	if (kind == issueimport.KindGitLab || kind == issueimport.KindGitea) && server != "" {
		back += "&servidor=" + qs(importEcho(server))
	}
	if !closed {
		back += "&cerrados=no"
	}
	switch {
	case errors.Is(err, issueimport.ErrBusy):
		s.avisoSet(w, "aviso", err.Error())
		http.Redirect(w, r, ref.Base()+"/issues/importar/run/"+run.ID, http.StatusSeeOther)
		return
	case err != nil:
		var rl *issueimport.RateLimitError
		if errors.As(err, &rl) || errors.Is(err, issueimport.ErrRepoName) || errors.Is(err, issueimport.ErrServer) || errors.Is(err, issueimport.ErrOrigin) ||
			errors.Is(err, issueimport.ErrNotFound) || errors.Is(err, issueimport.ErrAuth) || errors.Is(err, issueimport.ErrTooMany) || errors.Is(err, issueimport.ErrPerson) || errors.Is(err, issueimport.ErrLimit) {
			s.finish(w, r, back, errString(err.Error()), "")
			return
		}
		s.finish(w, r, back, errString(messageFor(r.Context(), err, "No pude importar. Comprueba el origen, el repositorio y el token, y vuelve a intentarlo.")), "")
		return
	}
	s.audit.Log(r.Context(), audit.Event{
		OrgID: &ref.Project.OrgID, Action: auditIssuesImportStart, ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
		Detail: map[string]any{"origen": run.Kind, "servidor": run.Server, "repo": run.Repo, "con_token": run.Authenticated, "incluye_cerrados": run.IncludeClosed},
	}.By(authz.ActorOf(*u)))
	http.Redirect(w, r, ref.Base()+"/issues/importar/run/"+run.ID, http.StatusSeeOther)
}

// importCheck vuelve a decidir, mientras corre una importación, que quien la pidió pueda seguir y que el proyecto aún admita
// issues: la sección puede apagarse y el proyecto archivarse a media importación.
func (s *Server) importCheck(uid, project uuid.UUID) func(context.Context) error {
	return func(ctx context.Context) error {
		p, err := s.q.ProjectByID(ctx, project)
		if err != nil {
			return err
		}
		if p.IssuesOff {
			return issueimport.Stop("Los issues de este proyecto se apagaron. Lo importado hasta aquí se queda.")
		}
		if p.ArchivedAt.Valid {
			return issueimport.Stop("El proyecto se archivó. Lo importado hasta aquí se queda.")
		}
		return s.authz.Recheck(ctx, &uid, authz.ProjectSettings, authz.ProjectRes(p))
	}
}

// importEcho es lo que del formulario se puede poner en una dirección, para rellenarlo de nuevo. Con lo que parece llevar una
// credencial no se vuelve: la dirección queda en el historial del navegador y en los registros de lo que haya delante.
func importEcho(v string) string {
	low := strings.ToLower(v)
	for _, mark := range []string{"@", "token=", "ghp_", "gho_", "ghu_", "ghs_", "github_pat_", "glpat-"} {
		if strings.Contains(low, mark) {
			return ""
		}
	}
	return v
}

// runOf devuelve la importación del proyecto, o 404.
func (s *Server) runOf(w http.ResponseWriter, r *http.Request, ref ProjectRef) (issueimport.Run, bool) {
	run, ok := s.importManager().Get(r.PathValue("id"))
	if !ok || run.ProjectID != ref.Project.ID {
		s.notFound(w, r)
		return run, false
	}
	return run, true
}

func (s *Server) issueImportRun(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	run, ok := s.runOf(w, r, ref)
	if !ok {
		return
	}
	pg, err := s.issuePage0(r.Context(), ref, u, "Importación desde "+run.Name, Crumb{Label: "Importar", Href: ref.Base() + "/issues/importar"}, Crumb{Label: run.Repo})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, issueImportRunView(IssueImportRunVM{Page: pg, Base: ref.Base() + "/issues", Run: run}))
}

// issueImportCancel para una importación en cola o en marcha.
func (s *Server) issueImportCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	run, ok := s.runOf(w, r, ref)
	if !ok {
		return
	}
	s.importManager().Cancel(run.ID)
	s.importManager().Wait(run.ID, 2*time.Second)
	http.Redirect(w, r, ref.Base()+"/issues/importar/run/"+run.ID, http.StatusSeeOther)
}

// issueImportStatus es el fragmento que htmx pide cada dos segundos mientras la importación corre.
func (s *Server) issueImportStatus(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	run, ok := s.runOf(w, r, ref)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, importProgress(IssueImportRunVM{Base: ref.Base() + "/issues", Run: run}))
}

// importKind deja el origen del formulario en uno que se sabe importar (GitHub si no dice nada).
func importKind(s string) string {
	if s == issueimport.KindGitLab || s == issueimport.KindGitea {
		return s
	}
	return issueimport.KindGitHub
}

// importAgainHref es el formulario ya relleno con el origen y el repositorio de una importación.
func importAgainHref(base string, r issueimport.Run) string {
	if r.Kind == issueimport.KindCSV {
		return base + "/importar/csv"
	}
	h := base + "/importar?origen=" + r.Kind + "&repo=" + qs(r.Repo)
	if r.Server != "" {
		h += "&servidor=" + qs(r.Server)
	}
	return h
}

func importAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "hace un momento"
	case d < time.Hour:
		return "hace " + nstr(int(d/time.Minute)) + " min"
	}
	return "hace " + nstr(int(d/time.Hour)) + " h"
}
