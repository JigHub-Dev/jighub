package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/antes"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	auditLabels["moderation.comment.hide"] = "Ocultó un comentario o una descripción"
	auditLabels["moderation.comment.show"] = "Restauró un comentario o una descripción"
	auditLabels["moderation.comment.images"] = "Quitó las imágenes de un comentario o una descripción"
	auditLabels["moderation.comment.delete"] = "Borró un comentario de otra persona"
	auditLabels["moderation.discussion.hide"] = "Ocultó una discusión"
	auditLabels["moderation.discussion.show"] = "Restauró una discusión"
	auditLabels["moderation.thread.lock"] = "Bloqueó una conversación"
	auditLabels["moderation.thread.unlock"] = "Desbloqueó una conversación"
	auditLabels["moderation.takedown.appeal"] = "Apeló algo oculto o retirado"
	auditLabels["moderation.takedown.keep"] = "Mantuvo algo oculto o retirado tras una apelación"
	auditLabels["moderation.takedown.restore"] = "Restauró algo oculto o retirado tras una apelación"
	auditLabels["discussion.answer"] = "Marcó o quitó la respuesta de una discusión"
	auditLabels["discussion.pin"] = "Fijó una discusión"
	auditLabels["discussion.unpin"] = "Desfijó una discusión"
	auditLabels["moderation.thread.close"] = "Cerró una discusión de otra persona"
	auditLabels["moderation.thread.reopen"] = "Reabrió una discusión de otra persona"
	auditLabels["moderation.unblock"] = "Desbloqueó una cuenta"
}

func (s *Server) registerModeracion(g, p *http.ServeMux) {
	g.HandleFunc("GET /u/{handle}/reportar", s.needUser(s.reportUserForm))
	g.HandleFunc("POST /u/{handle}/reportar", s.needUser(s.reportUserPost))
	g.HandleFunc("GET /moderacion", s.needUser(s.instanceModeration))
	g.HandleFunc("POST /moderacion/{id}/resolver", s.needUser(s.instanceResolve))
	p.HandleFunc("GET /{org}/{proj}/reportar", s.project(s.reportProjectForm))
	p.HandleFunc("POST /{org}/{proj}/reportar", s.project(s.reportProjectPost))
	p.HandleFunc("GET /{org}/{proj}/comentarios/{id}/reportar", s.project(s.reportCommentForm))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/reportar", s.project(s.reportCommentPost))
	p.HandleFunc("GET /{org}/{proj}/moderacion", s.project(s.projectModeration))
	p.HandleFunc("POST /{org}/{proj}/moderacion/{id}/resolver", s.project(s.projectResolve))
	p.HandleFunc("POST /{org}/{proj}/moderacion/bloqueos", s.project(s.projectBlockPost))
	p.HandleFunc("POST /{org}/{proj}/moderacion/bloqueos/{uid}/quitar", s.project(s.projectUnblockPost))
	s.registerModeracionAvanzada(p)
	s.registerRetiradas(g)
}

// ---------- reportar ----------

// ReportFormVM es el formulario de un reporte: qué se reporta y por qué.
type ReportFormVM struct {
	Page
	What    string // «la cuenta @x», «la discusión …»
	Action  string
	Reasons []community.Reason
	Back    string
	Reason  string
	Detail  string
	Notice  string // a dónde llega: «quien mantiene el proyecto» o «quien administra la instalación»
}

func (s *Server) reportForm(w http.ResponseWriter, r *http.Request, pg Page, what, action, back, notice string) {
	vm := ReportFormVM{Page: pg, What: what, Action: action, Reasons: community.ReportReasons, Back: back, Reason: "spam", Notice: notice}
	s.render(w, r, http.StatusOK, reportPage(vm))
}

func (s *Server) reportDone(w http.ResponseWriter, r *http.Request, back string, err error) {
	s.finish(w, r, back, comErr(err), "Gracias: lo recibe "+"quien modera. No sabrá quién lo reportó, salvo que haga falta para atenderlo. Cuando se revise te avisamos en jighub.")
}

