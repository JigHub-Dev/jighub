package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/motivo"
	"jighub/internal/store"
)

// «Migrar desde GitHub» (docs/MIGRACION.md): una sola pantalla que trae a un proyecto que ya está en jighub sus etiquetas, hitos,
// issues, versiones y pull requests cerrados. El código se sube aparte (subir_repo.go). El trabajo está en internal/migrate; aquí solo están el formulario y el progreso en vivo. Las rutas son genéricas
// por origen (`/migrar/{origen}`): un origen nuevo que se registre en internal/migrate ya tiene su pantalla.

// SetMigrations conecta el servicio de migraciones.
func (s *Server) SetMigrations(m *migrate.Service) { s.mig = m }

// NewMigrations arma el servicio de migraciones con los servicios que ya tiene el servidor. Enqueue lo conecta quien crea la cola.
func (s *Server) NewMigrations(q *store.Queries, master []byte) *migrate.Service {
	return &migrate.Service{Pool: s.pool, Q: q, Authz: s.authz, Labels: s.labels, Issues: s.issues, Releases: s.rels, Wiki: s.wiki,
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
		s.fail(w, r, http.StatusServiceUnavailable, "Migrar no está disponible", "Esta instalación arrancó sin el servicio de migraciones. Reiníciala con la configuración normal.")
		return false
	}
	if s.mig.Off {
		s.fail(w, r, http.StatusForbidden, "Migrar no está disponible", migrate.Soon)
		return false
	}
	return true
}

// originLabel es el nombre del origen para la persona; vacío si no hay un origen con ese nombre.
func originLabel(name string) string {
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
		return "Gitea o Forgejo"
	case "bitbucket":
		return "Bitbucket Cloud"
	}
	return name
}

// PieceOpt es una pieza que se puede elegir en el formulario.
type PieceOpt struct {
	Key, Title, Hint string
	Checked          bool
}

func pieceOptions(origin string, checked map[string]bool) []PieceOpt {
	hints := map[string]string{
		migrate.PieceLabels:      "Nombre, color y descripción. Se pintan con un punto de color y el nombre: el color nunca va solo.",
		migrate.PieceMilestones:  "Título, descripción, fecha y estado.",
		migrate.PieceIssues:      "Con sus comentarios, etiquetas, hito, responsables que ya tengan cuenta aquí y relaciones entre ellos (sub-issues y bloqueos).",
		migrate.PieceReleases:    "Cada release con su etiqueta como marcador fijo del @N de su commit y sus notas. Si el commit no aparece en el tronco, la versión queda anotada sin marcador y se dice por qué.",
		migrate.PiecePulls:       pullHint(origin),
		migrate.PieceWiki:        "Las páginas en Markdown, con sus enlaces entre ellas. Los archivos subidos a la wiki no se traen.",
		migrate.PieceDiscussions: "Categorías, respuestas, la marcada y el estado. Pide un token (en uno de permisos finos, Discussions: read). No entran votos ni reacciones.",
	}
	var out []PieceOpt
	for _, p := range migrate.Pieces {
		if !migrate.PieceOffered(origin, p) {
			continue
		}
		out = append(out, PieceOpt{Key: p, Title: migrate.PieceTitleFor(origin, p), Hint: hints[p], Checked: checked[p]})
	}
	return out
}

// MigrateFormVM es el formulario «Migrar desde GitHub».
type MigrateFormVM struct {
	Page
	Origin string
	Label  string
	Terms  migrateTerms
	Server bool // el origen admite una instalación propia: el formulario pide su dirección
	Val    map[string]string
	Pieces []PieceOpt
	Closed bool
	Error  string
}

