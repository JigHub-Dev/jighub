package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// «Traer una cuenta u organización entera» (docs/diseno/traer-cuenta.md): la dirección, la lista de repositorios, lo elegido
// y el estado de cada uno. El trabajo está en internal/migrate (cuenta.go).

func (s *Server) registerTraer(g *http.ServeMux) {
	g.HandleFunc("GET /traer", s.acct(s.opening(s.traerForm)))
	g.HandleFunc("POST /traer", s.acct(s.opening(s.traerList)))
	g.HandleFunc("GET /traer/{id}", s.acct(s.traerPage))
	g.HandleFunc("GET /traer/{id}/estado", s.acct(s.traerStatus))
	g.HandleFunc("POST /traer/{id}/empezar", s.acct(s.opening(s.traerStart)))
	g.HandleFunc("POST /traer/{id}/reanudar", s.acct(s.opening(s.traerResume)))
	g.HandleFunc("POST /traer/{id}/cancelar", s.acct(s.traerCancel))
}

// traerReady: traer crea proyectos con su código, así que pide los dos interruptores.
func (s *Server) traerReady(w http.ResponseWriter, r *http.Request) bool {
	if !s.migReady(w, r) {
		return false
	}
	if !onboarding.GitImportOpen() {
		s.fail(w, r, http.StatusForbidden, "Traer una cuenta no está disponible", onboarding.GitImportSoon)
		return false
	}
	return true
}

// TraerFormVM es el formulario de la dirección. El token nunca vuelve a la página.
type TraerFormVM struct {
	Page                           Page
	Orgs                           []OrgChoice
	Origin, Server, Account, Error string
	Batches                        []TraerLink
}

// TraerLink es una tanda anterior.
type TraerLink struct {
	Href, Title, State string
	At                 time.Time
}

// TraerRepo es un repositorio de la lista.
type TraerRepo struct {
	ID, Path, Name, Size, Visibility, Note string
	Checked                                bool
}

// TraerChooseVM es la lista para elegir.
type TraerChooseVM struct {
	Page                           Page
	Href, Account, Origin, OrgName string
	Repos                          []TraerRepo
	Pieces                         []PieceOpt
	Vis                            []VisOpt
	Closed, Truncated              bool
	Total, Error                   string
}

// TraerField es un campo que la confirmación vuelve a mandar.
type TraerField struct{ Name, Value string }

// TraerConfirmVM dice cuánto ocupará lo elegido antes de empezar.
type TraerConfirmVM struct {
	Page                   Page
	Href, Summary, OrgName string
	Repos                  []string
	Fields                 []TraerField
}

// TraerRow es un repositorio elegido y cómo va.
type TraerRow struct {
	Path, Href, Kind, Label, Error string
}

// TraerStatusVM es el estado de una tanda.
type TraerStatusVM struct {
	Page                                          Page
	Href, Account, OrgName, Detail                string
	Rows                                          []TraerRow
	Total, Finished                               int
	Live, CanCancel, CanResume, NeedsToken, Panel bool
}

func traerOriginLabel(provider string) string {
	switch provider {
	case "gitlab":
		return "GitLab"
	case "gitea":
		return "Gitea/Forgejo"
	case "bitbucket":
		return "Bitbucket"
	}
	return "GitHub"
}

func traerStateLabel(state string) string {
	switch state {
	case migrate.BatchDraft:
		return "sin empezar"
	case migrate.BatchRunning:
		return "en marcha"
	case migrate.BatchCanceled:
		return "cancelada"
	}
	return "terminada"
}