func (s *Server) readReport(w http.ResponseWriter, r *http.Request) (reason, detail string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		return "", "", false
	}
	return r.PostFormValue("motivo"), r.PostFormValue("detalle"), true
}

func (s *Server) reportUserForm(w http.ResponseWriter, r *http.Request, u store.User) {
	who, err := s.userByHandle(r.Context(), r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(r.Context(), &u, who) {
		s.notFound(w, r)
		return
	}
	pg := s.liteUser(w, r, &u, "", "Reportar", Crumb{Label: who.Handle, Href: "/u/" + who.Handle}, Crumb{Label: "Reportar"})
	s.reportForm(w, r, pg, "la cuenta @"+who.Handle, "/u/"+who.Handle+"/reportar", "/u/"+who.Handle, "Lo recibe quien administra la instalación.")
}

func (s *Server) reportUserPost(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || !s.canSeeProfile(ctx, &u, who) {
		s.notFound(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	_, err = s.com.Report(ctx, community.ReportInput{Reporter: u, Kind: "user", TargetID: who.ID.String(), Label: "@" + who.Handle, Href: "/u/" + who.Handle, TargetUser: &who.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, "/u/"+who.Handle, err)
}

func (s *Server) reportProjectForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	pg := s.lite(w, r, ref, u, "comunidad", "Reportar", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "Reportar"})
	s.reportForm(w, r, pg, "el proyecto "+ref.Project.Name, ref.Base()+"/reportar", ref.Base()+"/comunidad", "Lo recibe quien administra la instalación.")
}

func (s *Server) reportProjectPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	_, err := s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "project", TargetID: ref.Project.ID.String(), Label: ui.FullName(ref.Org.Slug, ref.Project.Slug), Href: ref.Base(), TargetUser: ref.Project.CreatedBy, Reason: reason, Detail: detail})
	s.reportDone(w, r, ref.Base()+"/comunidad", err)
}

// commentTarget lee un comentario del proyecto y dice dónde está y quién lo escribió.
func (s *Server) commentTarget(r *http.Request, ref ProjectRef) (c store.ConvComment, href, label string, ok bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return c, "", "", false
	}
	c, err = s.conv.Comment(r.Context(), id)
	if err != nil || c.ProjectID != ref.Project.ID || subjectOff(ref, c.SubjectKind) {
		return c, "", "", false
	}
	if k, found := s.conv.KindOf(c.SubjectKind); found {
		href = ref.Base() + k.Path(c.SubjectKey) + "#c-" + c.ID.String()
		label = "un comentario en " + k.Ref(c.SubjectKey)
		if c.Role == "description" {
			label = "la descripción de " + k.Ref(c.SubjectKey)
		}
		if c.SubjectKind == conv.WikiKind {
			label = k.Ref(c.SubjectKey)
		}
	}
	return c, href, label, true
}

func (s *Server) reportCommentForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	c, href, label, ok := s.commentTarget(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	pg := s.lite(w, r, ref, u, "comunidad", "Reportar", Crumb{Label: "Reportar"})
	s.reportForm(w, r, pg, label, ref.Base()+"/comentarios/"+r.PathValue("id")+"/reportar", href, s.reportGoesTo(r.Context(), ref, s.commentAuthor(r.Context(), c)))
}

func (s *Server) reportCommentPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	c, href, label, ok := s.commentTarget(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	author := s.commentAuthor(r.Context(), c)
	// Quien escribió el texto reporta lo que otra persona hizo con él: el reporte no va contra su propia cuenta.
	mine, err := s.reportOwnHref(r.Context(), ref, c, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar el reporte", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	if mine != "" {
		author = nil
	}
	_, err = s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "comment", TargetID: c.ID.String(), Label: label, Href: href, TargetUser: author, Project: &ref.Project.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, href, err)
}

// commentAuthor es la cuenta de quien escribió un comentario; nil si no consta.
func (s *Server) commentAuthor(ctx context.Context, c store.ConvComment) *uuid.UUID {
	if c.AuthorID == nil && c.AuthorKind == "agent" { // un agente comenta por su nombre de jig: se busca su cuenta
		if a, err := antes.User(ctx, s.q, c.AuthorName); err == nil {
			return &a.ID
		}
	}
	return c.AuthorID
}

