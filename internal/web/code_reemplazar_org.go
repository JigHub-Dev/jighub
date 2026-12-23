package web

// Buscar y reemplazar en varios proyectos de una organización (docs/diseno/CAMBIOS-EN-LOTE.md): se eligen proyectos en los que
// puedes escribir, se ve cuánto cambiaría en cada uno y se abre una propuesta por proyecto. Después, el estado de todas.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/escritura"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
)

const (
	replaceOrgListed = 200
	replaceOrgBudget = 20 * time.Second
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/reemplazar", s.acct(s.replaceOrgOpen))
		g.HandleFunc("POST /orgs/{org}/reemplazar", s.acct(s.replaceOrgPost))
		g.HandleFunc("GET /orgs/{org}/reemplazos", s.acct(s.replaceBatchesPage))
		g.HandleFunc("GET /orgs/{org}/reemplazos/{batch}", s.acct(s.replaceBatchPage))
	})
}

// ReplaceOrgProject es un proyecto de la lista y, si se miró, lo que cambiaría en él.
type ReplaceOrgProject struct {
	Slug, Name     string
	Chosen, Looked bool
	Tx             uint64
	Files, Matches int
	Detail, Href   string
}

// Ready dice que en este proyecto se puede abrir la propuesta.
func (p ReplaceOrgProject) Ready() bool {
	return p.Looked && p.Tx > 0 && p.Matches > 0 && p.Detail == ""
}

// ReplaceOrgVM es el formulario de varios proyectos.
type ReplaceOrgVM struct {
	Page
	Action, ListHref string
	Form             ReplaceForm
	Projects         []ReplaceOrgProject
	Previewed        bool
	Key, Motive      string
	Alert            string
}

// Ready cuenta los proyectos en los que hay algo que proponer.
func (vm ReplaceOrgVM) Ready() int {
	n := 0
	for _, p := range vm.Projects {
		if p.Ready() {
			n++
		}
	}
	return n
}

// ReplaceBatchRow es un lote en la lista.
type ReplaceBatchRow struct {
	Title, Href, Summary string
	Created              time.Time
}

// ReplaceBatchesVM es la lista de lotes o, con Items, un lote.
type ReplaceBatchesVM struct {
	Page
	NewHref, ListHref, Title string
	Batches                  []ReplaceBatchRow
	Items                    []ReplaceBatchItem
}

// ReplaceBatchItem es un proyecto de un lote.
type ReplaceBatchItem struct {
	Project, Href, State, Detail, ProposalHref string
	Proposal                                   int
}

// mayReplaceIn son las puertas para proponer en lote en un proyecto: poder entrar cambios en él, sin estar archivado ni bloqueado.
func (s *Server) mayReplaceIn(ctx context.Context, u store.User, ref ProjectRef) bool {
	p := ref.Project
	if p.ArchivedAt.Valid || p.JigdDoubtMs != nil || !s.can(ctx, &u, authz.ProjectLand, ref) {
		return false
	}
	if blocked, err := s.com.BlockedInProject(ctx, p.ID, u); err != nil || blocked {
		return false
	}
	return s.com.CheckOrgBlock(ctx, p, u) == nil
}

// writableIn son los proyectos de la organización en los que u puede proponer en lote, por nombre.
func (s *Server) writableIn(ctx context.Context, u store.User, c accounts.Caller, org store.Organization) ([]store.Project, error) {
	visible, err := s.authz.ReadableProjects(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	var out []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID && s.mayReplaceIn(ctx, u, ProjectRef{Org: org, Project: p}) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b store.Project) int { return strings.Compare(a.Slug, b.Slug) })
	return out[:min(len(out), replaceOrgListed)], nil
}

func (s *Server) replaceOrgVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, f ReplaceForm, chosen []string) (ReplaceOrgVM, store.Organization, []store.Project, bool) {
	var vm ReplaceOrgVM
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return vm, org, nil, false
	}
	projects, err := s.writableIn(r.Context(), u, c, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", "Vuelve a cargar la página.")
		return vm, org, nil, false
	}
	base := "/orgs/" + escape(org.Slug)
	vm = ReplaceOrgVM{Page: s.pageFor(w, r, u, "Reemplazar en varios proyectos · "+org.Name, "orgs",
		Crumb{Label: org.Name, Href: base}, Crumb{Label: "Reemplazar en varios proyectos"}),
		Action: base + "/reemplazar", ListHref: base + "/reemplazos", Form: f}
	for _, p := range projects {
		vm.Projects = append(vm.Projects, ReplaceOrgProject{Slug: p.Slug, Name: p.Name, Chosen: slices.Contains(chosen, p.Slug)})
	}
	return vm, org, projects, true
}

