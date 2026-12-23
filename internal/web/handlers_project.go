package web

import (
	"context"
	"errors"
	"github.com/a-h/templ"
	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/participantes"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Page reúne lo que todas las páginas de la aplicación comparten para armar el shell.
type Page struct {
	Title  string
	User   *store.User
	Proj   *ProjectRef
	Status *Status
	Active string // código, tronco, ...
	Crumbs []Crumb
	// Flash es un aviso de una sola vez tras un formulario.
	Flash     string
	FlashKind string
	// CanSettings muestra «Ajustes» en la navegación del proyecto (mantenedores y dueños).
	CanSettings bool
	// Visitante pone la cabecera mínima del inicio sin cuenta.
	Visitante bool
	// SesionSinLeer: la página sale sin haber leído la sesión (rechazo temprano, base caída): no ofrece «Entrar».
	SesionSinLeer bool
	// Tronco es el aviso de que se mira un tronco distinto de principal; nil en principal (code_troncos.go).
	Tronco *TroncoVM
	// MotiveRefs son las referencias automáticas con que se pintan los motivos de sus listas (referencias.go).
	MotiveRefs []md.Autolink
	// NoFreezeBanner: la página ya enseña las ventanas de congelación (congelacion.go).
	NoFreezeBanner bool
	// Meta son los metadatos de buscador y tarjeta social; nil = noindex (seo.go). shellProps los descarta si hay sesión o el proyecto no es público.
	Meta *ui.Meta
}

// Crumb es una miga de pan.
type Crumb struct {
	Label string
	Href  string
}

// AuthPage es el dato de las pantallas de entrada y registro.
type AuthPage struct {
	Title  string
	Origin string
	// Providers son los botones «Entrar con …» de los proveedores configurados; Notice es un aviso de una entrada anterior.
	Providers  []ProviderLink
	Notice     string
	NoticeKind string
	// Signup es la política de altas (JIGHUB_SIGNUP): qué se le dice a quien no tiene cuenta.
	Signup string
	// SSO muestra el botón «Entrar con inicio de sesión único»: hay alguna conexión activa en esta instalación (sso.go).
	SSO bool
	// Terms es la versión de las condiciones que acepta quien cree una cuenta desde esta pantalla (legal.go); vacía si no se piden.
	// Abuse: hay un contacto de abuso que enseñar.
	Terms string
	Abuse bool
}

// ProjectsVM es el dato de la lista de proyectos.
type ProjectsVM struct {
	Page
	Items []ProjectItem
	Error string
	// NeedsOrg: en la nube, la cuenta todavía no tiene organización donde crear proyectos.
	NeedsOrg bool
	// VariasOrgs: la lista mezcla organizaciones, así que cada nombre lleva la suya delante (dos «app» no se distinguen solos).
	VariasOrgs bool
	// StrongAuth son las organizaciones cerradas para la cuenta por falta de un segundo factor (dospasos.go).
	StrongAuth []string
	Invited    int      // invitaciones que la persona tiene por contestar (la nube)
	NoAccess   []string // organizaciones suyas de las que no ve ningún proyecto
	PageNum    int      // página de la lista, desde 1
	Pages      int
}

// projectsPerPage acota la lista: cada fila pregunta a jig por su estado.
const projectsPerPage = 50

// ProjectItem es un proyecto en la lista, con su estado vivo si jigd respondió.
type ProjectItem struct {
	Ref    ProjectRef
	Status *Status
	Err    string
	// DeletesAt: tiene un borrado programado para entonces (cero: no).
	DeletesAt time.Time
}

func (s *Server) projectList(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	vm := ProjectsVM{Page: Page{Title: "Proyectos", User: &u, Active: "proyectos", Crumbs: []Crumb{{Label: "Proyectos"}}}}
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
			vm.Items = append(vm.Items, ProjectItem{Ref: ProjectRef{Org: org, Project: p}})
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
	if invited, err := s.myInvites(ctx, u.ID); err == nil {
		vm.Invited = len(invited)
	}
	vm.NoAccess = s.orgsWithoutProjects(ctx, u.ID, projects)
	s.render(w, r, http.StatusOK, projectsPage(vm))
}

// ProjectPage arma el Page de una pantalla de proyecto y carga su estado vivo.
func (s *Server) projectPage(ctx context.Context, ref ProjectRef, u *store.User, active, title string, crumbs ...Crumb) (Page, error) {
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		return Page{}, err
	}
	pg := Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Status: &st, Active: active}
	if u != nil {
		pg.CanSettings = s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project))
	}
	pg.Crumbs = append([]Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	pg.Tronco = s.trunkBanner(ctx, ref)
	return pg, nil
}

const noCodeNotice = "No podemos leer el código ahora. Los issues y la conversación sí funcionan."

