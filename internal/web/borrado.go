package web

// Eliminar texto de verdad (DECISIONES D25 y D28): una versión anterior, un título anterior de un issue o de una propuesta y,
// en «Ajustes → Borrado», lo borrado de un proyecto. Solo una persona con su sesión y confirmando: nunca un token ni un agente.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	vbase.AuditLabels[audit.ConversationVersionPurge] = textos.OrgBAuditElimVersion.En(idioma.ES)
	vbase.AuditLabels[audit.ConversationPurge] = textos.OrgBAuditElimBorrado.En(idioma.ES)
	vbase.AuditLabels[audit.ConversationPurgeRequest] = textos.OrgBAuditPidioElim.En(idioma.ES)
	vbase.AuditLabels[audit.ConversationPurgeCancel] = textos.OrgBAuditDescartoElim.En(idioma.ES)
}

func (s *Server) registerBorrado(p *http.ServeMux) {
	// Sin s.writer: quien tiene limitada su participación tiene que poder quitar una clave que pegó.
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/versiones/{v}/borrar", s.project(s.versionDelete))
	p.HandleFunc("POST /{org}/{proj}/revision/{id}/eliminar", s.project(s.reviewTextDelete))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/resumenes/{event}/eliminar", s.project(s.batchSummaryDelete))
	p.HandleFunc("GET /{org}/{proj}/issues/{n}/titulos", s.project(s.oldTitlesPage))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/titulos/borrar", s.project(s.oldTitleDelete))
	p.HandleFunc("GET /{org}/{proj}/propuestas/{n}/titulos", s.project(s.propTitlesPage))
	p.HandleFunc("POST /{org}/{proj}/propuestas/{n}/titulos/borrar", s.project(s.propTitleDelete))
	p.HandleFunc("GET /{org}/{proj}/ajustes/borrado", s.project(s.trashPage))
	p.HandleFunc("POST /{org}/{proj}/ajustes/borrado/eliminar", s.project(s.trashPurge))
	p.HandleFunc("GET /{org}/{proj}/eliminaciones", s.project(s.purgeRequestsPage))
	p.HandleFunc("POST /{org}/{proj}/eliminaciones/{id}/descartar", s.project(s.purgeRequestCancel))
}

// purgerOf es quien puede pedir una eliminación: una persona que entró con su sesión.
func (s *Server) purgerOf(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u *store.User) (conv.Purger, bool) {
	bearer := strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ")
	if _, token := ctxActor(ctx); token || bearer || u == nil || u.Kind == "agent" {
		return conv.Purger{}, false
	}
	return conv.Purger{UserID: u.ID, Name: u.Handle, Moderator: s.canModerate(ctx, u, ref)}, true
}

// purgerOrFail responde si quien lo pide no puede: sin sesión, a entrar; con token o agente, 403.
func (s *Server) purgerOrFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (conv.Purger, bool) {
	if u == nil {
		s.toLogin(w, r)
		return conv.Purger{}, false
	}
	who, ok := s.purgerOf(r.Context(), r, ref, u)
	if !ok {
		s.fail(w, r, http.StatusForbidden, textos.OrgBElimEsPersona.T(r.Context()), textos.OrgBElimNiToken.T(r.Context()))
	}
	return who, ok
}

// confirmed exige la casilla de confirmación del formulario.
func (s *Server) confirmed(w http.ResponseWriter, r *http.Request, to string) bool {
	if formVal(r, "confirmar") == "si" {
		return true
	}
	s.avisoSet(w, "aviso", textos.OrgBElimFaltaCasilla.T(r.Context()))
	http.Redirect(w, r, to, http.StatusSeeOther)
	return false
}