func (s *Server) migrateForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.migReady(w, r) {
		return
	}
	origin := r.PathValue("origen")
	label := originLabel(origin)
	if label == "" {
		s.notFound(w, r)
		return
	}
	val := map[string]string{}
	if ex := strings.TrimSpace(r.URL.Query().Get("proyecto")); ex != "" {
		val["existente"] = ex
	}
	vm := MigrateFormVM{Origin: origin, Label: label, Terms: termsFor(origin, label), Server: migrate.AcceptsServer(origin), Val: val, Closed: true,
		Pieces: pieceOptions(origin, map[string]bool{migrate.PieceLabels: true, migrate.PieceMilestones: true, migrate.PieceIssues: true, migrate.PieceReleases: true, migrate.PiecePulls: true, migrate.PieceWiki: true, migrate.PieceDiscussions: true})}
	vm.Page = s.pageFor(w, r, u, "Migrar desde "+label, "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Migrar desde " + label})
	s.render(w, r, http.StatusOK, migrateFormPage(vm))
}

func (s *Server) migratePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.migReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	origin := r.PathValue("origen")
	label := originLabel(origin)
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
		vm := MigrateFormVM{Origin: origin, Label: label, Terms: termsFor(origin, label), Server: migrate.AcceptsServer(origin), Val: val, Pieces: pieceOptions(origin, checked),
			Closed: closed, Error: msg}
		vm.Page = s.pageFor(w, r, u, "Migrar desde "+label, "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Migrar desde " + label})
		s.render(w, r, status, migrateFormPage(vm))
	}
	orgSlug, projSlug, ok := strings.Cut(strings.Trim(val["existente"], "/"), "/")
	if !ok {
		redo("Escribe el proyecto como organización/proyecto.", http.StatusUnprocessableEntity)
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		redo("No hay una organización llamada «"+orgSlug+"».", http.StatusUnprocessableEntity)
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: projSlug})
	if err != nil {
		redo("No hay un proyecto llamado «"+orgSlug+"/"+projSlug+"».", http.StatusUnprocessableEntity)
		return
	}
	req := migrate.StartRequest{Provider: origin, Repo: val["repo"], Server: val["servidor"], Token: r.PostFormValue("token"), Org: org, Project: &p,
		Pieces: pieces, IncludeClosed: closed}
	noStore(w)
	m, err := s.mig.Start(ctx, c, req)
	if err != nil {
		msg, status := s.userMessage(err)
		redo(msg, limitStatus(w, r, err, status))
		return
	}
	http.Redirect(w, r, "/migraciones/"+m.ID.String(), http.StatusSeeOther)
}

// ---------- progreso de una migración ----------

// MigStep es una pieza con su estado y lo que lleva.
type MigStep struct {
	Piece    string
	Title    string
	State    string // hecho, curso, pendiente, fallo, espera, omitida
	Detail   string
	Counts   string
	Error    string
	Notes    int
	Percent  int  // 0 si no se sabe
	Progress bool // se sabe cuánto lleva: la pieza tiene barra propia
}

// MigNote es algo que quedó sin enlazar o sin traer.
type MigNote struct {
	Piece, PieceTitle, Ref, Message, Body, URL string
}

// MigLine es una línea de la bitácora.
type MigLine struct {
	At   time.Time
	Text string
}

// MigrationVM es la página (y el panel que se actualiza solo) de una migración.
type MigrationVM struct {
	Page
	M           store.Migration
	Label       string
	Source      string
	Live        bool
	Steps       []MigStep
	Percent     int
	Notes       []MigNote
	Pending     *migrate.Pending // lo que sigue apuntando al origen; nil mientras corre o para quien no ajusta el proyecto
	Log         []MigLine
	ProjectHref string
	CanCancel   bool
	CanResume   bool
	Href        string
	PollHref    string
	Panel       bool
}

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