func (s *Server) replaceOrgOpen(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	q := r.URL.Query()
	chosen := q["p"]
	vm, org, projects, ok := s.replaceOrgVM(w, r, u, c, readReplaceForm(q.Get), chosen)
	if !ok {
		return
	}
	status := http.StatusOK
	switch {
	case vm.Form.Find == "":
	case len(chosen) == 0 || len(chosen) > reemplazo.MaxBatchProjects:
		status, vm.Alert = http.StatusUnprocessableEntity, "Marca de 1 a "+strconv.Itoa(reemplazo.MaxBatchProjects)+" proyectos."
	default:
		status = s.replaceOrgPreview(w, r, org, projects, &vm)
	}
	s.render(w, r, status, replaceOrgView(vm))
}

// replaceOrgPreview mira cada proyecto marcado y lo anota en vm.
func (s *Server) replaceOrgPreview(w http.ResponseWriter, r *http.Request, org store.Organization, projects []store.Project, vm *ReplaceOrgVM) int {
	ctx := r.Context()
	lim, err := s.restoreLimits(ctx, false)
	if err != nil {
		s.logErr(r, err)
		vm.Alert = "No se pudo mirar ahora. Vuelve a intentarlo."
		return http.StatusServiceUnavailable
	}
	o := vm.Form.options()
	start := time.Now()
	for i := range vm.Projects {
		row := &vm.Projects[i]
		if !row.Chosen {
			continue
		}
		row.Looked = true
		if time.Since(start) > replaceOrgBudget {
			row.Detail = "No dio tiempo: marca menos proyectos."
			continue
		}
		// projects y vm.Projects van en el mismo orden.
		plan, err := reemplazo.Run(ctx, reemplazo.Env{JD: s.jd, DB: s.pool}, projects[i], 0, o, lim)
		var bad *reemplazo.Invalid
		switch {
		case errors.As(err, &bad):
			vm.Alert = bad.Msg
			return http.StatusUnprocessableEntity
		case err != nil:
			s.logErr(r, err)
			row.Detail = "No se pudo mirar ahora."
			continue
		}
		row.Tx, row.Files, row.Matches, row.Detail = plan.Tx, len(plan.Files), plan.Matches, plan.Incomplete
		query := url.Values{"buscar": {vm.Form.Find}, "nuevo": {vm.Form.With}, "modo": {vm.Form.Mode}, "rutas": {vm.Form.Paths}, "excluir": {vm.Form.Exclude},
			"en": {strconv.FormatUint(plan.Tx, 10)}} // el diff que se enseña es el de ese @N, el que se propondría
		if vm.Form.IgnoreCase {
			query.Set("sin_mayusculas", "1")
		}
		if vm.Form.Word {
			query.Set("palabra", "1")
		}
		row.Href = ProjectRef{Org: org, Project: projects[i]}.Base() + "/reemplazar?" + query.Encode()
	}
	vm.Previewed, vm.Motive, vm.Key = true, o.Motive(), uuid.NewString()
	return http.StatusOK
}