// reportGoesTo dice a quién llega el reporte de algo de target en este proyecto.
func (s *Server) reportGoesTo(ctx context.Context, ref ProjectRef, target *uuid.UUID) string {
	if up, err := s.com.Escalates(ctx, ref.Project.ID, target); err == nil && up {
		return "Lo recibe quien administra la instalación."
	}
	return "Lo recibe quien mantiene este proyecto."
}

// ---------- colas ----------

// ReportRow es un reporte en una cola.
type ReportRow struct {
	ID         string
	Reason     string
	ReasonKey  string
	Kind       string
	Label      string
	Href       string
	Detail     string
	Reporter   string
	Target     string
	Project    string
	State      string
	Resolution string
	Note       string
	At         time.Time
	Open       bool
	Options    []ResolveOpt
}

// ResolveOpt es una resolución posible de un reporte.
type ResolveOpt struct{ Key, Label string }

// BlockRow es un bloqueo de proyecto.
type BlockRow struct {
	ID     string
	Handle string
	Name   string
	Kind   string
	Reason string
	At     time.Time
	Until  *time.Time // un límite vence; un bloqueo no
}

// ModerationVM es una cola de moderación (de proyecto o de la instalación).
type ModerationVM struct {
	Page
	Scope       string // proyecto | instalacion
	Ref         *ProjectRef
	Action      string // base de las rutas de la cola
	Open        []ReportRow
	Closed      []ReportRow
	Blocks      []BlockRow
	CanBlock    bool
	Adv         *AdvVM          // moderación avanzada del proyecto (moderacion_avanzada.go)
	OpenAppeals int             // en la cola de la instalación: apelaciones abiertas de todos los proyectos (moderacion_instalacion.go)
	Appeals     []TakedownRow   // apelaciones de lo oculto que quien mira puede decidir (retiradas.go)
	Suspensions []SuspensionRow // cuentas suspendidas (suspensiones.go); Suspend es la que se viene a suspender
	Suspend     string
	// Acciones son los proyectos ocultos, perfiles vaciados y diseños retirados vigentes; OcultarProyecto, VaciarPerfil y
	// VaciarDisenoOrg, VaciarPaginaOrg, RetirarTextos y RetirarLista, lo que se viene a hacer (moderacion_acciones.go).
	Acciones        []accounts.ModerationAction
	OcultarProyecto string
	VaciarPerfil    string
	VaciarDisenoOrg string
	VaciarPaginaOrg string
	RetirarTextos   string
	RetirarLista    string
	Recent          bool // solo los reportes de las últimas 24 h
}

func resolveOptions(kind string, instance bool) []ResolveOpt {
	var o []ResolveOpt
	if kind == "discussion" || kind == "comment" || kind == "snippet" || kind == "snippet-comment" || kind == "wiki-image" || kind == "help-offer" {
		o = append(o, ResolveOpt{community.ResHidden, "Ocultar el contenido"})
	}
	if instance {
		o = append(o, ResolveOpt{community.ResWarned, "Avisar a la cuenta"}, ResolveOpt{community.ResBlock, "Sancionar (reputación al mínimo)"})
	} else {
		o = append(o, ResolveOpt{community.ResWarned, "Aviso: queda en su historial"}, ResolveOpt{community.ResLimit, "Límite: sin participar durante el plazo"}, ResolveOpt{community.ResBlock, "Bloqueo: sin participar hasta que se quite"})
	}
	return append(o, ResolveOpt{community.ResNone, "Descartar: no hay nada que hacer"})
}

func (s *Server) reportRows(rows []moderationRow, instance bool) (open, closed []ReportRow) {
	for _, r := range rows {
		rr := ReportRow{
			ID: r.ID.String(), Reason: community.ReasonLabel(r.Reason), ReasonKey: r.Reason, Kind: r.TargetKind, Label: r.TargetLabel, Href: r.TargetHref,
			Detail: r.Detail, Reporter: r.Reporter, Target: r.Target, Project: r.Project, State: r.State, Resolution: r.Resolution, Note: r.Note, At: r.At,
			Open: r.State == "abierto", Options: resolveOptions(r.TargetKind, instance),
		}
		if rr.Open {
			open = append(open, rr)
		} else {
			closed = append(closed, rr)
		}
	}
	return
}

