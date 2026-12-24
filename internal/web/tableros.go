package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Tableros de planificación (docs/TABLEROS.md): /{org}/tableros. Permisos, todos por Can():
//   - leer un tablero: boards.Access.CanRead (public: cualquiera a quien la organización no deje fuera; internal: org.read; private: org.project.create o quien lo creó)
//   - ver un ítem: project.read del proyecto del issue (el tablero nunca amplía lo que se ve)
//   - cambiar el tablero, sus ítems, campos, vistas y reglas: org.project.create
//   - convertir un borrador en issue: además project.comment en el proyecto elegido

// boardCtx es lo que cada ruta de un tablero recibe ya resuelto.
type boardCtx struct {
	Org   store.Organization
	Board boards.Board
	User  *store.User
	Actor authz.Actor
	Edit  bool
}

func (c *boardCtx) base() string { return c.Board.Path(c.Org.Slug) }

func (c *boardCtx) conv() conv.Actor {
	if c.User == nil {
		return conv.System
	}
	return convActor(*c.User)
}

func (s *Server) boardAccess() boards.Access { return boards.Access{Authz: s.authz} }

// boardsState es lo que los tableros guardan en el Server: el servicio y su mux.
type boardsState struct {
	svc    *boards.Service
	mux    *http.ServeMux
	routes []string
}

// owns dice si la ruta es de un tablero: /{org}/tableros...
func (b boardsState) owns(r *http.Request) bool {
	if b.mux == nil {
		return false
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
	return len(parts) >= 2 && parts[1] == "tableros"
}

// serveBoards es la puerta de la organización para todo lo que cuelga de /{org}/tableros: la misma que la de sus proyectos y
// su página (strongAuthWall). Va delante del mux, así que una ruta nueva no puede quedarse fuera, y antes de buscar el
// tablero, así que responde lo mismo exista o no.
func (s *Server) serveBoards(w http.ResponseWriter, r *http.Request) {
	slug, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	org, err := s.q.GetOrgBySlug(r.Context(), slug)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.failClosed(w, r, err)
		return
	}
	if err == nil {
		var actor authz.Actor
		if u, ok := s.currentUser(r); ok {
			actor = authz.ActorOf(u)
		}
		if s.strongAuthWall(w, r, org, actor) {
			return
		}
	}
	s.boards.mux.ServeHTTP(w, r)
}

func init() {
	// Se engancha aquí (como las demás piezas) para no tocar New ni routes en server.go.
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.wireBoards()
		s.routesBoards()
		g.HandleFunc("GET /tableros", s.needUser(s.boardsHome))
	})
}

// wireBoards crea el servicio de tableros, lo engancha a issues (automatización) y a la API.
func (s *Server) wireBoards() {
	s.boards.svc = boards.New(s.pool, s.q, s.issues, s.labels)
	s.boards.svc.Hook()
	s.boards.svc.Conv = s.conv
	s.wireBoardProposals()
	s.api.SetBoards(api.BoardTools{Boards: s.boards.svc, Access: s.boardAccess()})
	s.wireAutomations()
}

