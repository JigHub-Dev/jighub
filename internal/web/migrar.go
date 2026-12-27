package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/migrate"
	"jighub/internal/motivo"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// «Migrar desde GitHub» (docs/MIGRACION.md): una sola pantalla que trae a un proyecto que ya está en jighub sus etiquetas, hitos,
// issues, versiones y pull requests. El código se sube aparte (subir_repo.go). El trabajo está en internal/migrate; aquí solo están el formulario y el progreso en vivo. Las rutas son genéricas
// por origen (`/migrar/{origen}`): un origen nuevo que se registre en internal/migrate ya tiene su pantalla.

// SetMigrations conecta el servicio de migraciones.
func (s *Server) SetMigrations(m *migrate.Service) { s.mig = m }

// NewMigrations arma el servicio de migraciones con los servicios que ya tiene el servidor. Enqueue lo conecta quien crea la cola.
func (s *Server) NewMigrations(q *store.Queries, master []byte) *migrate.Service {
	return &migrate.Service{Pool: s.pool, Q: q, Authz: s.authz, Labels: s.labels, Issues: s.issues, Proposals: s.props, Releases: s.rels, Wiki: s.wiki,
		IssueMgr: s.importManager(), Mirror: s.jd, MasterKey: master, Policy: s.onboardingPolicy(), BaseURL: s.cfg.BaseURL}
}

func (s *Server) registerMigrar(g *http.ServeMux) {
	g.HandleFunc("GET /migrar", s.acct(func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		http.Redirect(w, r, "/nuevo", http.StatusSeeOther)
	}))
	g.HandleFunc("GET /migrar/{origen}", s.acct(s.opening(s.migrateForm)))
	g.HandleFunc("POST /migrar/{origen}", s.acct(s.opening(s.migratePost)))
	g.HandleFunc("GET /migraciones/{id}", s.acct(s.migrationPage))
	g.HandleFunc("GET /migraciones/{id}/estado", s.acct(s.migrationStatus))
	g.HandleFunc("POST /migraciones/{id}/reanudar", s.acct(s.opening(s.migrationResume)))
	g.HandleFunc("POST /migraciones/{id}/cancelar", s.acct(s.migrationCancel))
}

func (s *Server) migReady(w http.ResponseWriter, r *http.Request) bool {
	if s.mig == nil || s.onb == nil {
		s.fail(w, r, http.StatusServiceUnavailable, textos.EntregaDMigUnavailable.T(r.Context()), textos.EntregaDMigNoService.T(r.Context()))
		return false
	}
	if s.mig.Off {
		s.fail(w, r, http.StatusForbidden, textos.EntregaDMigUnavailable.T(r.Context()), textos.EntregaFMigPronto.T(r.Context()))
		return false
	}
	return true
}

// originLabel es el nombre del origen para la persona; vacío si no hay un origen con ese nombre.
func originLabel(ctx context.Context, name string) string {
	known := false
	for _, p := range migrate.Providers() {
		known = known || p == name
	}
	if !known {
		return ""
	}
	switch name {
	case "github":
		return "GitHub"
	case "gitlab":
		return "GitLab"
	case "gitea":
		return textos.EntregaDMigGitea.T(ctx)
	case "bitbucket":
		return "Bitbucket Cloud"
	}
	return name
}

func pieceOptions(ctx context.Context, origin string, checked map[string]bool) []vcodigo.PieceOpt {
	hints := map[string]string{
		migrate.PieceLabels:      textos.EntregaDMigHintLabels.T(ctx),
		migrate.PieceMilestones:  textos.EntregaDMigHintMilestones.T(ctx),
		migrate.PieceIssues:      textos.EntregaDMigHintIssues.T(ctx),
		migrate.PieceReleases:    textos.EntregaDMigHintReleases.T(ctx),
		migrate.PiecePulls:       pullHint(ctx, origin),
		migrate.PieceWiki:        textos.EntregaDMigHintWiki.T(ctx),
		migrate.PieceDiscussions: textos.EntregaDMigHintDiscussions.T(ctx),
	}
	var out []vcodigo.PieceOpt
	for _, p := range migrate.Pieces {
		if !migrate.PieceOffered(origin, p) {
			continue
		}
		out = append(out, vcodigo.PieceOpt{Key: p, Title: migrate.PieceTitleForIn(ctx, origin, p), Hint: hints[p], Checked: checked[p]})
	}
	return out
}