func (s *Server) renderTraerForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, status int, vm TraerFormVM, org string) {
	vm.Orgs = s.orgChoices(r.Context(), u, org)
	if vm.Origin != "gitlab" && vm.Origin != "gitea" && vm.Origin != "bitbucket" {
		vm.Origin = "github"
	}
	batches, err := s.mig.MyAccounts(r.Context(), c)
	if err != nil {
		msg, _ := s.userMessage(err)
		vm.Error = msg
	}
	for _, b := range batches {
		vm.Batches = append(vm.Batches, TraerLink{Href: "/traer/" + b.ID.String(), Title: traerOriginLabel(b.Provider) + " · " + b.Account,
			State: traerStateLabel(b.State), At: b.CreatedAt.Time})
	}
	vm.Page = s.pageFor(w, r, u, "Traer una cuenta", "proyectos", Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Traer una cuenta"})
	s.render(w, r, status, traerFormPage(vm))
}

func (s *Server) traerForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.traerReady(w, r) {
		return
	}
	s.renderTraerForm(w, r, u, c, http.StatusOK, TraerFormVM{Origin: r.URL.Query().Get("origen")}, r.URL.Query().Get("org"))
}

func (s *Server) traerList(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.traerReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	noStore(w)
	vm := TraerFormVM{Origin: formVal(r, "origen"), Server: formVal(r, "servidor"), Account: formVal(r, "cuenta")}
	slug := formVal(r, "org")
	org, err := s.q.GetOrgBySlug(r.Context(), slug)
	if err != nil {
		vm.Error = "Elige la organización a la que traer los repositorios."
		s.renderTraerForm(w, r, u, c, http.StatusUnprocessableEntity, vm, slug)
		return
	}
	b, err := s.mig.ListAccount(r.Context(), c, migrate.AccountRequest{Provider: vm.Origin, Server: vm.Server, Account: vm.Account, Token: r.PostFormValue("token"), Org: org})
	if err != nil {
		msg, status := s.userMessage(err)
		vm.Error = msg
		s.renderTraerForm(w, r, u, c, limitStatus(w, r, err, status), vm, slug)
		return
	}
	http.Redirect(w, r, "/traer/"+b.ID.String(), http.StatusSeeOther)
}

// traerLoad lee la tanda de la ruta; si no es de quien mira, contesta que no existe.
func (s *Server) traerLoad(w http.ResponseWriter, r *http.Request, c accounts.Caller) (migrate.BatchView, bool) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return migrate.BatchView{}, false
	}
	v, err := s.mig.Account(r.Context(), c, id)
	if err != nil {
		if accounts.KindOf(err) == accounts.KindNotFound {
			s.notFound(w, r)
			return v, false
		}
		s.fail(w, r, http.StatusInternalServerError, "No se pudo leer la lista", "Es un fallo nuestro; mira el registro del servidor.")
		return v, false
	}
	return v, true
}

func (s *Server) traerPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.mig == nil || s.onb == nil {
		s.notFound(w, r)
		return
	}
	v, ok := s.traerLoad(w, r, c)
	if !ok {
		return
	}
	if v.Batch.State == migrate.BatchDraft {
		if !s.traerReady(w, r) {
			return
		}
		s.renderTraerChoose(w, r, u, v, nil, "", http.StatusOK)
		return
	}
	s.render(w, r, http.StatusOK, traerStatusPage(s.traerStatusVM(w, r, u, v, false)))
}

func (s *Server) traerStatus(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.mig == nil || s.onb == nil {
		s.notFound(w, r)
		return
	}
	v, ok := s.traerLoad(w, r, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, traerPanel(s.traerStatusVM(w, r, u, v, true)))
}