// routesBoards registra las rutas de /{org}/tableros en su propio mux: un patrón «/{org}/tableros/{n}» chocaría con los
// «/{org}/{proj}/…» del proyecto, y el despachador (dispatch) manda aquí todo lo que lleve «tableros» de segundo segmento.
func (s *Server) routesBoards() {
	m := http.NewServeMux()
	handle := func(pattern string, h http.HandlerFunc) {
		s.boards.routes = append(s.boards.routes, pattern)
		m.HandleFunc(pattern, h)
	}
	const b = "/{org}/tableros"
	handle("GET "+b, s.boardsOrg(s.boardsList))
	handle("POST "+b, s.boardsOrg(s.boardCreate))
	rd := s.boardReader
	wr := s.boardWriter
	handle("GET "+b+"/{n}", rd(s.boardPage))
	handle("GET "+b+"/{n}/graficas", rd(s.boardCharts))
	handle("GET "+b+"/{n}/informes", rd(s.boardStatusPage)) // tableros_informes.go
	handle("POST "+b+"/{n}/informes", wr(s.boardStatusPost))
	handle("POST "+b+"/{n}/informes/{id}/borrar", wr(s.boardStatusDelete))
	handle("GET "+b+"/{n}/csv", rd(s.boardCSV(newWindowLimiter(vbase.CsvPerMinute, time.Minute)))) // tableros_csv.go
	handle("GET "+b+"/{n}/buscar", wr(s.boardSearch))
	handle("GET "+b+"/{n}/ajustes", wr(s.boardSettings))
	handle("POST "+b+"/{n}/ajustes", wr(s.boardUpdate))
	handle("POST "+b+"/{n}/archivar-solo", wr(s.boardArchiveAfter))
	handle("POST "+b+"/{n}/cerrar", wr(s.boardClose))
	handle("POST "+b+"/{n}/reabrir", wr(s.boardReopen))
	handle("POST "+b+"/{n}/borrar", wr(s.boardDelete))
	handle("POST "+b+"/{n}/copiar", wr(s.boardCopy))
	handle("POST "+b+"/{n}/items", wr(s.itemAdd))
	handle("POST "+b+"/{n}/anadir-busqueda", wr(s.boardAddMatching)) // tableros_por_busqueda.go
	handle("POST "+b+"/{n}/lote", wr(s.itemsBulk))                   // tableros_lote.go
	handle("POST "+b+"/{n}/items/{id}/quitar", wr(s.itemRemove))
	handle("POST "+b+"/{n}/items/{id}/desarchivar", wr(s.itemUnarchive))
	handle("POST "+b+"/{n}/items/{id}/valor", wr(s.itemValue))
	handle("POST "+b+"/{n}/items/{id}/mover", wr(s.itemMove))
	handle("POST "+b+"/{n}/items/{id}/convertir", wr(s.itemConvert))
	handle("POST "+b+"/{n}/items/{id}/borrador", wr(s.itemDraft))
	handle("POST "+b+"/{n}/campos", wr(s.fieldAdd))
	handle("POST "+b+"/{n}/campos/{id}/renombrar", wr(s.fieldRename))
	handle("POST "+b+"/{n}/campos/{id}/borrar", wr(s.fieldDelete))
	handle("POST "+b+"/{n}/campos/{id}/opciones", wr(s.optionAdd))
	handle("POST "+b+"/{n}/opciones/{id}/editar", wr(s.optionEdit))
	handle("POST "+b+"/{n}/opciones/{id}/borrar", wr(s.optionDelete))
	handle("POST "+b+"/{n}/campos/{id}/iteraciones", wr(s.iterationAdd))
	handle("POST "+b+"/{n}/iteraciones/{id}/editar", wr(s.iterationEdit))
	handle("POST "+b+"/{n}/iteraciones/{id}/borrar", wr(s.iterationDelete))
	handle("POST "+b+"/{n}/iteraciones/{id}/pasar", wr(s.iterationRollover))
	handle("POST "+b+"/{n}/reglas", wr(s.ruleSet))
	handle("POST "+b+"/{n}/columna", wr(s.columnAdd))
	handle("POST "+b+"/{n}/campos/{id}/limites", wr(s.columnLimits))
	handle("POST "+b+"/{n}/vistas", wr(s.viewAdd))
	handle("POST "+b+"/{n}/vistas/{id}", wr(s.viewSave))
	handle("POST "+b+"/{n}/vistas/{id}/borrar", wr(s.viewDelete))
	mine := s.boardKeeper // tableros_mias.go: las vistas de cada persona
	handle("POST "+b+"/{n}/mis-vistas", mine(s.myViewAdd))
	handle("POST "+b+"/{n}/mis-vistas/{id}", mine(s.myViewSave))
	handle("POST "+b+"/{n}/mis-vistas/{id}/nombre", mine(s.myViewRename))
	handle("POST "+b+"/{n}/mis-vistas/{id}/borrar", mine(s.myViewDelete))
	handle("POST "+b+"/{n}/mi-vista-por-omision", mine(s.myViewDefault))
	m.HandleFunc("/{org}/tableros/{rest...}", s.notFound)
	s.boards.mux = m
}

// ---------- envoltorios ----------

func (s *Server) boardsOrg(h func(w http.ResponseWriter, r *http.Request, org store.Organization, u *store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
		if err != nil {
			s.notFound(w, r)
			return
		}
		var up *store.User
		if u, ok := s.currentUser(r); ok {
			up = &u
		}
		h(w, r, org, up)
	}
}

func (s *Server) boardLoad(w http.ResponseWriter, r *http.Request) (*boardCtx, bool) {
	var c *boardCtx
	ok := false
	s.boardsOrg(func(w http.ResponseWriter, r *http.Request, org store.Organization, u *store.User) {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 {
			s.notFound(w, r)
			return
		}
		b, err := s.boards.svc.Get(r.Context(), org.ID, n)
		if err != nil {
			s.notFound(w, r)
			return
		}
		actor := actorOf(u)
		acc := s.boardAccess()
		if !acc.CanRead(r.Context(), actor, b) || s.hiddenPublicBoard(r.Context(), org, b, u) {
			s.notFound(w, r) // con sesión o sin ella, como un tablero que no existe
			return
		}
		c = &boardCtx{Org: org, Board: b, User: u, Actor: actor, Edit: u != nil && acc.CanEdit(r.Context(), actor, org.ID)}
		ok = true
	})(w, r)
	return c, ok
}