func (s *Server) replaceOrgPost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	f := readReplaceForm(r.PostFormValue)
	// Cada proyecto llega como «nombre@N»: lo que se confirma es lo que se vio.
	seen := map[string]uint64{}
	for _, v := range r.PostForm["ver"] {
		name, at, ok := strings.Cut(v, "@")
		if tx, err := strconv.ParseUint(at, 10, 63); ok && err == nil && tx > 0 {
			seen[name] = tx
		}
	}
	chosen := make([]string, 0, len(seen))
	for name := range seen {
		chosen = append(chosen, name)
	}
	vm, org, projects, ok := s.replaceOrgVM(w, r, u, c, f, chosen)
	if !ok {
		return
	}
	again := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, replaceOrgView(vm))
	}
	o := f.options()
	motive, key := strings.TrimSpace(r.PostFormValue("motivo")), r.PostFormValue("clave")
	var targets []reemplazo.Target
	byID := map[uuid.UUID]store.Project{}
	for _, p := range projects {
		if tx, ok := seen[p.Slug]; ok {
			targets = append(targets, reemplazo.Target{Project: p.ID, Slug: p.Slug, BaseTx: tx})
			byID[p.ID] = p
		}
	}
	if len(targets) == 0 || len(targets) > reemplazo.MaxBatchProjects || key == "" || len(key) > 100 {
		again(http.StatusUnprocessableEntity, "Vuelve a mirar los cambios y confirma otra vez. No se escribió nada.")
		return
	}
	if msg := checkEditMotive(editForm{Motive: motive}, true); msg != "" {
		again(http.StatusUnprocessableEntity, msg)
		return
	}
	if _, err := reemplazo.Compile(ctx, o); err != nil {
		again(http.StatusUnprocessableEntity, err.Error())
		return
	}
	lim, err := s.restoreLimits(ctx, false)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) {
		again(http.StatusTooManyRequests, overRate(w, r, save, u.ID.String(), editSaves))
		return
	}
	batch := reemplazo.BatchID(org.ID, u.ID, key, o)
	release, free := reemplazo.Claim(batch)
	if !free {
		again(http.StatusConflict, "Ese lote todavía se está proponiendo. Espera unos segundos y mira los lotes.")
		return
	}
	defer release()
	rows, err := reemplazo.Rows(ctx, s.pool, org.ID, batch)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el lote", "No se escribió nada.")
		return
	}
	before := make([]reemplazo.Item, len(rows))
	for i, row := range rows {
		before[i] = row.Item
	}
	_, err = reemplazo.RunBatch(ctx, targets, before,
		func(ctx context.Context, t reemplazo.Target, room int) (reemplazo.Item, bool) {
			return s.replaceOrgOne(ctx, u, ProjectRef{Org: org, Project: byID[t.Project]}, t.BaseTx, o, motive, clientIP(r), lim, room), false
		},
		func(ctx context.Context, it reemplazo.Item) error {
			return reemplazo.SaveItem(ctx, s.pool, batch, motive, it)
		})
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos anotar el lote", "Las propuestas ya creadas están en sus proyectos.")
		return
	}
	http.Redirect(w, r, vm.ListHref+"/"+batch.String(), http.StatusSeeOther)
}

// replaceOrgOne abre la propuesta de un proyecto, con room archivos como mucho. Las puertas del proyecto ya se miraron
// (writableIn).
func (s *Server) replaceOrgOne(ctx context.Context, u store.User, ref ProjectRef, tx uint64, o reemplazo.Options, motive, ip string, lim escritura.Limits, room int) reemplazo.Item {
	it := reemplazo.Item{BaseTx: tx, State: reemplazo.StateFailed}
	plan, err := reemplazo.Run(ctx, reemplazo.Env{JD: s.jd, DB: s.pool}, ref.Project, tx, o, lim)
	switch {
	case err != nil:
		it.Detail = "No se pudo calcular ahora. Repite el lote."
		return it
	case plan.Incomplete != "":
		it.Detail = plan.Incomplete
		return it
	case len(plan.Files) == 0:
		it.State = reemplazo.StateEmpty
		return it
	case len(plan.Files) > room:
		it.Detail = reemplazo.OverBatchCap
		return it
	}
	res, err := s.saveRequest(ctx, ref, u, escritura.Request{Base: plan.Tx, Motive: motive, Changes: plan.Changes(),
		Task: "Buscar y reemplazar en varios proyectos", Origin: "Reemplazo en varios proyectos desde la web de jighub."}, lim, false)
	var no *escritura.Refusal
	switch {
	case errors.As(err, &no):
		it.Detail = no.Msg
	case err != nil:
		it.Detail = "No se pudo proponer: ábrelo en el proyecto para ver por qué."
	default:
		it.State, it.Proposal, it.Files = reemplazo.StateProposed, res.Proposal, len(plan.Files)
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: "code.replace", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: ip,
			Detail: map[string]any{"via": "proposal", "proposal": res.Proposal, "files": len(plan.Files)}}.By(authz.ActorOf(u)))
	}
	return it
}