// moderationRow unifica las filas de las dos consultas de cola.
type moderationRow struct {
	ID                                                         uuid.UUID
	Reason, TargetKind, TargetLabel, TargetHref                string
	Detail, Reporter, Target, Project, State, Resolution, Note string
	At                                                         time.Time
}

func (s *Server) projectModeration(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, "La moderación es de quien mantiene el proyecto", "Pídele el rol de mantenedor a quien es dueño del proyecto.")
		return
	}
	vm := ModerationVM{Scope: "proyecto", Ref: &ref, Action: ref.Base() + "/moderacion", CanBlock: true}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Moderación", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "Moderación"})
	rows, err := s.q.ListReportsOfProject(ctx, store.ListReportsOfProjectParams{ProjectID: &ref.Project.ID, OnlyOpen: false, Limit: 100})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	mrows := make([]moderationRow, 0, len(rows))
	for _, x := range rows {
		if x.TargetUserID != nil && *x.TargetUserID == u.ID { // quien pasó a moderar después no ve los reportes contra sí
			continue
		}
		mrows = append(mrows, moderationRow{ID: x.ID, Reason: x.Reason, TargetKind: x.TargetKind, TargetLabel: x.TargetLabel, TargetHref: x.TargetHref, Detail: x.Detail,
			Reporter: x.ReporterHandle, Target: x.TargetHandle, State: x.State, Resolution: x.Resolution, Note: x.ResolutionNote, At: x.CreatedAt.Time})
	}
	vm.Open, vm.Closed = s.reportRows(mrows, false)
	vm.Appeals = s.appealRows(ctx, *u, &ref.Project.ID)
	if vm.Adv, err = s.loadAdv(ctx, ref, u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la moderación del proyecto", err.Error())
		return
	}
	blocks, _ := s.q.ListProjectBlocks(ctx, ref.Project.ID)
	for _, b := range blocks {
		row := BlockRow{ID: b.ID.String(), Handle: b.Handle, Name: b.DisplayName, Kind: b.Kind, Reason: b.Reason, At: b.CreatedAt.Time}
		if b.ExpiresAt.Valid {
			t := b.ExpiresAt.Time
			row.Until = &t
		}
		vm.Blocks = append(vm.Blocks, row)
	}
	s.render(w, r, http.StatusOK, moderationPage(vm))
}

func (s *Server) canModerate(ctx context.Context, u *store.User, ref ProjectRef) bool {
	return u != nil && u.Kind != "agent" && s.can(ctx, u, authz.ProjectSettings, ref)
}