// hiddenPublicBoard dice si es un tablero «público» de una organización que quien mira no ve: nada público cuelga de una privada.
func (s *Server) hiddenPublicBoard(ctx context.Context, org store.Organization, b boards.Board, u *store.User) bool {
	return b.Visibility == authz.VisPublic && org.Private && !s.orgShown(ctx, org, u)
}

func (s *Server) boardReader(h func(w http.ResponseWriter, r *http.Request, c *boardCtx)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, ok := s.boardLoad(w, r); ok {
			h(w, r, c)
		}
	}
}

// boardWriter exige sesión y permiso de edición. Una petición de la isla (JSON) o de una celda (htmx) recibe el error como
// respuesta; un formulario recibe un aviso y vuelve a la página.
func (s *Server) boardWriter(h func(w http.ResponseWriter, r *http.Request, c *boardCtx)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.boardLoad(w, r)
		if !ok {
			return
		}
		if c.User == nil {
			if wantsJSON(r) {
				s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para participar."})
				return
			}
			s.toLogin(w, r)
			return
		}
		if !c.Edit {
			s.boardFail(w, r, c, errString("Cambiar un tablero pide ser mantenedor de la organización."), http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		}
		h(w, r, c)
	}
}

// boardFail responde un error al formato en que se pidió.
func (s *Server) boardFail(w http.ResponseWriter, r *http.Request, c *boardCtx, err error, code int) {
	msg := boardMsg(err)
	switch {
	case wantsJSON(r):
		s.writeJSON(w, code, map[string]string{"error": msg})
	case r.Header.Get("HX-Request") != "" && r.Header.Get("HX-Boosted") == "":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(msg))
	default:
		s.avisoSet(w, "aviso", msg)
		http.Redirect(w, r, s.boardBack(r, c), http.StatusSeeOther)
	}
}

// boardMsg es el texto que ve la persona: los errores del dominio ya están en español; lo demás es un fallo nuestro.
func boardMsg(err error) string {
	var es errString
	switch {
	case accounts.KindOf(err) != 0:
		return err.Error()
	case errors.As(err, &es):
		return err.Error()
	case isBoardErr(err):
		return err.Error()
	}
	slog.Error("tableros", "error", err)
	return "No se pudo completar. Es un fallo nuestro; inténtalo de nuevo."
}

func isBoardErr(err error) bool {
	for _, e := range []error{
		boards.ErrArchiveDays, boards.ErrNotFound, boards.ErrTitle, boards.ErrVisibility, boards.ErrPrivateOrg, boards.ErrAboveCap, boards.ErrClosed, boards.ErrItem, boards.ErrIssue, boards.ErrAlready,
		boards.ErrDraftTitle, boards.ErrLimit, boards.ErrNotDraft, boards.ErrDraftChanged, boards.ErrField, boards.ErrFieldName, boards.ErrFieldTaken, boards.ErrFieldKind,
		boards.ErrOption, boards.ErrOptionName, boards.ErrOptionTaken, boards.ErrColor, boards.ErrIteration, boards.ErrIterDays,
		boards.ErrDate, boards.ErrNumber, boards.ErrValue, boards.ErrView, boards.ErrViewName, boards.ErrLayout, boards.ErrRule,
		boards.ErrTrigger, boards.ErrAnchor, boards.ErrScale, boards.ErrMyViewLimit, boards.ErrViewTooBig, boards.ErrCopyTooBig, boards.ErrNoNextIteration, boards.ErrSameIteration, boards.ErrBulkNone, boards.ErrBulkMax, boards.ErrBulkAction, boards.ErrBulkValue,
		boards.ErrStatusValue, boards.ErrStatusBody, boards.ErrStatusDates, boards.ErrUpdate, boards.ErrMatchSearch, issues.ErrFilterTerms,
		issues.ErrTitle, issues.ErrStatus, issues.ErrSectionOff, conv.ErrTooLong,
	} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// boardBack es a dónde vuelve el navegador tras un formulario: la página de origen si es de este tablero.
func (s *Server) boardBack(r *http.Request, c *boardCtx) string {
	if v := r.FormValue("volver"); strings.HasPrefix(v, c.base()) && !strings.ContainsAny(v, "\r\n\\") {
		return v
	}
	return c.base()
}

// boardDone termina una escritura: con error lo dice; sin error, 204 (htmx), JSON o redirección con aviso.
func (s *Server) boardDone(w http.ResponseWriter, r *http.Request, c *boardCtx, err error, ok string) {
	if err != nil {
		code := http.StatusUnprocessableEntity
		if accounts.KindOf(err) != 0 { // los topes de texto
			code = accounts.HTTPStatus(err)
			tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		}
		s.boardFail(w, r, c, err, code)
		return
	}
	switch {
	case wantsJSON(r):
		s.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case r.Header.Get("HX-Request") != "" && r.Header.Get("HX-Boosted") == "":
		w.WriteHeader(http.StatusNoContent)
	default:
		if ok != "" {
			s.avisoSet(w, "ok", ok)
		}
		http.Redirect(w, r, s.boardBack(r, c), http.StatusSeeOther)
	}
}

func uuidParam(r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	return id, err == nil
}

// ---------- lista de tableros ----------

func (s *Server) boardsList(w http.ResponseWriter, r *http.Request, org store.Organization, u *store.User) {
	ctx := r.Context()
	actor := actorOf(u)
	acc := s.boardAccess()
	all, err := s.boards.svc.List(ctx, org.ID, acc.Readable(ctx, actor))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los tableros", err.Error())
		return
	}
	vm := vtrabajo.BoardsVM{Org: org, Base: "/" + org.Slug + "/tableros", CanCreate: u != nil && acc.CanEdit(ctx, actor, org.ID), CanPublish: u != nil && s.mayPublishBoard(ctx, u, org.ID)}
	for _, b := range all {
		if acc.CanRead(ctx, actor, b) && !s.hiddenPublicBoard(ctx, org, b, u) {
			vm.Items = append(vm.Items, b)
		}
	}
	// Sin tableros que enseñar, una organización que no se ve responde como una que no existe.
	if len(vm.Items) == 0 && !vm.CanCreate && !s.orgShown(ctx, org, u) {
		s.notFound(w, r)
		return
	}
	if u == nil && len(vm.Items) == 0 {
		s.toLogin(w, r)
		return
	}
	vm.Page = s.liteUser(w, r, u, "tableros", "Tableros de planificación", vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: "Tableros"})
	s.render(w, r, http.StatusOK, vtrabajo.BoardsListView(vm))
}

