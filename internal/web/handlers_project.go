package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/web/vistas/vtrabajo"
)

// projectsPerPage acota la lista: cada fila pregunta a jig por su estado.
const projectsPerPage = 50

func (s *Server) projectList(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	vm := vcuentas.ProjectsVM{Page: vbase.Page{Title: "Proyectos", User: &u, Active: "proyectos", Crumbs: []vbase.Crumb{{Label: "Proyectos"}}}}
	vm.FlashKind, vm.Flash = s.avisoTake(w, r) // aquí se llega al borrar un proyecto: el aviso dice dónde quedó el respaldo
	if err := s.syncProjects(ctx); err != nil {
		vm.Error = "El servidor de jig no responde, así que la lista puede estar incompleta."
	}
	projects, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", err.Error())
		return
	}
	orgs, err := s.orgsOf(ctx, projects)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", err.Error())
		return
	}
	for _, p := range projects {
		if org, ok := orgs[p.OrgID]; ok {
			vm.Items = append(vm.Items, vcuentas.ProjectItem{Ref: vbase.ProjectRef{Org: org, Project: p}})
		}
	}
	for _, it := range vm.Items {
		vm.VariasOrgs = vm.VariasOrgs || it.Ref.Org.ID != vm.Items[0].Ref.Org.ID
	}
	if vm.VariasOrgs {
		sort.SliceStable(vm.Items, func(i, j int) bool {
			a, b := vm.Items[i].Ref, vm.Items[j].Ref
			return a.Org.Slug+"/"+a.Project.Name < b.Org.Slug+"/"+b.Project.Name
		})
	}
	// Se pinta una página; más allá de la última (o con una dirección escrita a mano), la que exista.
	vm.Pages = max((len(vm.Items)+projectsPerPage-1)/projectsPerPage, 1)
	vm.PageNum, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	vm.PageNum = min(max(vm.PageNum, 1), vm.Pages)
	from := (vm.PageNum - 1) * projectsPerPage
	vm.Items = vm.Items[from:min(from+projectsPerPage, len(vm.Items))]
	s.markScheduledDeletions(ctx, vm.Items)
	for i := range vm.Items {
		if st, err := s.loadStatus(ctx, vm.Items[i].Ref.Project); err == nil {
			vm.Items[i].Status = &st
		} else {
			vm.Items[i].Err = "sin datos por ahora"
		}
	}
	vm.NeedsOrg = s.needsOrg(ctx, u)
	vm.StrongAuth = s.strongAuthPending(ctx, u)
	s.deadEnds(ctx, u, projects, &vm)
	if invited, err := s.myInvites(ctx, u.ID); err == nil {
		vm.Invited = len(invited)
	}
	vm.NoAccess = s.orgsWithoutProjects(ctx, u.ID, projects)
	s.render(w, r, http.StatusOK, vtrabajo.ProjectsPage(vm))
}

// canCreateOrg dice si esta cuenta puede crear organizaciones en la instalación (accounts.CreateOrg decide de verdad).
func (s *Server) canCreateOrg(u store.User) bool { return s.cfg.OpenOrgs || u.IsInstanceAdmin }

// deadEnds marca lo que la lista tiene que explicar en vez de ofrecer crear: no estar en ninguna organización, o no tener dónde.
// Con un segundo factor o un SSO pendientes, lo que falta es eso y ya lo dice su aviso.
func (s *Server) deadEnds(ctx context.Context, u store.User, projects []store.Project, vm *vcuentas.ProjectsVM) {
	if vm.NeedsOrg || s.canCreateOrg(u) || len(vm.StrongAuth) > 0 || len(s.ssoPending(ctx, u.ID)) > 0 {
		return
	}
	if slices.ContainsFunc(projects, func(p store.Project) bool { return p.Visibility != authz.VisPublic }) {
		return
	}
	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		return
	}
	vm.NoOrg = len(orgs) == 0
	vm.CantCreate = len(s.derivableOrgs(ctx, u)) == 0
}

// ProjectPage arma el Page de una pantalla de proyecto y carga su estado vivo.
func (s *Server) projectPage(ctx context.Context, ref vbase.ProjectRef, u *store.User, active, title string, crumbs ...vbase.Crumb) (vbase.Page, error) {
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		return vbase.Page{}, err
	}
	pg := vbase.Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Status: &st, Active: active}
	if u != nil {
		pg.CanSettings = s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project))
	}
	pg.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	pg.Tronco = s.trunkBanner(ctx, ref)
	return pg, nil
}

const noCodeNotice = "No podemos leer el código ahora. Los issues y la conversación sí funcionan."