func (s *Server) instanceModeration(w http.ResponseWriter, r *http.Request, u store.User) {
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, "La cola de la instalación es de quien la administra", "Los reportes de un proyecto los atiende quien lo mantiene, en su pestaña Comunidad.")
		return
	}
	ctx := r.Context()
	vm := ModerationVM{Scope: "instalacion", Action: "/moderacion"}
	vm.Page = s.liteUser(w, r, &u, "", "Moderación", Crumb{Label: "Moderación"})
	var since pgtype.Timestamptz
	if vm.Recent = r.URL.Query().Get("desde") == "24h"; vm.Recent {
		since = pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true}
	}
	rows, err := s.q.ListReportsOfInstance(ctx, store.ListReportsOfInstanceParams{OnlyOpen: false, Limit: 100, Since: since})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	mrows := make([]moderationRow, len(rows))
	for i, x := range rows {
		project := ""
		if x.ProjectSlug != "" {
			project = ui.FullName(x.OrgSlug, x.ProjectSlug)
		}
		mrows[i] = moderationRow{ID: x.ID, Reason: x.Reason, TargetKind: x.TargetKind, TargetLabel: x.TargetLabel, TargetHref: x.TargetHref, Detail: x.Detail,
			Reporter: x.ReporterHandle, Target: x.TargetHandle, Project: project, State: x.State, Resolution: x.Resolution, Note: x.ResolutionNote, At: x.CreatedAt.Time}
		if x.TargetHandle == u.Handle { // quien administra es la denunciada: no se le dice quién la denunció
			mrows[i].Reporter = ""
		}
	}
	vm.Open, vm.Closed = s.reportRows(mrows, true)
	vm.Appeals = s.appealRows(ctx, u, nil)
	vm.Suspend = r.URL.Query().Get("suspender")
	vm.OcultarProyecto, vm.VaciarPerfil = r.URL.Query().Get("ocultar"), r.URL.Query().Get("vaciar")
	vm.VaciarDisenoOrg = r.URL.Query().Get("vaciarorg")
	vm.VaciarPaginaOrg = r.URL.Query().Get("vaciarpagina")
	vm.RetirarTextos = r.URL.Query().Get("textos")
	vm.RetirarLista = r.URL.Query().Get("lista")
	if vm.Acciones, err = s.accounts.ModerationActions(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las acciones de moderación", err.Error())
		return
	}
	if vm.Suspensions, err = s.suspensionRows(ctx); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las suspensiones", err.Error())
		return
	}
	if n, err := s.q.CountOpenAppealsOfInstance(ctx); err == nil {
		vm.OpenAppeals = int(n)
	}
	s.render(w, r, http.StatusOK, moderationPage(vm))
}

// ---------- resolver ----------