// replaceRows son las filas que quien mira puede ver: las de proyectos que puede leer y, sin propuesta, solo de aquellos en los
// que puede escribir (reemplazo.Row).
func (s *Server) replaceRows(w http.ResponseWriter, r *http.Request, c accounts.Caller, batch uuid.UUID) (store.Organization, []reemplazo.Row, bool) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return org, nil, false
	}
	rows, err := reemplazo.Rows(r.Context(), s.pool, org.ID, batch)
	visible, verr := s.authz.ReadableProjects(r.Context(), c.Actor)
	if err := errors.Join(err, verr); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los lotes", "Vuelve a cargar la página.")
		return org, nil, false
	}
	readable, writes := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, p := range visible {
		readable[p.ID] = true
		if p.OrgID == org.ID {
			writes[p.ID] = s.authz.Can(r.Context(), c.Actor, authz.ProjectLand, authz.ProjectRes(p))
		}
	}
	return org, slices.DeleteFunc(rows, func(row reemplazo.Row) bool {
		return !readable[row.Project] || row.ProposalState == "" && !writes[row.Project]
	}), true
}

var replaceStateLabels = map[string]string{
	"open": "Propuesta abierta", "merged": "Propuesta unida", "closed": "Propuesta cerrada",
	reemplazo.StateProposed: "Propuesta creada", reemplazo.StateEmpty: "Nada que reemplazar",
	reemplazo.StateFailed: "No se propuso", reemplazo.StatePending: "Pendiente",
}

func replaceRowState(row reemplazo.Row) string {
	if row.ProposalState != "" {
		return row.ProposalState
	}
	return row.State
}

func (s *Server) replaceBatchesPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, rows, ok := s.replaceRows(w, r, c, uuid.Nil)
	if !ok {
		return
	}
	base := "/orgs/" + escape(org.Slug)
	vm := ReplaceBatchesVM{Page: s.pageFor(w, r, u, "Lotes de reemplazo · "+org.Name, "orgs", Crumb{Label: org.Name, Href: base}, Crumb{Label: "Lotes de reemplazo"}),
		NewHref: base + "/reemplazar", ListHref: base + "/reemplazos", Title: "Lotes de reemplazo"}
	at := map[uuid.UUID]int{}
	var counts []map[string]int
	for _, row := range rows {
		i, ok := at[row.Batch]
		if !ok {
			i = len(vm.Batches)
			at[row.Batch] = i
			vm.Batches = append(vm.Batches, ReplaceBatchRow{Title: row.Title, Href: vm.ListHref + "/" + row.Batch.String(), Created: row.Created})
			counts = append(counts, map[string]int{})
		}
		counts[i][replaceRowState(row)]++
	}
	for i, n := range counts {
		var parts []string
		for _, state := range []string{"open", "merged", "closed", reemplazo.StateEmpty, reemplazo.StateFailed, reemplazo.StatePending} {
			if n[state] > 0 {
				parts = append(parts, strings.ToLower(replaceStateLabels[state])+": "+strconv.Itoa(n[state]))
			}
		}
		vm.Batches[i].Summary = strings.Join(parts, " · ")
	}
	s.render(w, r, http.StatusOK, replaceBatchesView(vm))
}

func (s *Server) replaceBatchPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("batch"))
	if err != nil || id == uuid.Nil {
		s.notFound(w, r)
		return
	}
	org, rows, ok := s.replaceRows(w, r, c, id)
	if !ok {
		return
	}
	if len(rows) == 0 {
		s.notFound(w, r)
		return
	}
	base := "/orgs/" + escape(org.Slug)
	vm := ReplaceBatchesVM{Page: s.pageFor(w, r, u, rows[0].Title+" · "+org.Name, "orgs", Crumb{Label: org.Name, Href: base},
		Crumb{Label: "Lotes de reemplazo", Href: base + "/reemplazos"}, Crumb{Label: rows[0].Title}),
		NewHref: base + "/reemplazar", ListHref: base + "/reemplazos", Title: rows[0].Title}
	for _, row := range rows {
		href := "/" + escape(org.Slug) + "/" + escape(row.Slug)
		x := ReplaceBatchItem{Project: row.Slug, Href: href, State: replaceStateLabels[replaceRowState(row)], Detail: row.Detail, Proposal: row.Proposal}
		if row.Proposal > 0 {
			x.ProposalHref = href + "/propuestas/" + strconv.Itoa(row.Proposal)
		}
		vm.Items = append(vm.Items, x)
	}
	s.render(w, r, http.StatusOK, replaceBatchesView(vm))
}