// dbPage es projectPage para las pantallas cuyo contenido vive en la base (issues, propuestas, versiones y etiquetas): si jig
// no contesta se pintan igual, con Status a nil y un aviso.
func (s *Server) dbPage(ctx context.Context, ref ProjectRef, u *store.User, active, title string, crumbs ...Crumb) (Page, error) {
	pg, err := s.projectPage(ctx, ref, u, active, title, crumbs...)
	if err == nil || !errors.Is(err, jigd.ErrUnavailable) && !isLimited(err) {
		return pg, err
	}
	slog.WarnContext(ctx, "se pinta la página sin el código", "proyecto", ref.Project.Slug, "error", err)
	pg = Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: active, Flash: noCodeNotice, FlashKind: "aviso"}
	if u != nil {
		pg.CanSettings = s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectSettings, authz.ProjectRes(ref.Project))
	}
	pg.Crumbs = append([]Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, crumbs...)
	return pg, nil
}

// TrunkVM es el dato de la pestaña Tronco.
type TrunkVM struct {
	Page
	TrunkPage
	// RevertManyHref lleva a revertir varios cambios; vacío para quien no puede.
	RevertManyHref string
	// News es lo que entró desde la última visita (tronco_visita.go); nil: nada que decir.
	News *TrunkNewsVM
}

func (s *Server) trunk(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if name := trunkParam(r.URL.Query().Get("tronco")); name != "" { // otro tronco: se lee de jig (code_troncos.go)
		s.trunkLog(w, r, ref, u, name)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Tronco", Crumb{Label: "Tronco"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	to, _ := strconv.ParseUint(r.URL.Query().Get("hasta"), 10, 64)
	agent := strings.TrimSpace(r.URL.Query().Get("agente"))
	s.touch(ref)
	task, path := trunkQuery(r)
	extra, pathCut, err := s.trunkExtraSet(ctx, ref, task, path)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	tp, err := s.loadTrunkFiltered(ctx, ref, u, *pg.Status, to, agent, r.URL.Query().Get("q"), extra)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el índice del tronco", err.Error())
		return
	}
	s.decorateTrunk(ctx, ref, *pg.Status, &tp, task, path)
	tp.PathCut = pathCut
	tp.X.Markers = s.markerChips(ctx, ref, *pg.Status)
	tp.X.Refs = s.conv.Autolinks(ctx, ref.Project.ID)
	s.envChips(ctx, ref, u, tp.X.Markers)
	s.render(w, r, http.StatusOK, trunkPageView(TrunkVM{Page: pg, TrunkPage: tp, RevertManyHref: s.revertManyHref(r, ref, u), News: s.trunkNews(r, ref, u)}))
}

// ChangeVM es el dato de la página de un cambio.
type ChangeVM struct {
	Page
	Change
	Tab  string // resumen | archivos | revision
	Base string
	X    ChangeConv     // lo de jighub: conversación, etiquetas y revisión
	Cov  *jigd.Coverage // pestaña Pruebas: cómo lo cubrió el verificador (P4.5)
	// Missing es lo que suele entrar con estos archivos y no entró (code_history.go); solo principal y con sesión.
	Missing []MissingVM
	// Listed es el tramo de Files que pinta el resumen; Pag, por dónde va (cero: caben todos).
	Listed []jigd.Change
	Pag    FolderPage
	// Autoria es de qué cuentas es el cambio (autoria.go).
	Autoria AutoriaCambio
	// Gasto son los tokens que alguien anotó para este @N, con quién los envió (gasto.go). Vacío para quien no es miembro.
	Gasto []store.TokenUsageOfChangeRow
	// SinCheck es por qué entró sin comprobación previa (sin_check.go); vacío si no consta.
	SinCheck string
	// Batch es el lote de la cola de land en que entró, solo para miembros y mientras siga entre los 50 recientes de jigd.
	Batch *BatchRef
	// Checks son los estados que una CI externa reportó sobre el cambio (internal/checks).
	Checks []checks.Check
	// Analysis es lo que dicen los informes enviados sobre este @N (analisis_page.go); nil si no hay o no se pueden ver.
	Analysis *ChangeAnalysis
	// Tests son las pruebas enviadas sobre este @N (resultados_pruebas.go); nil si no hay o no se pueden ver.
	Tests *TestsVM
	// DiffAnalysis es de dónde saca la pestaña «Archivos» las líneas marcadas (analisis_diff.go); vacío: no hay.
	DiffAnalysis string
	// DiffMine es de dónde saca esa pestaña qué archivos son de quien mira (mios.go); vacío sin sesión.
	DiffMine string
	// RevertHref es la página para revertir el cambio; vacío para quien no puede.
	RevertHref string
	// FormatHref es la página para apuntarlo como cambio de solo formato; vacío para quien no puede.
	FormatHref string
	// CarryHref es la página para llevarlo a una versión (llevar.go); vacío para quien no puede o si no hay a dónde.
	CarryHref string
	// Envs son los entornos que tienen este cambio, solo para miembros (despliegues.go).
	Envs []deployments.Presence
	// Releases dice en qué versión publicada salió (versiones_incluido.go); nil si no hay nada que decir.
	Releases *ChangeReleases
	// CITokenHref lleva a crear el token de máquina de la CI, ya rellenado; vacío si la persona no puede reportar estados.
	CITokenHref string
	// NextUnreviewed es el cambio anterior que sigue sin revisar, para quien puede revisar; 0 si no hay.
	NextUnreviewed uint64
	// Extra son las acciones propias de la página para un comentario (voto y respuesta en una discusión); van en su fila.
	Extra func(conv.Comment) templ.Component
	// TitlesHref: en una propuesta, a dónde se eliminan los títulos anteriores (vacío: no puede, o no hay).
	TitlesHref string
	// AgentSummary es la tarjeta del resumen hecho por un agente (resumenes.go); nil: no hay.
	AgentSummary *SummaryVM
	// Unseen es el aviso de comentarios nuevos desde la última visita (visitas.go).
	Unseen *UnseenVM
	// Pinned es el comentario fijado y CanPin, si quien mira puede fijar (fijados.go).
	Pinned *PinVM
	CanPin bool
	// Participants es quién está en la conversación (participantes.go).
	Participants []participantes.Participant
	// Reminder es «Recordármelo» de quien mira (recordatorios.go).
	Reminder *ReminderVM
}