func (s *Server) traerStatusVM(w http.ResponseWriter, r *http.Request, u store.User, v migrate.BatchView, panel bool) TraerStatusVM {
	b := v.Batch
	vm := TraerStatusVM{Href: "/traer/" + b.ID.String(), Account: traerOriginLabel(b.Provider) + " · " + b.Account, OrgName: v.Org.Name,
		Detail: motivo.Limpio(b.Detail), Live: b.State == migrate.BatchRunning, NeedsToken: b.HadToken, Panel: panel}
	left := 0
	for _, it := range v.Items {
		if !it.Selected {
			continue
		}
		row := TraerRow{Path: it.Path, Kind: "pendiente", Label: "En espera", Error: motivo.Limpio(it.Error)}
		if it.MigrationID != nil {
			row.Href = "/migraciones/" + it.MigrationID.String()
		}
		switch it.State {
		case migrate.ItemRunning:
			row.Kind, row.Label = "curso", "Trayendo"
		case migrate.ItemDone:
			row.Kind, row.Label = "hecho", "Traído"
			vm.Finished++
		case migrate.ItemFailed:
			row.Kind, row.Label = "fallo", "Falló"
			vm.Finished++
			left++
		case migrate.ItemCanceled:
			row.Kind, row.Label = "omitida", "Cancelado"
			vm.Finished++
			left++
		}
		vm.Total++
		vm.Rows = append(vm.Rows, row)
	}
	vm.CanCancel = vm.Live
	vm.CanResume = !vm.Live && left > 0 && !s.mig.Off && onboarding.GitImportOpen()
	if !panel {
		vm.Page = s.pageFor(w, r, u, "Traer "+vm.Account, "proyectos", Crumb{Label: "Traer una cuenta", Href: "/traer"}, Crumb{Label: b.Account})
	}
	return vm
}

var traerVisibility = map[string]string{authz.VisPublic: "Público", authz.VisInternal: "Interno", authz.VisPrivate: "Privado"}

// traerChoice lee del formulario lo elegido.
func traerChoice(r *http.Request) migrate.AccountChoice {
	in := migrate.AccountChoice{Visibility: formVal(r, "visibilidad"), IncludeClosed: r.PostFormValue("cerrados") != ""}
	for _, raw := range r.PostForm["repo"] {
		if id, err := uuid.Parse(raw); err == nil {
			in.Selected = append(in.Selected, id)
		}
	}
	for _, p := range migrate.Pieces {
		if r.PostFormValue("pieza-"+p) != "" {
			in.Pieces = append(in.Pieces, p)
		}
	}
	return in
}

// renderTraerChoose pinta la lista. in son las elecciones que ya se habían hecho (nil: la primera vez).
func (s *Server) renderTraerChoose(w http.ResponseWriter, r *http.Request, u store.User, v migrate.BatchView, in *migrate.AccountChoice, msg string, status int) {
	b := v.Batch
	vm := TraerChooseVM{Href: "/traer/" + b.ID.String(), Account: b.Account, Origin: traerOriginLabel(b.Provider), OrgName: v.Org.Name,
		Truncated: b.Truncated, Error: msg, Closed: true}
	picked := map[uuid.UUID]bool{}
	checked := map[string]bool{}
	var ceiling string
	if in == nil {
		// Se marca la de la organización: cada repositorio entra además, como mucho, con la que tiene en el origen.
		ceiling = s.proposedVisibility(r.Context(), v.Org)
		for _, p := range migrate.Pieces {
			checked[p] = true
		}
	} else {
		for _, id := range in.Selected {
			picked[id] = true
		}
		for _, p := range in.Pieces {
			checked[p] = true
		}
		ceiling, vm.Closed = in.Visibility, in.IncludeClosed
	}
	var known int64
	unknown := 0
	for _, it := range v.Items {
		row := TraerRepo{ID: it.ID.String(), Path: it.Path, Name: it.Name, Size: "sin tamaño conocido", Visibility: traerVisibility[it.Visibility], Checked: picked[it.ID]}
		if it.SizeBytes != nil {
			row.Size = quota.Size(*it.SizeBytes)
			known += *it.SizeBytes
		} else {
			unknown++
		}
		var notes []string
		if it.IsArchived {
			notes = append(notes, "archivado")
		}
		if it.IsFork {
			notes = append(notes, "derivado de otro")
		}
		if it.IsEmpty {
			notes = append(notes, "vacío")
		}
		if v.Taken[it.Name] {
			notes = append(notes, "ya hay un proyecto «"+it.Name+"»")
		}
		row.Note = strings.Join(notes, ", ")
		if in == nil {
			row.Checked = !it.IsArchived && !it.IsFork && !it.IsEmpty && !v.Taken[it.Name]
		}
		vm.Repos = append(vm.Repos, row)
	}
	vm.Total = migrate.AccountSize{Repos: len(v.Items), Known: known, Unknown: unknown, Free: v.Free, Limited: v.Limited}.Text()
	vm.Pieces = pieceOptions(b.Provider, checked, migrate.TargetNew)
	vm.Vis = visOptions(ceiling)
	vm.Page = s.pageFor(w, r, u, "Elegir repositorios", "proyectos", Crumb{Label: "Traer una cuenta", Href: "/traer"}, Crumb{Label: b.Account})
	s.render(w, r, status, traerChoosePage(vm))
}