func (s *Server) migrateForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.migReady(w, r) {
		return
	}
	origin := r.PathValue("origen")
	label := originLabel(r.Context(), origin)
	if label == "" {
		s.notFound(w, r)
		return
	}
	val := map[string]string{}
	if ex := strings.TrimSpace(r.URL.Query().Get("proyecto")); ex != "" {
		val["existente"] = ex
	}
	vm := vcodigo.MigrateFormVM{Origin: origin, Label: label, Terms: termsFor(r.Context(), origin, label), Server: migrate.AcceptsServer(origin), Val: val, Closed: true,
		Pieces: pieceOptions(r.Context(), origin, map[string]bool{migrate.PieceLabels: true, migrate.PieceMilestones: true, migrate.PieceIssues: true, migrate.PieceReleases: true, migrate.PiecePulls: true, migrate.PieceWiki: true, migrate.PieceDiscussions: true})}
	vm.Page = s.pageFor(w, r, u, textos.EntregaDMigFrom.T(r.Context(), label), "proyectos", vbase.Crumb{Label: textos.EntregaDMigProjects.T(r.Context()), Href: "/proyectos"}, vbase.Crumb{Label: textos.EntregaDMigFrom.T(r.Context(), label)})
	s.render(w, r, http.StatusOK, vcodigo.MigrateFormPage(vm))
}

func (s *Server) migratePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.migReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	origin := r.PathValue("origen")
	label := originLabel(r.Context(), origin)
	if label == "" {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	val := map[string]string{"repo": formVal(r, "repo"), "existente": formVal(r, "existente"), "servidor": formVal(r, "servidor")}
	checked := map[string]bool{}
	var pieces []string
	for _, p := range migrate.Pieces {
		if r.PostFormValue("pieza-"+p) != "" {
			checked[p] = true
			pieces = append(pieces, p)
		}
	}
	closed := r.PostFormValue("cerrados") != ""
	redo := func(msg string, status int) { // el token nunca vuelve a la página
		vm := vcodigo.MigrateFormVM{Origin: origin, Label: label, Terms: termsFor(ctx, origin, label), Server: migrate.AcceptsServer(origin), Val: val, Pieces: pieceOptions(ctx, origin, checked),
			Closed: closed, Error: msg}
		vm.Page = s.pageFor(w, r, u, textos.EntregaDMigFrom.T(r.Context(), label), "proyectos", vbase.Crumb{Label: textos.EntregaDMigProjects.T(r.Context()), Href: "/proyectos"}, vbase.Crumb{Label: textos.EntregaDMigFrom.T(r.Context(), label)})
		s.render(w, r, status, vcodigo.MigrateFormPage(vm))
	}
	orgSlug, projSlug, ok := strings.Cut(strings.Trim(val["existente"], "/"), "/")
	if !ok {
		redo(textos.EntregaDMigTypeProject.T(ctx), http.StatusUnprocessableEntity)
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		redo(textos.EntregaDMigNoOrg.T(ctx, orgSlug), http.StatusUnprocessableEntity)
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: projSlug})
	if err != nil {
		redo(textos.EntregaDMigNoProject.T(ctx, orgSlug+"/"+projSlug), http.StatusUnprocessableEntity)
		return
	}
	req := migrate.StartRequest{Provider: origin, Repo: val["repo"], Server: val["servidor"], Token: r.PostFormValue("token"), Org: org, Project: &p,
		Pieces: pieces, IncludeClosed: closed}
	noStore(w)
	m, err := s.mig.Start(ctx, c, req)
	if err != nil {
		msg, status := s.userMessageIn(r.Context(), err)
		redo(msg, limitStatus(w, r, err, status))
		return
	}
	http.Redirect(w, r, "/migraciones/"+m.ID.String(), http.StatusSeeOther)
}

// ---------- progreso de una migración ----------

func (s *Server) loadMigration(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Migration, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil && s.mig != nil {
		var m store.Migration
		if m, err = s.mig.Get(r.Context(), c, id); err == nil {
			return m, true
		}
	}
	s.notFound(w, r)
	return store.Migration{}, false
}

func stepState(st string) string {
	switch st {
	case migrate.StepDone:
		return "hecho"
	case migrate.StepRunning:
		return "curso"
	case migrate.StepFailed:
		return "fallo"
	case migrate.StepWaiting:
		return "espera"
	case migrate.StepSkipped:
		return "omitida"
	}
	return "pendiente"
}