func (s *Server) migrationVM(ctx context.Context, w http.ResponseWriter, r *http.Request, u store.User, m store.Migration, panel bool) (MigrationVM, error) {
	v, err := s.mig.View(ctx, m)
	if err != nil {
		return MigrationVM{}, err
	}
	m.Detail, m.Error = motivo.Limpio(m.Detail), motivo.Limpio(m.Error) // lo guardado antes tampoco sale crudo
	vm := MigrationVM{M: m, Label: originLabel(m.Provider), Source: m.Source, Live: migrate.Live(m.State), Panel: panel,
		Href: "/migraciones/" + m.ID.String(), PollHref: "/migraciones/" + m.ID.String() + "/estado"}
	if vm.Label == "" {
		vm.Label = m.Provider
	}
	done := 0
	for _, st := range v.Steps {
		ms := MigStep{Piece: st.Piece, Title: st.Title, State: stepState(st.State), Detail: st.Detail, Error: st.Error, Notes: v.NoteCount[st.Piece], Counts: stepCounts(st.MigrationStep)}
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
		vm.Notes = append(vm.Notes, MigNote{Piece: n.Piece, PieceTitle: migrate.PieceTitleFor(m.Provider, n.Piece), Ref: n.Ref, Message: n.Message, Body: n.Body, URL: n.Url})
	}
	for _, l := range v.Log {
		vm.Log = append(vm.Log, MigLine{At: l.At, Text: motivo.Limpio(l.Text)})
	}
	pending, ok, err := s.mig.StillAtOrigin(ctx, authz.ActorOf(u), m)
	if err != nil {
		return MigrationVM{}, err
	}
	if ok {
		vm.Pending = &pending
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
		vm.Page = s.pageFor(w, r, u, "Migración de "+m.Name, "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Migración de " + m.Name})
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
		s.fail(w, r, http.StatusInternalServerError, "No se pudo leer la migración", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, migrationPageView(vm))
}

// migrationStatus es el panel que la página pide cada segundo mientras la migración sigue viva.
func (s *Server) migrationStatus(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok {
		return
	}
	vm, err := s.migrationVM(r.Context(), w, r, u, m, true)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No se pudo leer la migración", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, migrationPanel(vm))
}

func (s *Server) migrationResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	noStore(w)
	_, err := s.mig.Resume(r.Context(), c, m.ID, r.PostFormValue("token"))
	s.finish(w, r, "/migraciones/"+m.ID.String(), err, "La migración sigue donde se quedó.")
}

func (s *Server) migrationCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	m, ok := s.loadMigration(w, r, c)
	if !ok {
		return
	}
	err := s.mig.Cancel(r.Context(), c, m.ID)
	s.finish(w, r, "/migraciones/"+m.ID.String(), err, "Migración cancelada. Lo ya traído se queda.")
}

// stepCounts resume lo que lleva una pieza: «12 nuevos · 3 ya estaban · 2 sin enlazar · 1 falló».
func stepCounts(st store.MigrationStep) string {
	var parts []string
	add := func(n int32, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, itoaC(int(n))+" "+many)
		}
	}
	add(st.Created, "nuevo", "nuevos")
	add(st.Existing, "ya estaba", "ya estaban")
	add(st.Unlinked, "sin enlazar", "sin enlazar")
	add(st.Failed, "falló", "fallaron")
	return strings.Join(parts, " · ")
}

// migPollAttrs hace que el panel se pida solo cada segundo mientras la migración sigue viva; terminada, deja de pedirse.
func migPollAttrs(vm MigrationVM) templ.Attributes {
	if !vm.Live {
		return nil
	}
	return templ.Attributes{"hx-get": vm.PollHref, "hx-trigger": "every 1s", "hx-swap": "morph:outerHTML", "data-pausa-oculta": true}
}

func migIcon(state string) string {
	switch state {
	case "hecho":
		return "circle-check"
	case "curso":
		return "loader"
	case "fallo":
		return "circle-x"
	case "espera":
		return "clock"
	}
	return "circle-dashed"
}

func migPill(state string) (kind, label string) {
	switch state {
	case migrate.StDone:
		return "ok", "Lista"
	case migrate.StFailed:
		return "peligro", "Falló"
	case migrate.StCanceled:
		return "neutro", "Cancelada"
	case migrate.StQueued:
		return "aviso", "En cola"
	case migrate.StWaiting:
		return "aviso", "Esperando al origen"
	}
	return "accion", "En curso"
}