// dbPage es projectPage para las pantallas cuyo contenido vive en la base (issues, propuestas, versiones y etiquetas): si jig
// no contesta se pintan igual, con Status a nil y un aviso.
func (s *Server) dbPage(ctx context.Context, ref vbase.ProjectRef, u *store.User, active, title string, crumbs ...vbase.Crumb) (vbase.Page, error) {
	pg, err := s.projectPage(ctx, ref, u, active, title, crumbs...)
	if err == nil || !errors.Is(err, jigd.ErrUnavailable) && !isLimited(err) {
		return pg, err
	}
	slog.WarnContext(ctx, "se pinta la página sin el código", "proyecto", ref.Project.Slug, "error", err)
	pg = vbase.Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: active, Flash: noCodeNotice, FlashKind: "aviso"}
	if u != nil {
		pg.CanSettings = s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project))
	}
	pg.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	return pg, nil
}

func (s *Server) trunk(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if name := trunkParam(r.URL.Query().Get("tronco")); name != "" { // otro tronco: se lee de jig (code_troncos.go)
		s.trunkLog(w, r, ref, u, name)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Tronco", vbase.Crumb{Label: "Tronco"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	to, _ := strconv.ParseUint(r.URL.Query().Get("hasta"), 10, 64)
	agent := strings.TrimSpace(r.URL.Query().Get("agente"))
	s.touch(ref)
	task, path := trunkQuery(r)
	extra, pathCut, taskCut, err := s.trunkExtraSet(ctx, ref, task, path, to, pg.Status.Tip)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	tp, err := s.loadTrunkFiltered(ctx, ref, u, *pg.Status, to, agent, r.URL.Query().Get("q"), extra)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice del tronco", err.Error())
		return
	}
	if taskCut > tp.NextTo { // «Cambios más antiguos» sigue buscando desde donde se paró
		tp.NextTo, tp.X.Cut = taskCut, taskCut
	}
	s.decorateTrunk(ctx, ref, *pg.Status, &tp, task, path)
	tp.PathCut = pathCut
	tp.X.Markers = s.markerChips(ctx, ref, *pg.Status)
	tp.X.Refs = s.conv.Autolinks(ctx, ref.Project.ID)
	s.envChips(ctx, ref, u, tp.X.Markers)
	s.render(w, r, http.StatusOK, vtrabajo.TrunkPageView(vbase.TrunkVM{Page: pg, TrunkPage: tp, RevertManyHref: s.revertManyHref(r, ref, u), News: s.trunkNews(r, ref, u)}))
}

// touchedListed es cuántos archivos tocados lista el resumen de un cambio: un cambio de miles no alarga la columna.
const touchedListed = 30

func parseTx(r *http.Request) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(r.PathValue("tx"), "@"), 10, 64)
	return n, err == nil && n > 0
}