func (vm ChangeVM) extra(c conv.Comment) templ.Component {
	if vm.Extra == nil {
		return nil
	}
	return vm.Extra(c)
}

func parseTx(r *http.Request) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(r.PathValue("tx"), "@"), 10, 64)
	return n, err == nil && n > 0
}

func (s *Server) changePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, tab string) {
	ctx := r.Context()
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", "@"+strconv.FormatUint(tx, 10), Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: "@" + strconv.FormatUint(tx, 10)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if tx > pg.Status.Tip {
		s.fail(w, r, http.StatusNotFound, "Ese cambio todavía no existe", "El tronco va en @"+strconv.FormatUint(pg.Status.Tip, 10)+".")
		return
	}
	c, err := s.loadChange(ctx, ref.Project, *pg.Status, tx)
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
	member := s.isMember(ctx, ref.Project, u)
	if !member {
		// Que se aprobó y cuándo es público, y las zonas son del jig.toml; lo demás, de los miembros (authz.MembersOnly).
		if c.Approval != nil {
			c.Approval = &ChangeApproval{At: c.Approval.At}
		}
		for i := range c.Zones {
			c.Zones[i].Matched, c.Zones[i].More = nil, 0
		}
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if tab == "resumen" {
		pg.Meta = s.metaChange(ref, u, tx, c)
	}
	vm := ChangeVM{Page: pg, Change: c, Tab: tab, Base: ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10), X: x}
	vm.Autoria = s.autoriaDeCambio(ctx, ref, u, c.Show.Record)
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
	}
	vm.CarryHref = s.carryHref(r, ref, u, tx, vm.Releases != nil)
	if tab == "resumen" {
		vm.Listed, vm.Pag = folderPage(c.Files, r.URL.Query().Get("pagina"), vm.Base)
		vm.Checks = s.changeChecks(ctx, ref.Project, tx, checks.Sight(s.analysisMay(ctx, u, ref)))
		changed := make([]string, 0, len(c.Files))
		for _, f := range c.Files {
			changed = append(changed, f.Path)
		}
		vm.Analysis = s.changeAnalysis(ctx, ref, u, tx, changed)
		vm.Tests = s.changeTestResults(ctx, ref, u, tx)
		if u != nil && ref.Trunk == "" { // el índice de rutas es el de principal
			vm.Missing = s.missingFrom(ctx, ref.Project, tx-1, changed, codeLinks{Base: ref.Base(), Tx: tx, AtTip: true})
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
	s.render(w, r, http.StatusOK, changePageView(vm))
}

func (s *Server) changeSummary(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if n, ext, ok := cutPatch(r.PathValue("tx")); ok { // parche.go
		r.SetPathValue("tx", n)
		s.changePatch(w, r, ref, ext)
		return
	}
	s.changePage(w, r, ref, u, "resumen")
}

func (s *Server) changeFiles(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "archivos")
}

func (s *Server) changeReview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "revision")
}

// changeDiffJSON entrega el diff completo de un @N para la isla Preact. Un @N es inmutable: en un proyecto público el navegador lo guarda un día.
func (s *Server) changeDiffJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	_ = diffJSON(w, d)
}

func (s *Server) statusFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	st, err := s.loadStatus(r.Context(), ref.Project)
	if err != nil {
		s.render(w, r, http.StatusServiceUnavailable, statusDown(ref))
		return
	}
	if v := r.URL.Query().Get("vista"); v == "codigo" || v == "inicio" {
		h := s.codeHealth(r.Context(), ref, st)
		h.Personas = v == "inicio"
		s.render(w, r, http.StatusOK, codeStatus(h))
		return
	}
	s.render(w, r, http.StatusOK, statusStrip(ref, st))
}