func (s *Server) projectResolve(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.canModerate(ctx, u, ref) {
		s.fail(w, r, http.StatusForbidden, "La moderación es de quien mantiene el proyecto", "")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	rep, rerr := s.q.GetReport(ctx, id)
	if err != nil || rerr != nil || rep.ProjectID == nil || *rep.ProjectID != ref.Project.ID || rep.Escalated ||
		rep.TargetUserID != nil && *rep.TargetUserID == u.ID { // nadie decide un reporte contra sí
		s.notFound(w, r)
		return
	}
	s.resolve(w, r, rep, *u, &ref, to)
}

func (s *Server) instanceResolve(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	if !u.IsInstanceAdmin {
		s.fail(w, r, http.StatusForbidden, "La cola de la instalación es de quien la administra", "")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	rep, rerr := s.q.GetReport(ctx, id)
	if err != nil || rerr != nil {
		s.notFound(w, r)
		return
	}
	s.resolve(w, r, rep, u, nil, "/moderacion")
}

// resolve ejecuta la resolución elegida: oculta el contenido si hace falta y cierra el reporte con sus consecuencias.
func (s *Server) resolve(w http.ResponseWriter, r *http.Request, rep store.Report, by store.User, ref *ProjectRef, to string) {
	ctx := r.Context()
	if !s.formOrFail(w, r) {
		return
	}
	resolution, note := r.PostFormValue("resolucion"), formVal(r, "nota")
	var org *uuid.UUID
	if ref != nil {
		org = &ref.Org.ID
	} else if rep.ProjectID != nil { // resuelve la instalación: la línea es también de la organización del proyecto
		p, err := s.q.ProjectByID(ctx, *rep.ProjectID)
		if err != nil {
			s.finish(w, r, to, err, "")
			return
		}
		org = &p.OrgID
	}
	// Cada ocultamiento se anota en cuanto se hace: el reporte puede seguir abierto después de haber ocultado algo.
	record := s.hideRecorder(r, org, by, &rep.ID)
	left := "" // lo que sigue a la vista después de ocultar
	if resolution == community.ResHidden {
		var err error
		if left, err = s.hideContent(ctx, rep, by, record); err != nil {
			s.finish(w, r, to, comErr(err), "")
			return
		}
	}
	// A nivel de instalación un reporte de proyecto no bloquea a nadie: solo sanciona.
	if _, err := s.com.Resolve(ctx, rep.ID, by, resolution, note, r.PostFormValue("plazo")); err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	if strings.HasPrefix(rep.TargetKind, "snippet") { // lo borrado mientras estaba reportado ya se puede eliminar
		if err := s.frags().Sweep(ctx); err != nil {
			slog.ErrorContext(ctx, "fragmentos: no se pudo eliminar lo borrado", "error", err)
		}
	}
	s.audit.Log(ctx, audit.Event{OrgID: org, Action: "moderation.resolve", ResourceKind: rep.TargetKind, ResourceID: rep.TargetID, Detail: map[string]any{"report": rep.ID.String(), "resolution": resolution}, IP: clientIP(r)}.By(authz.ActorOf(by)))
	s.finish(w, r, to, nil, "Reporte cerrado."+left)
}

// hideContent oculta lo reportado donde se lea o falla, y con un fallo el reporte sigue abierto. left dice a quien modera
// qué sigue a la vista. No se borra nada: quien modera lo ve y puede restaurarlo. record recibe lo que cambió, sin su texto.
func (s *Server) hideContent(ctx context.Context, rep store.Report, by store.User, record hideRecord) (left string, err error) {
	reason := "fuera-de-tema"
	if rep.Reason == "spam" || rep.Reason == "abuso" {
		reason = rep.Reason
	}
	switch rep.TargetKind {
	case "wiki-image":
		return s.hideReportedImage(ctx, rep, by, record)
	case "help-offer":
		return s.hideReportedHelpOffer(ctx, rep, by, record)
	case "snippet", "snippet-comment":
		return "", s.hideFragment(ctx, rep.TargetKind, rep.TargetID, by.ID, reason, record)
	case "discussion":
		if rep.ProjectID == nil {
			return "", errString("Esa discusión no tiene proyecto: no se puede ocultar.")
		}
		n, err := strconv.Atoi(rep.TargetID[strings.LastIndexByte(rep.TargetID, ':')+1:])
		if err != nil {
			return "", errString("No encontramos esa discusión.")
		}
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: *rep.ProjectID, Number: int32(n)})
		if err != nil {
			return "", errString("Esa discusión ya no existe: no hay nada que ocultar. Descarta el reporte.")
		}
		issue, titleStays, err := s.hideDiscussion(ctx, d, by, reason, record)
		if err != nil {
			return "", err
		}
		if issue == "" {
			return sentStays, nil
		}
		if titleStays != "" {
			return "", errString("Ocultamos la discusión y la descripción del issue " + issue + ", que copia su texto. " + titleStays + ", y un título no se puede ocultar: el reporte sigue abierto. Cambia ese título y vuelve a ocultar, o elige otra resolución.")
		}
		return " También quedó oculta la descripción del issue " + issue + ", que copiaba el texto." + sentStays, nil
	case "comment":
		id, err := uuid.Parse(rep.TargetID)
		if err != nil {
			return "", errString("No encontramos ese comentario.")
		}
		// La reputación ya la mueve la resolución del reporte.
		c, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
		if errors.Is(err, conv.ErrNotFound) {
			return "", errString("Ese texto ya no existe o es un borrador sin enviar: no hay nada que ocultar. Descarta el reporte.")
		}
		if err != nil {
			return "", err
		}
		if changed {
			record("moderation.comment.hide", "comment", c.ID.String(), map[string]any{"motivo": reason, "sujeto": c.SubjectKind + ":" + c.SubjectKey})
		}
		if c.Role != "description" {
			return sentStays, nil
		}
		// La descripción de una discusión pudo copiarse al issue nacido de ella.
		if c.SubjectKind == "discussion" {
			n, err := strconv.ParseInt(c.SubjectKey, 10, 32)
			if err != nil {
				return "", err
			}
			d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: c.ProjectID, Number: int32(n)})
			if err != nil {
				return "", err
			}
			if d.ConvertedIssue != nil {
				if err := s.hideIssueCopy(ctx, d, by, reason, record); err != nil {
					return "", err
				}
				return " La descripción quedó oculta, también la del issue #" + strconv.Itoa(int(*d.ConvertedIssue)) + ", que la copiaba. Los títulos siguen a la vista." + sentStays, nil
			}
		}
		if c.SubjectKind == "issue" { // la de un issue convertido pudo copiarse a su discusión
			n, err := s.hideDiscussionCopy(ctx, c, by, reason, record)
			if err != nil {
				return "", err
			}
			if n != 0 {
				return " La descripción quedó oculta, también la de la discusión #" + strconv.Itoa(int(n)) + ", que la copiaba. Los títulos siguen a la vista." + sentStays, nil
			}
		}
		if c.SubjectKind == "land" {
			return " La descripción quedó oculta. El motivo y las notas del cambio son de jig y siguen a la vista." + sentStays, nil
		}
		if c.SubjectKind == conv.WikiKind {
			return " La página de la wiki quedó oculta." + sentStays, nil
		}
		return " La descripción quedó oculta; el título sigue a la vista." + sentStays, nil
	}
	return "", errString("Solo se puede ocultar una discusión, un comentario, una descripción o una imagen de la wiki.")
}