const onlyOwnerPublishes = "Hacer público un tablero pide ser dueño de la organización."

// mayPublishBoard aplica a un tablero la regla de un proyecto: lo hace público quien es dueño de la organización. Con un
// token pide además el permiso de publicar (authz.OrgBoardPublish).
func (s *Server) mayPublishBoard(ctx context.Context, u *store.User, org uuid.UUID) bool {
	return s.authz.Can(ctx, actorOf(u), authz.OrgBoardPublish, authz.OrgRes(org))
}

// boardItem es el ítem sobre el que se actúa. El de un proyecto que quien mira no puede leer no existe para él, igual que en la API.
func (s *Server) boardItem(w http.ResponseWriter, r *http.Request, c *boardCtx) (uuid.UUID, bool) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	it, err := s.boards.svc.ItemRow(r.Context(), c.Board, id)
	if err != nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	if it.ProjectID != nil {
		p, err := s.q.GetProjectByID(r.Context(), *it.ProjectID)
		if err != nil || !s.authz.Can(r.Context(), c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			s.notFound(w, r)
			return uuid.Nil, false
		}
	}
	return id, true
}

func (s *Server) boardCreate(w http.ResponseWriter, r *http.Request, org store.Organization, u *store.User) {
	if !s.orgShown(r.Context(), org, u) {
		s.notFound(w, r)
		return
	}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	base := "/" + org.Slug + "/tableros"
	if !s.boardAccess().CanEdit(ctx, actorOf(u), org.ID) {
		s.avisoSet(w, "aviso", "Crear un tablero pide ser mantenedor de la organización.")
		http.Redirect(w, r, base, http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_ = r.ParseForm()
	if formVal(r, "visibilidad") == authz.VisPublic && !s.mayPublishBoard(ctx, u, org.ID) {
		s.avisoSet(w, "aviso", onlyOwnerPublishes)
		http.Redirect(w, r, base, http.StatusSeeOther)
		return
	}
	b, err := s.boards.svc.Create(ctx, org.ID, convActor(*u), boards.BoardInput{Title: r.PostFormValue("titulo"), Description: r.PostFormValue("descripcion"), Visibility: r.PostFormValue("visibilidad")})
	if err != nil {
		s.avisoSet(w, "aviso", boardMsg(err))
		http.Redirect(w, r, base, http.StatusSeeOther)
		return
	}
	if b.Visibility == authz.VisPublic {
		s.boards.svc.VisibilityChanged(ctx, b, "", authz.ActorOf(*u))
	}
	s.avisoSet(w, "ok", "Tablero creado. Añade issues desde «Añadir ítems».")
	http.Redirect(w, r, b.Path(org.Slug), http.StatusSeeOther)
}

// ---------- ajustes del tablero (general) ----------

func (s *Server) boardUpdate(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	// Publicarlo se confirma; guardar otros datos de uno que ya es público, no.
	if c.Board.Visibility != authz.VisPublic && formVal(r, "visibilidad") == authz.VisPublic && !s.mayPublishBoard(r.Context(), c.User, c.Org.ID) {
		s.boardFail(w, r, c, errString(onlyOwnerPublishes), http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if r.PostForm.Has("titulo_antes") {
		ctx = boards.WithSeen(ctx, r.PostFormValue("titulo_antes"), r.PostFormValue("descripcion_antes"))
	}
	b, err := s.boards.svc.Update(ctx, c.Board, boards.BoardInput{Title: r.PostFormValue("titulo"), Description: r.PostFormValue("descripcion"), Visibility: r.PostFormValue("visibilidad")})
	if errors.Is(err, conv.ErrStale) {
		s.fail(w, r, http.StatusConflict, "El tablero no se guardó", "Alguien lo cambió mientras lo editabas. Copia lo que escribiste, recarga la página para ver la versión nueva y vuelve a guardar.")
		return
	}
	if err == nil {
		s.boards.svc.VisibilityChanged(r.Context(), b, c.Board.Visibility, c.Actor)
	}
	s.boardDone(w, r, c, err, "Tablero guardado.")
}

// boardArchiveAfter fija cuántos días después de cerrarse se archiva solo un issue (0: nunca).
func (s *Server) boardArchiveAfter(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	days, err := strconv.Atoi(r.PostFormValue("dias"))
	if err != nil {
		days = -1 // no es un número: el mismo aviso que un plazo fuera de rango
	}
	_, err = s.boards.svc.SetArchiveAfter(r.Context(), c.Board, days)
	s.boardDone(w, r, c, err, "Guardado.")
}

func (s *Server) boardClose(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_, err := s.boards.svc.SetClosed(r.Context(), c.Board, true)
	s.boardDone(w, r, c, err, "Tablero cerrado: se puede leer, pero ya no cambia.")
}

func (s *Server) boardReopen(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_, err := s.boards.svc.SetClosed(r.Context(), c.Board, false)
	s.boardDone(w, r, c, err, "Tablero reabierto.")
}

func (s *Server) boardDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	if err := s.boards.svc.Delete(r.Context(), c.Board); err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", "Tablero borrado. Los issues no se tocaron.")
	http.Redirect(w, r, "/"+c.Org.Slug+"/tableros", http.StatusSeeOther)
}

// boardCopy crea una copia (boards.Copy). wr ya exigió leer el original y poder cambiar tableros, que es lo que pide crear uno.
func (s *Server) boardCopy(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	_ = r.ParseForm()
	b, _, err := s.boards.svc.Copy(ctx, c.Board, c.conv(), boards.CopyOptions{
		Title: r.PostFormValue("titulo"), Drafts: r.PostFormValue("borradores") != "", Issues: r.PostFormValue("issues") != "",
		Readable: s.boardAccess().Readable(ctx, c.Actor),
	})
	if err != nil {
		s.boardDone(w, r, c, err, "")
		return
	}
	s.avisoSet(w, "ok", "Copia creada. Es privada; lo que cambies en ella no toca el original.")
	http.Redirect(w, r, b.Path(c.Org.Slug), http.StatusSeeOther)
}

// ---------- ítems ----------

// readableProjects son los proyectos de la organización que quien mira puede leer.
func (s *Server) readableProjects(ctx context.Context, c *boardCtx) []store.Project {
	ps, _ := s.authz.VisibleProjects(ctx, c.Actor)
	out := ps[:0:0]
	for _, p := range ps {
		if p.OrgID == c.Org.ID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Slug < out[b].Slug })
	return out
}

func (s *Server) itemAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	_ = r.ParseForm()
	actor := c.conv()
	if t := strings.TrimSpace(r.PostFormValue("borrador")); t != "" {
		_, err := s.boards.svc.AddDraft(ctx, c.Board, t, r.PostFormValue("texto"), actor)
		s.boardDone(w, r, c, err, "Borrador añadido.")
		return
	}
	projects := s.readableProjects(ctx, c)
	var found []boards.Match
	var problems []string
	if slug, n := r.PostFormValue("proyecto"), r.PostFormValue("numero"); slug != "" && n != "" {
		ms, err := s.boards.svc.SearchIssues(ctx, projects, slug+"#"+n, 2)
		if err != nil {
			s.boardFail(w, r, c, err, http.StatusInternalServerError)
			return
		}
		found = ms
	} else {
		var err error
		if found, problems, err = s.boards.svc.ResolveRefs(ctx, projects, r.PostFormValue("refs")); err != nil {
			s.boardFail(w, r, c, err, http.StatusInternalServerError)
			return
		}
	}
	added, already := 0, 0
	for _, m := range found {
		if _, err := s.boards.svc.AddIssue(ctx, c.Board, m.ProjectID, m.Number, actor); err != nil {
			if errors.Is(err, boards.ErrAlready) {
				already++
				continue
			}
			s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
			return
		}
		added++
	}
	switch {
	case len(found) == 0 && len(problems) == 0:
		s.boardFail(w, r, c, errString("Escribe qué añadir: #12, proyecto#12, la dirección de un issue o un título para el borrador."), http.StatusUnprocessableEntity)
	case len(problems) > 0:
		s.avisoSet(w, "aviso", "Añadí "+vbase.Plural(added, "issue", "issues")+". "+strings.Join(problems, "; ")+".")
		http.Redirect(w, r, s.boardBack(r, c), http.StatusSeeOther)
	case added == 0 && already > 0:
		s.boardFail(w, r, c, boards.ErrAlready, http.StatusUnprocessableEntity)
	default:
		s.boardDone(w, r, c, nil, "Añadí "+vbase.Plural(added, "issue", "issues")+".")
	}
}

func (s *Server) itemRemove(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := s.boardItem(w, r, c)
	if !ok {
		return
	}
	s.boardDone(w, r, c, s.boards.svc.Remove(r.Context(), c.Board, c.Actor, id), "Quité el ítem del tablero. El issue sigue donde estaba.")
}

func (s *Server) itemValue(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := s.boardItem(w, r, c)
	if !ok {
		return
	}
	field, err := uuid.Parse(r.PostFormValue("campo"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	arrival, closes, err := s.boards.svc.Arriving(r.Context(), c.Board, s.boardAccess().Readable(r.Context(), c.Actor), id, field, r.PostFormValue("valor"))
	if err == nil {
		err = s.boards.svc.SetValue(r.Context(), c.Board, id, field, r.PostFormValue("valor"), c.conv().Name)
	}
	msg := ""
	if err == nil && closes {
		msg, err = s.closeArrival(r.Context(), c, arrival)
	}
	s.boardDone(w, r, c, err, msg)
}

// itemMove es el destino del arrastre y de las teclas de la isla. JSON:
//
//	{"col": "<id de opción o iteración, o vacío>", "grupo": "<id del campo>", "antes": "<id del ítem>", "despues": "<id del ítem>"}
//
// «col» ausente deja el valor como está (solo se reordena dentro de la columna); «antes» o «despues» nombran el ítem junto al
// que queda la tarjeta en el orden manual (el servidor calcula la posición entre ese y su vecino, así dos personas moviendo a la
// vez no se pisan). Todo va en una transacción.
func (s *Server) itemMove(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := s.boardItem(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Col    *string `json:"col"`
		Group  string  `json:"grupo"`
		Before string  `json:"antes"`
		After  string  `json:"despues"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(r.Body).Decode(&in)
	} else {
		_ = r.ParseForm()
		if _, has := r.PostForm["col"]; has {
			v := r.PostFormValue("col")
			in.Col = &v
		}
		in.Group, in.Before, in.After = r.PostFormValue("grupo"), r.PostFormValue("antes"), r.PostFormValue("despues")
	}
	p := boards.Placement{ItemID: id}
	var err error
	if p.Before, err = optUUID(in.Before); err == nil {
		p.After, err = optUUID(in.After)
	}
	if err != nil {
		s.boardFail(w, r, c, boards.ErrAnchor, http.StatusUnprocessableEntity)
		return
	}
	if in.Col != nil {
		field, err := uuid.Parse(in.Group)
		if err != nil {
			s.boardFail(w, r, c, boards.ErrField, http.StatusUnprocessableEntity)
			return
		}
		p.SetValue, p.FieldID, p.Value = true, field, *in.Col
	}
	var arrival boards.Arrival
	closes := false
	if p.SetValue {
		arrival, closes, err = s.boards.svc.Arriving(r.Context(), c.Board, s.boardAccess().Readable(r.Context(), c.Actor), p.ItemID, p.FieldID, p.Value)
	}
	if err == nil {
		err = s.boards.svc.Place(r.Context(), c.Board, p, c.conv().Name)
	}
	msg := ""
	if err == nil && closes {
		msg, err = s.closeArrival(r.Context(), c, arrival)
	}
	s.boardDone(w, r, c, err, msg)
}

// closeArrival cierra el issue de una tarjeta que llegó a una columna que cierra, si quien la movió puede cerrarlo.
func (s *Server) closeArrival(ctx context.Context, c *boardCtx, a boards.Arrival) (string, error) {
	out, err := s.boards.svc.CloseArrived(ctx, c.Board, s.boardAccess(), c.Actor, c.conv(), []boards.Arrival{a})
	return out.CloseNotice(), err
}

// optUUID lee un id opcional: vacío es uuid.Nil.
func optUUID(v string) (uuid.UUID, error) {
	if strings.TrimSpace(v) == "" {
		return uuid.Nil, nil
	}
	return uuid.Parse(strings.TrimSpace(v))
}

func (s *Server) itemConvert(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	ctx := r.Context()
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	var target *store.Project
	for _, p := range s.readableProjects(ctx, c) {
		if p.Slug == r.PostFormValue("proyecto") {
			p := p
			target = &p
		}
	}
	if target == nil || !s.authz.Can(ctx, c.Actor, authz.ProjectComment, authz.ProjectRes(*target)) {
		s.boardFail(w, r, c, errString("Elige un proyecto donde puedas abrir issues."), http.StatusUnprocessableEntity)
		return
	}
	if target.ArchivedAt.Valid {
		s.boardFail(w, r, c, errString("Ese proyecto está archivado: es de solo lectura."), http.StatusForbidden)
		return
	}
	iss, err := s.boards.svc.ConvertDraft(ctx, c.Board, id, conv.Project{ID: target.ID, OrgID: c.Org.ID, OrgSlug: c.Org.Slug, Slug: target.Slug}, c.conv())
	s.boardDone(w, r, c, err, "Abrí "+target.Slug+"#"+strconv.Itoa(iss.Number)+" con el borrador.")
}

func (s *Server) itemDraft(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	s.boardDone(w, r, c, s.boards.svc.UpdateDraft(r.Context(), c.Board, id, r.PostFormValue("titulo"), r.PostFormValue("texto"), c.conv()), "Borrador guardado.")
}

// ---------- campos, opciones, iteraciones, reglas ----------

func (s *Server) fieldAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	in := boards.FieldInput{Name: r.PostFormValue("nombre"), Kind: r.PostFormValue("tipo")}
	for _, line := range strings.Split(r.PostFormValue("opciones"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			in.Options = append(in.Options, boards.OptionInput{Name: line})
		}
	}
	if in.Kind == boards.KindIteration {
		in.IterDays, _ = strconv.Atoi(r.PostFormValue("dias"))
		in.IterCount, _ = strconv.Atoi(r.PostFormValue("cantidad"))
		if v := r.PostFormValue("inicio"); v != "" {
			t, err := boards.ParseDate(v)
			if err != nil {
				s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
				return
			}
			in.IterStart = t
		}
	}
	_, err := s.boards.svc.AddField(r.Context(), c.Board, in)
	s.boardDone(w, r, c, err, "Campo creado.")
}

func (s *Server) fieldRename(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	s.boardDone(w, r, c, s.boards.svc.RenameField(r.Context(), c.Board, id, r.PostFormValue("nombre")), "Campo renombrado.")
}

func (s *Server) fieldDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	s.boardDone(w, r, c, s.boards.svc.DeleteField(r.Context(), c.Board, c.Actor, id), "Campo borrado con sus valores.")
}

func (s *Server) optionAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	_, err := s.boards.svc.AddOption(r.Context(), c.Board, id, boards.OptionInput{Name: r.PostFormValue("nombre"), Color: r.PostFormValue("color"), Description: r.PostFormValue("descripcion")})
	s.boardDone(w, r, c, err, "Opción añadida.")
}

func (s *Server) optionEdit(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	cur, err := s.q.GetBoardOption(r.Context(), store.GetBoardOptionParams{BoardID: c.Board.ID, ID: id})
	if err == nil && changedMeanwhile(r, map[string]string{"nombre": cur.Name, "descripcion": cur.Description}) {
		s.fail(w, r, http.StatusConflict, "La opción no se guardó", "Alguien la cambió mientras la editabas. Copia lo que escribiste, recarga la página para ver la versión nueva y vuelve a guardar.")
		return
	}
	_, err = s.boards.svc.UpdateOption(r.Context(), c.Board, id, boards.OptionInput{Name: r.PostFormValue("nombre"), Color: r.PostFormValue("color"), Description: r.PostFormValue("descripcion")})
	if err == nil && r.PostForm.Has("cierra_antes") { // el formulario que trae la casilla; sin ella marcada, se quita
		err = s.boards.svc.SetOptionCloses(r.Context(), c.Board, id, r.PostFormValue("cierra") != "")
	}
	s.boardDone(w, r, c, err, "Opción guardada.")
}

func (s *Server) optionDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	s.boardDone(w, r, c, s.boards.svc.DeleteOption(r.Context(), c.Board, c.Actor, id), "Opción borrada.")
}

func (s *Server) iterationAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	n, _ := strconv.Atoi(r.PostFormValue("cantidad"))
	_, err := s.boards.svc.AddIterations(r.Context(), c.Board, id, n)
	s.boardDone(w, r, c, err, "Iteraciones añadidas a continuación de la última.")
}

func (s *Server) iterationEdit(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	start, err := boards.ParseDate(r.PostFormValue("inicio"))
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	days, _ := strconv.Atoi(r.PostFormValue("dias"))
	_, err = s.boards.svc.UpdateIteration(r.Context(), c.Board, id, r.PostFormValue("titulo"), start, days)
	s.boardDone(w, r, c, err, "Iteración guardada.")
}

func (s *Server) iterationDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	s.boardDone(w, r, c, s.boards.svc.DeleteIteration(r.Context(), c.Board, c.Actor, id), "Iteración borrada.")
}

// iterationRollover pasa lo abierto de una iteración a la siguiente.
func (s *Server) iterationRollover(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	out, err := s.boards.svc.RollIteration(r.Context(), c.Board, s.boardAccess(), c.Actor, id, "", c.conv().Name)
	msg := "No quedaba nada abierto en esa iteración."
	if out.Moved > 0 {
		msg = "Pasados " + strconv.Itoa(out.Moved) + " a «" + out.To.Title + "»."
		if out.Moved == 1 {
			msg = "Pasado 1 a «" + out.To.Title + "»."
		}
	}
	s.boardDone(w, r, c, err, msg)
}

func (s *Server) ruleSet(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	trig := r.PostFormValue("evento")
	opt := r.PostFormValue("opcion") // «campo|opción» o vacío para quitar la regla
	var err error
	if f, o, ok := strings.Cut(opt, "|"); ok {
		fid, e1 := uuid.Parse(f)
		oid, e2 := uuid.Parse(o)
		if e1 != nil || e2 != nil {
			err = boards.ErrRule
		} else {
			err = s.boards.svc.SetRule(r.Context(), c.Board, trig, fid, oid)
		}
	} else {
		err = s.boards.svc.ClearRule(r.Context(), c.Board, trig)
	}
	s.boardDone(w, r, c, err, "Regla guardada.")
}

// ---------- vistas ----------

func cfgFromForm(r *http.Request) boards.ViewConfig {
	cfg := boards.ViewConfig{
		Columns: r.Form["col"], Sort: r.FormValue("orden"), Desc: r.FormValue("desc") == "1", Group: r.FormValue("agrupar"),
		Filter: strings.TrimSpace(r.FormValue("q")), Field: r.FormValue("campo"), Dates: r.FormValue("fechas"), Start: r.FormValue("inicio"), Scale: r.FormValue("escala"),
	}
	return cfg
}

func (s *Server) viewAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	cfg := cfgFromForm(r)
	if cfg.Filter == "" && r.FormValue("q") == "" {
		cfg.Filter = ""
	}
	v, err := s.boards.svc.AddView(r.Context(), c.Board, r.PostFormValue("nombre"), r.PostFormValue("tipo"), cfg)
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	http.Redirect(w, r, c.base()+"?v="+v.ID.String(), http.StatusSeeOther)
}

func (s *Server) viewSave(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	ctx := r.Context()
	vs, err := s.boards.svc.Views(ctx, c.Board)
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusInternalServerError)
		return
	}
	var cur *boards.View
	for i := range vs {
		if vs[i].ID == id {
			cur = &vs[i]
		}
	}
	if cur == nil {
		s.boardFail(w, r, c, boards.ErrView, http.StatusNotFound)
		return
	}
	name, layout := cur.Name, cur.Layout
	if v := r.PostFormValue("nombre"); v != "" {
		name = v
	}
	if _, err := s.boards.svc.UpdateView(ctx, c.Board, id, name, layout, cfgFromForm(r)); err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", "Vista guardada.")
	http.Redirect(w, r, c.base()+"?v="+id.String(), http.StatusSeeOther)
}

func (s *Server) viewDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	if err := s.boards.svc.DeleteView(r.Context(), c.Board, c.Actor, id); err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", "Vista borrada.")
	http.Redirect(w, r, c.base(), http.StatusSeeOther)
}

// ---------- ayudas de pantalla ----------

func today(s *Server) time.Time { return s.boards.svc.Today() }

// boardsHome lleva a los tableros de la organización de quien entra: la de la instalación si es de ella, o la primera suya.
func (s *Server) boardsHome(w http.ResponseWriter, r *http.Request, u store.User) {
	orgs, err := s.q.ListOrgsForUser(r.Context(), u.ID)
	slug := s.org.Slug
	// Sin organización y sin ver la de la instalación no hay tableros que enseñar (su dirección responde 404): se va a
	// «Organizaciones», que lo explica.
	if err == nil && len(orgs) == 0 && !s.orgShown(r.Context(), s.org, &u) {
		http.Redirect(w, r, "/orgs", http.StatusSeeOther)
		return
	}
	if err == nil && len(orgs) > 0 {
		slug = orgs[0].Slug
		for _, o := range orgs {
			if o.ID == s.org.ID {
				slug = o.Slug
			}
		}
	}
	http.Redirect(w, r, "/"+slug+"/tableros", http.StatusSeeOther)
}