// purgeFail convierte los errores de una eliminación en el aviso de la página a la que se vuelve.
func (s *Server) purgeFail(w http.ResponseWriter, r *http.Request, to string, err error) {
	msg := textos.OrgBElimFallo.T(r.Context())
	switch {
	case errors.Is(err, conv.ErrNeedsSecond): // no es un fallo: la petición quedó anotada
		s.avisoSet(w, "aviso", textos.OrgBElimTodavia.T(r.Context(), firstUpper(idioma.Mensaje(r.Context(), err))))
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	case errors.Is(err, conv.ErrNotFound), errors.Is(err, issues.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, conv.ErrNotAllowed), errors.Is(err, conv.ErrPurged), errors.Is(err, conv.ErrPurgeOff), errors.Is(err, conv.ErrReported), errors.Is(err, conv.ErrKept), errors.Is(err, issues.ErrCurrentTitle):
		msg = firstUpper(idioma.Mensaje(r.Context(), err)) + "."
	default:
		slog.ErrorContext(r.Context(), "no se pudo eliminar", "ruta", r.URL.Path, "error", err)
	}
	s.avisoSet(w, "peligro", msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func firstUpper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var purgedDone = textos.OrgBEliminado.En(idioma.ES) // en español, para borrado_revisiones.go

// auditPurge anota quién eliminó qué versión y, si el texto era de un agente, de cuál. Nunca el texto.
func (s *Server) auditPurge(r *http.Request, ref vbase.ProjectRef, u *store.User, kind, id, subject string, got conv.PurgedVersion, title bool) {
	detail := map[string]any{"proyecto": ref.Project.Slug, "sujeto": subject, "version": got.Rev, "bytes": got.Bytes}
	if got.Agent != "" {
		detail["agente"] = got.Agent
	}
	if title {
		detail["titulo"] = true
	}
	if got.IssueCopy != 0 {
		detail["copia_en_issue"] = got.IssueCopy
	}
	if got.DiscussionCopy != 0 {
		detail["copia_en_discusion"] = got.DiscussionCopy
	}
	if got.AskedBy != "" { // texto ajeno: quién lo pidió; quien lo hace lo confirma
		detail["pedido_por"] = got.AskedBy
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationVersionPurge, ResourceKind: kind, ResourceID: id,
		Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(*u)))
}

// ---------- una versión ----------

func (s *Server) versionDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	c, found := s.commentOf(r, ref)
	withheld := false
	if !found { // lo propio en una discusión oculta: responden las reglas de conv (hoy, guardado mientras siga oculta)
		c, found = s.ownWithheld(r, ref, *u)
		withheld = found
	}
	revision, err := strconv.ParseInt(r.PathValue("v"), 10, 64)
	if !found || err != nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/comentarios/" + c.ID.String() + "/historial"
	if withheld {
		to = awayFromWithheld(ref)
	}
	if !s.confirmed(w, r, to) {
		return
	}
	// El texto de otra persona pide además confirmar quién eres.
	if who.Moderator {
		wrote, err := s.conv.IsWriter(ctx, c, who.UserID)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		if !wrote && !s.requireConfirmed(w, r, *u) {
			return
		}
	}
	got, err := s.conv.PurgeVersion(ctx, ref.Project.ID, c.ID, revision, who)
	if err != nil {
		s.auditPurgeRequest(r, ref, u, c.SubjectKind+":"+c.SubjectKey, err)
		s.purgeFail(w, r, to, err)
		return
	}
	s.auditPurge(r, ref, u, "comment", c.ID.String(), c.SubjectKind+":"+c.SubjectKey, got, false)
	done := textos.OrgBEliminado.T(r.Context())
	if got.IssueCopy != 0 {
		done += textos.OrgBCopiaIssue.T(ctx, strconv.Itoa(int(got.IssueCopy)))
	}
	if got.DiscussionCopy != 0 {
		done += textos.OrgBCopiaDisc.T(ctx, strconv.Itoa(int(got.DiscussionCopy)))
	}
	s.avisoSet(w, "ok", done)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ---------- títulos anteriores de un issue ----------

// askAbout es la página de contacto de la instalación, o nada si no se configuró.
func (s *Server) askAbout() string {
	if s.cfg.AbuseContact == "" {
		return ""
	}
	return "/legal/abuso"
}

func (s *Server) oldTitlesPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	p := convProject(ref)
	i, err := s.issues.Get(ctx, p, n)
	if err != nil {
		s.purgeFail(w, r, ref.Base()+"/issues", err)
		return
	}
	can, err := s.issues.CanPurgeTitles(ctx, p, n, who)
	if err != nil {
		s.purgeFail(w, r, ref.Base()+"/issues", err)
		return
	}
	// Quien puede eliminarlos es quien los puede leer aquí: quien modera o quien cuenta como autor (conv.Wrote).
	if !can {
		s.fail(w, r, http.StatusForbidden, textos.OrgBNoTitulosAnteriores.T(r.Context()), textos.OrgBLoPuedeIssue.T(r.Context()))
		return
	}
	titles, err := s.issues.OldTitles(ctx, p, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	kept, err := s.issues.KeptTitles(ctx, p, n, who)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	moved, err := s.issues.TransferInfoOf(ctx, p, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	opened, err := s.issues.Opened(ctx, p, n, who.UserID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	pending, err := s.pendingPurges(ctx, ref, who.UserID, func(t conv.Target) bool { return t.Subject == "issue" && t.Number == n })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	href := ref.Base() + "/issues/" + strconv.Itoa(n)
	pg := s.lite(w, r, ref, u, "issues", textos.OrgBTitulosAnteriores.T(r.Context()), vbase.Crumb{Label: "Issues", Href: ref.Base() + "/issues"}, vbase.Crumb{Label: "#" + strconv.Itoa(n), Href: href}, vbase.Crumb{Label: textos.OrgBTitulosAnteriores.T(r.Context())})
	s.render(w, r, http.StatusOK, vcuentas.OldTitlesView(vcuentas.OldTitlesVM{Page: pg, Ref: ref, Kind: "issue", Number: n, Current: i.Title, Titles: titles, Arrived: moved.From != nil, Kept: kept, Second: !opened, Pending: pending, Ask: s.askAbout(), Href: href, BackLabel: textos.OrgBVolverIssue.T(r.Context())}))
}

func (s *Server) oldTitleDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/issues/" + strconv.Itoa(n) + "/titulos"
	if !s.confirmed(w, r, to) {
		return
	}
	event, err := strconv.ParseInt(formVal(r, "cambio"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	if who.Moderator {
		opened, err := s.issues.Opened(ctx, convProject(ref), n, who.UserID)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		if !opened && !s.requireConfirmed(w, r, *u) {
			return
		}
	}
	got, err := s.issues.PurgeTitle(ctx, convProject(ref), n, event, formVal(r, "campo"), who)
	if err != nil {
		s.auditPurgeRequest(r, ref, u, "issue:"+strconv.Itoa(n), err)
		s.purgeFail(w, r, to, err)
		return
	}
	s.auditPurge(r, ref, u, "issue", ref.Project.Slug+"#"+strconv.Itoa(n), "issue:"+strconv.Itoa(n), got, true)
	s.avisoSet(w, "ok", textos.OrgBEliminado.T(r.Context()))
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ---------- títulos anteriores de una propuesta ----------

// propTitlesRight es quien pide eliminar títulos de la propuesta n de la URL: responde si no puede.
func (s *Server) propTitlesRight(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (who conv.Purger, n int, ok bool) {
	if who, ok = s.purgerOrFail(w, r, ref, u); !ok {
		return who, 0, false
	}
	if n, ok = s.propNumber(r); !ok {
		s.notFound(w, r)
		return who, 0, false
	}
	return who, n, true
}

func (s *Server) propTitlesPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, n, ok := s.propTitlesRight(w, r, ref, u)
	if !ok {
		return
	}
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	list := ref.Base() + "/propuestas"
	can, err := s.props.CanPurgeTitles(ctx, ref.Project, n, who)
	if err != nil {
		s.purgeFail(w, r, list, err)
		return
	}
	if !can {
		s.fail(w, r, http.StatusForbidden, textos.OrgBNoTitulosAnteriores.T(r.Context()), textos.OrgBLoPuedePropuesta.T(r.Context()))
		return
	}
	titles, err := s.props.OldTitles(ctx, ref.Project, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	kept, err := s.props.KeptTitles(ctx, ref.Project, n, who)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	inJig, err := s.props.TitleInJig(ctx, ref.Project, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	opened, err := s.props.OpenedBy(ctx, ref.Project, n, who.UserID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	pending, err := s.pendingPurges(ctx, ref, who.UserID, func(t conv.Target) bool { return t.Subject == "proposal" && t.Number == n })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerTitulos.T(r.Context()), err.Error())
		return
	}
	href := list + "/" + strconv.Itoa(n)
	pg := s.lite(w, r, ref, u, "propuestas", textos.OrgBTitulosAnteriores.T(r.Context()), vbase.Crumb{Label: textos.OrgBPropuestas.T(r.Context()), Href: list}, vbase.Crumb{Label: "#" + strconv.Itoa(n), Href: href}, vbase.Crumb{Label: textos.OrgBTitulosAnteriores.T(r.Context())})
	s.render(w, r, http.StatusOK, vcuentas.OldTitlesView(vcuentas.OldTitlesVM{Page: pg, Ref: ref, Kind: "proposal", Number: n, Current: pr.Title, Titles: titles, Kept: kept, Second: !opened, Pending: pending, Ask: s.askAbout(), Href: href, BackLabel: textos.OrgBVolverPropuesta.T(r.Context()), InJig: inJig}))
}

func (s *Server) propTitleDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, n, ok := s.propTitlesRight(w, r, ref, u)
	if !ok {
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/propuestas/" + strconv.Itoa(n) + "/titulos"
	if !s.confirmed(w, r, to) {
		return
	}
	event, err := strconv.ParseInt(formVal(r, "cambio"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	if who.Moderator {
		opened, err := s.props.OpenedBy(ctx, ref.Project, n, who.UserID)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		if !opened && !s.requireConfirmed(w, r, *u) {
			return
		}
	}
	got, err := s.props.PurgeTitle(ctx, ref.Project, n, event, formVal(r, "campo"), who)
	if err != nil {
		s.auditPurgeRequest(r, ref, u, "proposal:"+strconv.Itoa(n), err)
		s.purgeFail(w, r, to, err)
		return
	}
	s.auditPurge(r, ref, u, "proposal", ref.Project.Slug+"#"+strconv.Itoa(n), "proposal:"+strconv.Itoa(n), got, true)
	done := textos.OrgBEliminado.T(r.Context())
	// Si no se puede mirar, ya está eliminado y lo dijo la confirmación.
	if inJig, err := s.props.TitleInJig(ctx, ref.Project, n); err == nil && inJig.Merged != 0 {
		done += textos.OrgBSigueEnHistorial.T(ctx, strconv.FormatUint(inJig.Merged, 10))
	}
	s.avisoSet(w, "ok", done)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// propTitlesHref es el enlace a los títulos anteriores de pr, si hay uno a la vista y quien mira puede eliminarlo; si no, "".
func (s *Server) propTitlesHref(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u *store.User, number int, entries []conv.Entry) (string, error) {
	who, ok := s.purgerOf(ctx, r, ref, u)
	if !ok || !slices.ContainsFunc(entries, func(e conv.Entry) bool {
		return e.Event != nil && e.Event.Kind == "renamed" && vbase.Str(e.Event.Data["from"]) != ""
	}) {
		return "", nil
	}
	can, err := s.props.CanPurgeTitles(ctx, ref.Project, number, who)
	if err != nil || !can {
		return "", err
	}
	return ref.Base() + "/propuestas/" + strconv.Itoa(number) + "/titulos", nil
}

// ---------- lo borrado del proyecto ----------

func (s *Server) trashPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "borrado", textos.OrgBTextoEliminado.T(r.Context()))
	if !ok {
		return
	}
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	items, err := s.conv.Trash(r.Context(), ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrado.T(r.Context()), err.Error())
		return
	}
	vm := vcuentas.TrashVM{ProjectSettingsVM: base, Enabled: s.conv.PurgeEnabled, Full: len(items) == conv.MaxTrash, Ask: s.askAbout()}
	pending, err := s.pendingPurges(r.Context(), ref, who.UserID, func(t conv.Target) bool { return t.Kind == "comment" })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrado.T(r.Context()), err.Error())
		return
	}
	for _, it := range items {
		row := vcuentas.TrashRow{TrashItem: it, Where: it.SubjectKind + " " + it.SubjectKey}
		if p, ok := pending[conv.CommentTarget(it.ID)]; ok {
			row.Pending = &p
		}
		c, err := s.conv.Comment(r.Context(), it.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrado.T(r.Context()), err.Error())
			return
		}
		wrote, err := s.conv.IsWriter(r.Context(), c, who.UserID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrado.T(r.Context()), err.Error())
			return
		}
		row.Second = !wrote
		if err := s.trashKept(r.Context(), &row, who.UserID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrado.T(r.Context()), err.Error())
			return
		}
		if k, found := s.conv.KindOf(it.SubjectKind); found {
			row.Where = k.Label + " " + k.Ref(it.SubjectKey)
			row.Href = ref.Base() + k.Path(it.SubjectKey)
		}
		vm.Rows = append(vm.Rows, row)
		vm.Bytes += it.Bytes
	}
	s.render(w, r, http.StatusOK, vcuentas.TrashView(vm))
}

// trashKept marca en row lo que el servidor no le dejaría a user eliminar. Solo se pregunta por lo que puede estar guardado:
// lo suyo, lo reportado, oculto o borrado por otra persona, y lo que tiene traslados (cuenta lo de toda la cadena).
func (s *Server) trashKept(ctx context.Context, row *vcuentas.TrashRow, user uuid.UUID) error {
	it := row.TrashItem
	if !it.Reported && !it.Hidden && it.DeletedBy == it.Author && (it.AuthorID == nil || *it.AuthorID != user) {
		chain, err := s.conv.Chain(ctx, store.ConvComment{ID: it.ID})
		if err != nil || len(chain) < 2 {
			return err
		}
	}
	c, err := s.conv.Comment(ctx, it.ID)
	if err != nil {
		return err
	}
	switch err := s.conv.PurgeRefusal(ctx, c, user); {
	case errors.Is(err, conv.ErrKept):
		row.Own = true
	case errors.Is(err, conv.ErrReported):
		row.Reported = true
	default:
		return err
	}
	return nil
}

// trashPurge elimina ya un comentario borrado (campo «id») o todos los listados.
func (s *Server) trashPurge(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	if !who.Moderator {
		s.fail(w, r, http.StatusForbidden, textos.OrgBAjustesMantenedores.T(r.Context()), textos.OrgBPideMantenedor.T(r.Context()))
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/ajustes/borrado"
	// Uno solo lo decide el servicio según de qué sea (PurgesByHand); vaciar todo, no con la eliminación apagada.
	if !s.conv.PurgeEnabled && formVal(r, "id") == "" {
		s.purgeFail(w, r, to, conv.ErrPurgeOff)
		return
	}
	if !s.confirmed(w, r, to) || !s.requireConfirmed(w, r, *u) {
		return
	}
	// Cada eliminación se anota con su comentario en la misma transacción: si no se puede anotar, no se elimina.
	record := func(ctx context.Context, q store.Querier, c store.ConvComment, ids []uuid.UUID, bytes int64, askedBy string) error {
		detail := conv.PurgeDetail(c, ids, bytes, "a mano")
		if askedBy != "" {
			detail["pedido_por"] = askedBy
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurge, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	var got conv.Emptied
	var err error
	if raw := formVal(r, "id"); raw != "" {
		id, perr := uuid.Parse(raw)
		if perr != nil {
			s.notFound(w, r)
			return
		}
		var done bool
		if got.Bytes, done, err = s.conv.PurgeBy(ctx, ref.Project.ID, id, who.UserID, record); done {
			got.Comments = 1
		}
	} else {
		got, err = s.conv.EmptyTrash(ctx, ref.Project.ID, who.UserID, record)
	}
	if err != nil {
		s.auditPurgeRequest(r, ref, u, formVal(r, "id"), err)
		s.purgeFail(w, r, to, err)
		return
	}
	kind, msg := "ok", textos.OrgBComentarios.T(ctx, strconv.Itoa(got.Comments))
	if got.Pending > 0 {
		kind = "aviso"
		msg += textos.OrgBSinElimPendientes.T(ctx, strconv.Itoa(got.Pending))
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurgeRequest, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"proyecto": ref.Project.Slug, "comentarios": got.Pending}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	if got.Reported > 0 {
		kind = "aviso"
		msg += textos.OrgBSinElimReporte.T(ctx, strconv.Itoa(got.Reported))
	}
	if got.Kept > 0 {
		kind = "aviso"
		msg += textos.OrgBSinElimTuyos.T(ctx, strconv.Itoa(got.Kept))
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}
