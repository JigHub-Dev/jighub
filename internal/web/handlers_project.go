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
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/web/vistas/vrevision"
	"jighub/internal/web/vistas/vtrabajo"
)

// projectsPerPage acota la lista: cada fila pregunta a jig por su estado.
const projectsPerPage = 50

func (s *Server) projectList(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	vm := vcuentas.ProjectsVM{Page: vbase.Page{Title: textos.ComunProyectos.T(ctx), User: &u, Active: "proyectos", Crumbs: []vbase.Crumb{{Label: textos.ComunProyectos.T(ctx)}}}}
	vm.FlashKind, vm.Flash = s.avisoTake(w, r) // aquí se llega al borrar un proyecto: el aviso dice dónde quedó el respaldo
	if err := s.syncProjects(ctx); err != nil {
		vm.Error = textos.IssuesNJigNoRespondeLista.T(ctx)
	}
	projects, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerProyectosLista.T(ctx), err.Error())
		return
	}
	orgs, err := s.orgsOf(ctx, projects)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerProyectosLista.T(ctx), err.Error())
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
			vm.Items[i].Err = textos.IssuesNSinDatosAhora.T(ctx)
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

// dbPage es projectPage para las pantallas cuyo contenido vive en la base (issues, propuestas, versiones y etiquetas): si jig
// no contesta se pintan igual, con Status a nil y un aviso.
func (s *Server) dbPage(ctx context.Context, ref vbase.ProjectRef, u *store.User, active, title string, crumbs ...vbase.Crumb) (vbase.Page, error) {
	pg, err := s.projectPage(ctx, ref, u, active, title, crumbs...)
	if err == nil || !errors.Is(err, jigd.ErrUnavailable) && !isLimited(err) {
		return pg, err
	}
	slog.WarnContext(ctx, "se pinta la página sin el código", "proyecto", ref.Project.Slug, "error", err)
	pg = vbase.Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: active, Flash: textos.IssuesNSinCodigo.T(ctx), FlashKind: "aviso"}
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
	pg, err := s.projectPage(ctx, ref, u, "tronco", textos.ComunTronco.T(ctx), vbase.Crumb{Label: textos.ComunTronco.T(ctx)})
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
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerIndice.T(ctx), err.Error())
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
	pg, err := s.projectPage(ctx, ref, u, "tronco", "@"+strconv.FormatUint(tx, 10), vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: "@" + strconv.FormatUint(tx, 10)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if tx > pg.Status.Tip {
		s.fail(w, r, http.StatusNotFound, textos.IssuesNCambioNoExiste.T(ctx), textos.IssuesNTroncoVaEn.T(ctx, "@"+strconv.FormatUint(pg.Status.Tip, 10)))
		return
	}
	member := s.isMember(ctx, ref.Project, u)
	c, err := s.loadChange(ctx, ref.Project, *pg.Status, tx, member)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vbase.ChangeVM{Change: c, Tab: tab, Base: ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10)}
	var changed []string
	if tab == "resumen" {
		vm.Listed = c.Files[:min(len(c.Files), touchedListed)]
		changed = make([]string, 0, len(c.Files))
		for _, f := range c.Files {
			changed = append(changed, f.Path)
		}
	}
	// Lo que no depende de la conversación se lee a la vez que ella: cada lectura escribe solo sus campos.
	lecturas := []func(context.Context) error{
		func(lectura context.Context) error {
			vm.Autoria = s.autoriaDeCambio(lectura, ref, u, c.Show.Record)
			s.signChange(lectura, ref.Project.ID, &vm) // solo lo que se pinta: c sigue como lo da jig
			return nil
		},
		func(lectura context.Context) error {
			vm.RequestHref = s.requestLinks(lectura, ref, u, []uint64{tx})[tx]
			return nil
		},
		func(lectura context.Context) error {
			releases, err := s.changeReleases(lectura, ref, tx)
			if err != nil {
				s.logErr(r, err)
			}
			vm.Releases = releases
			return nil
		},
		func(lectura context.Context) error {
			vm.Change.Autolinks = s.conv.Autolinks(lectura, ref.Project.ID)
			return nil
		},
	}
	if member { // quién gastó qué es de los miembros (gasto.go)
		lecturas = append(lecturas, func(lectura context.Context) error {
			vm.Gasto = s.changeTokenUsage(r.WithContext(lectura), ref, tx)
			return nil
		})
	}
	if s.can(ctx, u, authz.ProjectLand, ref) {
		lecturas = append(lecturas, func(lectura context.Context) error {
			vm.NextUnreviewed = s.nextUnreviewed(lectura, ref, tx)
			return nil
		})
	}
	if member && s.deploys != nil { // en qué entornos está (despliegues.go)
		lecturas = append(lecturas, func(lectura context.Context) error {
			envs, err := s.deploys.Where(lectura, ref.Project, tx)
			if err != nil {
				s.logErr(r, err)
			}
			vm.Envs = envs
			return nil
		})
	}
	if tab == "resumen" && u != nil && ref.Trunk == "" { // el índice de rutas es el de principal
		lecturas = append(lecturas, func(lectura context.Context) error {
			vm.Missing = s.missingFrom(lectura, ref.Project, tx-1, changed, vbase.CodeLinks{Base: ref.Base(), Tx: tx, AtTip: true})
			return nil
		})
	}
	var prueba *vrevision.PruebaCambio
	if tab == "resumen" {
		lecturas = append(lecturas,
			func(lectura context.Context) error {
				prueba = s.leerPrueba(lectura, ref, tx)
				return nil
			},
			func(lectura context.Context) error {
				vm.Checks, vm.ChecksUnread = s.changeChecks(lectura, ref.Project, tx, checks.Sight(s.analysisMay(lectura, u, ref)))
				return nil
			},
			func(lectura context.Context) error {
				vm.Analysis = s.changeAnalysis(lectura, ref, u, tx, changed)
				return nil
			},
			func(lectura context.Context) error {
				vm.Tests = s.changeTestResults(lectura, ref, u, tx)
				return nil
			},
			func(lectura context.Context) error {
				vm.SinCheck = s.sinCheckDeCambio(lectura, ref.Project.ID, c.Show.Record)
				return nil
			},
		)
	}
	// `show` cuenta un renombre como un alta y una baja; la pestaña Archivos, como uno. Con las dos cosas se pregunta al diff.
	var diff jigd.Diff
	if jigd.HayAltaYBaja(c.Files) {
		lecturas = append(lecturas, func(lectura context.Context) error {
			d, err := s.changeDiff(lectura, ref, tx)
			if err != nil {
				s.logErr(r, err)
			}
			diff = d
			return nil
		})
	}
	var purgas *purgasDeRevision
	if who, ok := s.purgerOf(ctx, r, ref, u); ok {
		purgas = &purgasDeRevision{s: s, ref: ref, tx: tx, who: who, own: map[string]bool{}}
	}
	x, err := s.loadConv(ctx, ref, u, c, convRequest(r), reviewRequest(r), purgas, lecturas...)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerConversacion.T(ctx), err.Error())
		return
	}
	pintarNotas(ctx, &vm.Change)
	if purgas != nil {
		if x.Purge, err = purgas.botones(); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerRevisiones.T(ctx), err.Error())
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
	if kind, text := s.takeIssueFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if kind, text := s.avisoTake(w, r); text != "" { // los avisos del `land` al guardar o subir desde la web
		pg.Flash, pg.FlashKind = text, kind
	}
	if tab == "resumen" {
		pg.Meta = s.metaChange(r.Context(), ref, u, tx, c)
	}
	vm.Page, vm.X, vm.Change.Approval = pg, x, c.Approval
	vm.Change.Files = jigd.ConRenombres(vm.Change.Files, diff)
	if tab == "resumen" {
		vm.Listed = vm.Change.Files[:min(len(vm.Change.Files), touchedListed)]
	}
	vm.Origin = declaredOrigin(ctx, c.Show.Record, member)
	vm.RevertHref = s.revertHref(r, ref, u, tx)
	vm.FormatHref = s.formatHref(r, ref, u, tx)
	if p := ref.Project; u != nil && ref.Trunk == "" && p.OriginTx != nil && int64(tx) > *p.OriginTx {
		if o, org := s.visibleOrigin(r.Context(), p, u); o != nil {
			vm.ProposeHref, vm.ProposeTo = s.proposeOriginHref(r.Context(), ref, u, *o, *org), ui.FullName(org.Slug, o.Slug)
		}
	}
	if tab == "archivos" {
		vm.DiffAnalysis = s.analysisDiffHref(ctx, ref, u, vm.Base)
		vm.DiffMine = s.mineHref(u, vm.Base)
		vm.UndoHref, vm.BringHref = s.patchHrefs(r, ref, u, tx)
	}
	vm.CarryHref = s.carryHref(r, ref, u, tx, vm.Releases != nil)
	if tab == "resumen" {
		if member && (c.State.Kind == "en-rojo" || c.State.Kind == "revertido") {
			vm.RunLog = s.changeRunLog(r, ref.Project, tx)
			if cov, err := s.loadCoverage(ctx, ref.Project, tx); err == nil && cov.FailedIn != nil {
				vm.RunFailures = cov.Failures
			}
		}
		got := s.debiles(ctx, ref, tx, changed)
		vm.Debiles, vm.PruebasNuevas = debilesVM(ctx, ref, tx, got.Avisos), got.Nuevas
		vm.CITokenHref = s.ciTokenHref(ctx, ref, u)
		if id := c.Show.ServerSaw.BatchID; id != 0 && s.isMember(ctx, ref.Project, u) {
			vm.Batch = s.batchOf(ctx, ref, id)
		}
		if prueba.Comprobado = vrevision.ComprobadoDe(vm); !prueba.Vacia() {
			vm.Prueba = vrevision.PruebaDelCambio(prueba)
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
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.IssuesNRutaInvalida.T(r.Context())})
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
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.IssuesNArchivoNoEsta.T(r.Context())})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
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
		s.fragment(w, r, http.StatusServiceUnavailable, vtrabajo.StatusDown(ref))
		return
	}
	if v := r.URL.Query().Get("vista"); v == "codigo" || v == "inicio" {
		h := s.codeHealth(r.Context(), ref, st)
		h.Personas = v == "inicio"
		s.render(w, r, http.StatusOK, vbase.CodeStatus(h))
		return
	}
	s.fragment(w, r, http.StatusOK, vtrabajo.StatusStrip(ref, st))
}