func (s *Server) migrationVM(ctx context.Context, w http.ResponseWriter, r *http.Request, u store.User, m store.Migration, panel bool) (vcodigo.MigrationVM, error) {
	v, err := s.mig.View(ctx, m)
	if err != nil {
		return vcodigo.MigrationVM{}, err
	}
	// Lo que la migración deja escrito se guarda en español: se pinta en el idioma de quien mira. Lo guardado antes tampoco sale crudo.
	said := func(stored string) string { return textos.EntregaEGuardado(ctx, motivo.LimpioEn(ctx, stored)) }
	m.Detail, m.Error = said(m.Detail), said(m.Error)
	vm := vcodigo.MigrationVM{M: m, Label: originLabel(ctx, m.Provider), Source: m.Source, Live: migrate.Live(m.State), Panel: panel,
		Href: "/migraciones/" + m.ID.String(), PollHref: "/migraciones/" + m.ID.String() + "/estado"}
	if vm.Label == "" {
		vm.Label = m.Provider
	}
	done := 0
	for _, st := range v.Steps {
		ms := vcodigo.MigStep{Piece: st.Piece, Title: st.Title, State: stepState(st.State), Detail: textos.EntregaEGuardado(ctx, st.Detail), Error: textos.EntregaEGuardado(ctx, st.Error), Notes: v.NoteCount[st.Piece], Counts: stepCounts(ctx, st.MigrationStep)}
		if st.State == migrate.StepDone || st.State == migrate.StepSkipped {
			done++
			if ms.Detail != "" {
				ms.Counts = "" // el detalle de una pieza terminada ya trae su cuenta
			}
		}
		if ms.State == "curso" && st.Total > 0 && !ms.Progress {
			ms.Percent = int(min(100, (st.Created+st.Existing+st.Failed+st.Unlinked)*100/st.Total))
			ms.Progress = true
		}
		vm.Steps = append(vm.Steps, ms)
	}
	if n := len(v.Steps); n > 0 {
		vm.Percent = done * 100 / n
	}
	if m.State == migrate.StDone {
		vm.Percent = 100
	}
	for _, n := range v.Notes {
		vm.Notes = append(vm.Notes, vcodigo.MigNote{Piece: n.Piece, PieceTitle: migrate.PieceTitleForIn(ctx, m.Provider, n.Piece), Ref: n.Ref, Message: textos.EntregaEGuardado(ctx, n.Message), Body: n.Body, URL: n.Url})
	}
	for _, l := range v.Log {
		vm.Log = append(vm.Log, vcodigo.MigLine{At: l.At, Text: said(l.Text)})
	}
	pending, ok, err := s.mig.StillAtOrigin(ctx, authz.ActorOf(u), m)
	if err != nil {
		return vcodigo.MigrationVM{}, err
	}
	if ok {
		pending = pending.In(ctx)
		vm.Pending = &pending
	}
	left, ok, err := s.mig.LeftOut(ctx, authz.ActorOf(u), m)
	if err != nil {
		return vcodigo.MigrationVM{}, err
	}
	if ok {
		vm.LeftOut = &left
	}
	vm.CanCancel = vm.Live
	vm.CanResume = m.State == migrate.StFailed && !s.mig.Off
	if m.ProjectID != nil {
		if p, err := s.q.GetProjectByID(ctx, *m.ProjectID); err == nil {
			if org, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
				vm.ProjectHref = "/" + org.Slug + "/" + p.Slug
			}
		}
	}
	if !panel {
		vm.Page = s.pageFor(w, r, u, textos.EntregaDMigTitle.T(ctx, m.Name), "proyectos", vbase.Crumb{Label: textos.EntregaDMigProjects.T(ctx), Href: "/proyectos"}, vbase.Crumb{Label: textos.EntregaDMigTitle.T(ctx, m.Name)})
	}
	return vm, nil
}

func (s *Server) migrationPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok {
		return
	}
	vm, err := s.migrationVM(r.Context(), w, r, u, m, false)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDMigNoRead.T(r.Context()), textos.EntregaDOurFaultRetry.T(r.Context()))
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcodigo.MigrationPageView(vm))
}

// migrationStatus es el panel que la página pide cada segundo mientras la migración sigue viva.
func (s *Server) migrationStatus(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok {
		return
	}
	vm, err := s.migrationVM(r.Context(), w, r, u, m, true)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDMigNoRead.T(r.Context()), textos.EntregaDOurFaultRetry.T(r.Context()))
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcodigo.MigrationPanel(vm))
}

func (s *Server) migrationResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	noStore(w)
	_, err := s.mig.Resume(r.Context(), c, m.ID, r.PostFormValue("token"))
	s.finish(w, r, "/migraciones/"+m.ID.String(), err, textos.EntregaDMigResumed.T(r.Context()))
}

func (s *Server) migrationCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok {
		return
	}
	err := s.mig.Cancel(r.Context(), c, m.ID)
	s.finish(w, r, "/migraciones/"+m.ID.String(), err, textos.EntregaDMigCanceledNote.T(r.Context()))
}

// stepCounts resume lo que lleva una pieza: «12 nuevos · 3 ya estaban · 2 sin enlazar · 1 falló».
func stepCounts(ctx context.Context, st store.MigrationStep) string {
	var parts []string
	add := func(n int32, say idioma.Plural) {
		if n > 0 {
			parts = append(parts, say.T(ctx, int(n)))
		}
	}
	add(st.Created, textos.EntregaDMigNew)
	add(st.Existing, textos.EntregaDMigExisting)
	add(st.Unlinked, textos.EntregaDMigUnlinked)
	add(st.Failed, textos.EntregaDMigFailedCount)
	return strings.Join(parts, " · ")
}