// traerStart primero dice cuánto ocupará lo elegido y, confirmado, lo pone en la cola.
func (s *Server) traerStart(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.traerReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	v, ok := s.traerLoad(w, r, c)
	if !ok {
		return
	}
	in := traerChoice(r)
	refuse := func(err error) {
		msg, status := s.userMessage(err)
		s.renderTraerChoose(w, r, u, v, &in, msg, limitStatus(w, r, err, status))
	}
	confirmed := r.PostFormValue("confirmar") != ""
	if confirmed {
		if !s.confirmedPublic(w, r, u) {
			return
		}
		if _, err := s.mig.StartAccount(r.Context(), c, v.Batch.ID, in); err != nil {
			refuse(err)
			return
		}
		http.Redirect(w, r, "/traer/"+v.Batch.ID.String(), http.StatusSeeOther)
		return
	}
	size, err := s.mig.SizeAccount(r.Context(), c, v.Batch.ID, in)
	if err != nil {
		refuse(err)
		return
	}
	fits := " Cabe."
	if size.Unknown > 0 {
		fits = " Lo que tiene tamaño conocido cabe."
	}
	vm := TraerConfirmVM{Href: "/traer/" + v.Batch.ID.String(), Summary: size.Text() + fits, OrgName: v.Org.Name}
	want := map[uuid.UUID]bool{}
	for _, id := range in.Selected {
		want[id] = true
	}
	for _, it := range v.Items {
		if want[it.ID] {
			vm.Repos = append(vm.Repos, it.Path+" como "+v.Org.Slug+"/"+it.Name)
			vm.Fields = append(vm.Fields, TraerField{"repo", it.ID.String()})
		}
	}
	for _, p := range in.Pieces {
		vm.Fields = append(vm.Fields, TraerField{"pieza-" + p, "1"})
	}
	if in.IncludeClosed {
		vm.Fields = append(vm.Fields, TraerField{"cerrados", "1"})
	}
	vm.Fields = append(vm.Fields, TraerField{"visibilidad", in.Visibility}, TraerField{"confirmar", "1"})
	vm.Page = s.pageFor(w, r, u, "Antes de empezar", "proyectos", Crumb{Label: "Traer una cuenta", Href: "/traer"}, Crumb{Label: v.Batch.Account})
	s.render(w, r, http.StatusOK, traerConfirmPage(vm))
}

func (s *Server) traerResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.traerReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	noStore(w)
	err := s.mig.ResumeAccount(r.Context(), c, id, r.PostFormValue("token"))
	s.finish(w, r, "/traer/"+id.String(), err, "Reanudada: sigue con los que faltaban.")
}

func (s *Server) traerCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.mig == nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	v, err := s.mig.Account(r.Context(), c, id)
	to := "/traer/" + id.String()
	if err == nil && v.Batch.State == migrate.BatchDraft {
		to = "/traer"
	}
	if err == nil {
		err = s.mig.CancelAccount(r.Context(), c, id)
	}
	s.finish(w, r, to, err, "Cancelada. Lo ya traído se queda.")
}