// hideDiscussion oculta una discusión y la copia de su texto, la descripción del issue en que se convirtió. Es el único
// camino para ocultarla: el botón de la discusión y la resolución de un reporte. record anota lo que de verdad se ocultó.
// issue es «#N» si se había convertido, también cuando falla lo que viene después de ocultarla; titleStays, si no está
// vacío, dice dónde sigue a la vista el título copiado, que no se puede ocultar.
func (s *Server) hideDiscussion(ctx context.Context, d store.Discussion, by store.User, reason string, record hideRecord) (issue, titleStays string, err error) {
	wasHidden := d.Hidden // d se relee abajo, ya oculta
	// Primero quién la oculta: solo se anota mientras sigue a la vista.
	if err := s.q.SetDiscussionHiddenBy(ctx, store.SetDiscussionHiddenByParams{ProjectID: d.ProjectID, Number: d.Number, HiddenBy: &by.ID}); err != nil {
		return "", "", err
	}
	if err := s.q.HideDiscussion(ctx, store.HideDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
		return "", "", err
	}
	if !wasHidden {
		record("moderation.discussion.hide", "discussion", d.ProjectID.String()+":"+strconv.Itoa(int(d.Number)), map[string]any{"motivo": reason})
	}
	// Se vuelve a leer: una conversión en curso tenía la fila bloqueada y pudo confirmarse mientras se esperaba.
	if d, err = s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
		return "", "", err
	}
	if d.ConvertedIssue == nil {
		return "", "", nil
	}
	issue = "#" + strconv.Itoa(int(*d.ConvertedIssue))
	if err := s.hideIssueCopy(ctx, d, by, reason, record); err != nil {
		return issue, "", err
	}
	stays, moved, err := s.copiedTitleStays(ctx, d)
	if err != nil || !stays {
		return issue, "", err
	}
	if moved { // no se nombra el proyecto de destino: quien modera aquí puede no leerlo
		return issue, "El issue se trasladó y donde está ahora lleva el mismo título", nil
	}
	return issue, "El issue lleva además el mismo título", nil
}

// sentStays es lo que ningún ocultamiento alcanza.
const sentStays = " Los correos y webhooks que ya salieron no se pueden retirar."

// hideRecord anota en la auditoría un ocultamiento.
type hideRecord func(action, kind, id string, detail map[string]any)

// hideRecorder anota lo que by oculta en org; report, si se oculta al resolver un reporte.
func (s *Server) hideRecorder(r *http.Request, org *uuid.UUID, by store.User, report *uuid.UUID) hideRecord {
	return func(action, kind, id string, detail map[string]any) {
		if report != nil {
			detail["report"] = report.String()
		}
		s.audit.Log(r.Context(), audit.Event{OrgID: org, Action: action, ResourceKind: kind, ResourceID: id, Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(by)))
	}
}