func (s *Server) changePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, tab string) {
	ctx := r.Context()
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", "@"+strconv.FormatUint(tx, 10), vbase.Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: "@" + strconv.FormatUint(tx, 10)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if tx > pg.Status.Tip {
		s.fail(w, r, http.StatusNotFound, "Ese cambio todavía no existe", "El tronco va en @"+strconv.FormatUint(pg.Status.Tip, 10)+".")
		return
	}
	member := s.isMember(ctx, ref.Project, u)
	c, err := s.loadChange(ctx, ref.Project, *pg.Status, tx, member)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	x, err := s.loadConv(ctx, ref, u, c, convRequest(r), reviewRequest(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la conversación", err.Error())
		return
	}
	if who, ok := s.purgerOf(ctx, r, ref, u); ok {
		if x.Purge, err = s.reviewPurges(ctx, ref, tx, who, x); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las revisiones", err.Error())
			return
		}
	}
	if !member {
		// Que se aprobó y cuándo es público, y las zonas son del jig.toml; lo demás, de los miembros (authz.MembersOnly).
		if c.Approval != nil {
			c.Approval = &vbase.ChangeApproval{At: c.Approval.At}
		}
		for i := range c.Zones {
			c.Zones[i].Matched, c.Zones[i].More = nil, 0
		}
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if kind, text := s.avisoTake(w, r); text != "" { // los avisos del `land` al guardar o subir desde la web
		pg.Flash, pg.FlashKind = text, kind
	}
	if tab == "resumen" {
		pg.Meta = s.metaChange(ref, u, tx, c)
	}
	vm := vbase.ChangeVM{Page: pg, Change: c, Tab: tab, Base: ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10), X: x}
	vm.Autoria = s.autoriaDeCambio(ctx, ref, u, c.Show.Record)
	s.signChange(ctx, ref.Project.ID, &vm) // solo lo que se pinta: c sigue como lo da jig
	vm.Origin = declaredOrigin(c.Show.Record, member)
	if member { // quién gastó qué es de los miembros (gasto.go)
		vm.Gasto = s.changeTokenUsage(r, ref, tx)
	}
	vm.RevertHref = s.revertHref(r, ref, u, tx)
	vm.FormatHref = s.formatHref(r, ref, u, tx)
	if x.CanWrite {
		vm.NextUnreviewed = s.nextUnreviewed(ctx, ref, tx)
	}
	if member && s.deploys != nil { // en qué entornos está (despliegues.go)
		if vm.Envs, err = s.deploys.Where(ctx, ref.Project, tx); err != nil {
			s.logErr(r, err)
		}
	}
	if vm.Releases, err = s.changeReleases(ctx, ref, tx); err != nil {
		s.logErr(r, err)
	}
	if tab == "archivos" {
		vm.DiffAnalysis = s.analysisDiffHref(ctx, ref, u, vm.Base)
		vm.DiffMine = s.mineHref(u, vm.Base)
		vm.UndoHref, vm.BringHref = s.patchHrefs(r, ref, u, tx)
	}
	vm.CarryHref = s.carryHref(r, ref, u, tx, vm.Releases != nil)
	if tab == "resumen" {
		vm.Listed = c.Files[:min(len(c.Files), touchedListed)]
		vm.Checks = s.changeChecks(ctx, ref.Project, tx, checks.Sight(s.analysisMay(ctx, u, ref)))
		changed := make([]string, 0, len(c.Files))
		for _, f := range c.Files {
			changed = append(changed, f.Path)
		}
		vm.Analysis = s.changeAnalysis(ctx, ref, u, tx, changed)
		vm.Tests = s.changeTestResults(ctx, ref, u, tx)
		if u != nil && ref.Trunk == "" { // el índice de rutas es el de principal
			vm.Missing = s.missingFrom(ctx, ref.Project, tx-1, changed, vbase.CodeLinks{Base: ref.Base(), Tx: tx, AtTip: true})
		}
		vm.SinCheck = s.sinCheckDeCambio(ctx, ref.Project.ID, c.Show.Record)
		vm.CITokenHref = s.ciTokenHref(ctx, ref, u)
		if id := c.Show.ServerSaw.BatchID; id != 0 && s.isMember(ctx, ref.Project, u) {
			vm.Batch = s.batchOf(ctx, ref, id)
		}
	}
	if tab == "pruebas" {
		cov, err := s.loadCoverage(ctx, ref.Project, tx)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		cov = coveredByGreen(cov, pg.Status)
		vm.Cov = &cov
	}
	s.render(w, r, http.StatusOK, vtrabajo.ChangePageView(vm))
}

func (s *Server) changeSummary(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if n, ext, ok := cutPatch(r.PathValue("tx")); ok { // parche.go
		r.SetPathValue("tx", n)
		s.changePatch(w, r, ref, ext)
		return
	}
	s.changePage(w, r, ref, u, "resumen")
}

func (s *Server) changeFiles(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "archivos")
}

func (s *Server) changeReview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "revision")
}

// changeDiffJSON entrega el diff completo de un @N para la isla Preact. Un @N es inmutable: en un proyecto público el navegador lo guarda un día.
func (s *Server) changeDiffJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	if r.URL.Query().Get("imagen") != "" {
		s.imageDiffJSON(r.Context(), w, r, ref, tx-1, tx, rel)
		return
	}
	if r.URL.Query().Get("celdas") != "" {
		s.cellsDiffJSON(r.Context(), w, r, ref, tx-1, tx, rel)
		return
	}
	if s.colourOff(w, r) {
		return
	}
	var d jigd.Diff
	colour := wantsColour(r) && rel != ""
	if colour {
		d, err = s.changeDiff(r.Context(), ref, tx) // ya en caché: es el diff que la isla pintó
		if err == nil && fileOf(d, rel).Diff == "" {
			d, err = s.fileDiff(r.Context(), ref, tx, rel)
		}
	} else if rel != "" {
		d, err = s.fileDiff(r.Context(), ref, tx, rel)
	} else {
		d, err = s.changeDiff(r.Context(), ref, tx)
	}
	if err != nil {
		if jigd.IsNotFound(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese archivo o ese cambio no están en el proyecto."})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.Plain(err)})
		return
	}
	cache := cacheSoloPublico(ref.Project, "private, max-age=86400")
	if colour {
		f := fileOf(d, rel)
		s.writeColour(w, r.Context(), cache, rel, f.OldPath, f.Diff)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	_ = diffJSON(w, d, s.symDiff(ref.Project).HunkContext(r.Context(), ref.Project, tx))
}

func (s *Server) statusFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	st, err := s.loadStatus(r.Context(), ref.Project)
	if err != nil {
		s.render(w, r, http.StatusServiceUnavailable, vtrabajo.StatusDown(ref))
		return
	}
	if v := r.URL.Query().Get("vista"); v == "codigo" || v == "inicio" {
		h := s.codeHealth(r.Context(), ref, st)
		h.Personas = v == "inicio"
		s.render(w, r, http.StatusOK, vbase.CodeStatus(h))
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.StatusStrip(ref, st))
}