// copiedTitleStays dice si el título de la discusión sigue en el issue en que se convirtió. Si se trasladó, el original queda
// con un título neutro: se sigue el traslado por su número hasta donde está ahora (moved) y se mira allí también.
func (s *Server) copiedTitleStays(ctx context.Context, d store.Discussion) (stays, moved bool, err error) {
	title, err := s.q.IssueTitle(ctx, store.IssueTitleParams{ProjectID: d.ProjectID, Number: *d.ConvertedIssue})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, false, err
	}
	if community.SameTitle(title, d.Title) {
		return true, false, nil
	}
	to, found, err := s.issues.MovedTo(ctx, d.ProjectID, int(*d.ConvertedIssue))
	if err != nil || !found {
		return false, false, err
	}
	title, err = s.q.IssueTitle(ctx, store.IssueTitleParams{ProjectID: to.ToProjectID, Number: int32(to.ToNumber)})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, true, err
	}
	return community.SameTitle(title, d.Title), true, nil
}

// auditDiscussionState anota lo que quien modera hizo con una discusión, si cambió algo. d es como estaba antes. Nunca su
// título ni su texto.
func (s *Server) auditDiscussionState(r *http.Request, ref ProjectRef, u store.User, d store.Discussion, act string) {
	own := d.AuthorID != nil && *d.AuthorID == u.ID
	action := ""
	switch {
	case act == "mostrar" && d.Hidden:
		action = "moderation.discussion.show"
	case act == "bloquear" && !d.Locked:
		action = "moderation.thread.lock"
	case act == "desbloquear" && d.Locked:
		action = "moderation.thread.unlock"
	case act == "cerrar" && !own && d.State != "cerrada": // quien no la abrió solo llega aquí moderando
		action = "moderation.thread.close"
	case act == "reabrir" && !own && d.State == "cerrada":
		action = "moderation.thread.reopen"
	default:
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "discussion", ResourceID: discussionReportID(ref, d.Number), IP: clientIP(r)}.By(authz.ActorOf(u)))
}

// hideIssueCopy oculta la descripción del issue en que se convirtió una discusión, que lleva copiado su texto.
func (s *Server) hideIssueCopy(ctx context.Context, d store.Discussion, by store.User, reason string, record hideRecord) error {
	sub := conv.Subject{Project: conv.Project{ID: d.ProjectID}, Kind: "issue", Key: strconv.Itoa(int(*d.ConvertedIssue))}
	id, err := s.conv.EnsureDescriptionID(ctx, sub)
	if err != nil {
		return err
	}
	_, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
	if err == nil && changed {
		record("moderation.comment.hide", "comment", id.String(), map[string]any{"motivo": reason, "sujeto": sub.Kind + ":" + sub.Key})
	}
	return err
}

// ---------- bloqueos de proyecto ----------

func (s *Server) projectBlockPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	target, err := s.userByHandle(ctx, strings.TrimPrefix(formVal(r, "cuenta"), "@"))
	if err != nil {
		s.finish(w, r, to, errString("No existe una cuenta con ese nombre."), "")
		return
	}
	level := formVal(r, "nivel")
	if level == "" {
		level = community.StepBlock
	}
	sn, err := s.com.Sanction(ctx, community.SanctionInput{ProjectID: ref.Project.ID, By: *u, Target: target, Level: level, Duration: formVal(r, "plazo"), Note: firstNonEmpty(formVal(r, "nota"), formVal(r, "motivo"))})
	if err != nil {
		s.finish(w, r, to, comErr(err), "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.sanction", ResourceKind: "user", ResourceID: target.ID.String(), Detail: map[string]any{"nivel": sn.Level, "sancion": sn.ID.String()}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	s.finish(w, r, to, nil, "Aplicaste «"+strings.ToLower(community.StepLabel(sn.Level))+"» a "+target.Handle+" y a todo lo que responde por ella en este proyecto. Ella lee tu nota y puede apelar.")
}

func (s *Server) projectUnblockPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	changed, err := s.com.UnblockInProject(ctx, *u, ref.Project.ID, id, formVal(r, "nota"))
	if changed {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.unblock", ResourceKind: "user", ResourceID: id.String(), IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	msg := "Desbloqueada en este proyecto."
	if !changed {
		msg = "No había ningún bloqueo que quitar en este proyecto."
	}
	s.finish(w, r, ref.Base()+"/moderacion", err, msg)
}
