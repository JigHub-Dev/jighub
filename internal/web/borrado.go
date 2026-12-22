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
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func init() {
	auditLabels[audit.ConversationVersionPurge] = "Eliminó una versión de un texto"
	auditLabels[audit.ConversationPurge] = "Eliminó lo borrado de un proyecto"
	auditLabels[audit.ConversationPurgeRequest] = "Pidió eliminar un texto de otra persona"
	auditLabels[audit.ConversationPurgeCancel] = "Descartó una petición de eliminar"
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
func (s *Server) purgerOf(ctx context.Context, r *http.Request, ref ProjectRef, u *store.User) (conv.Purger, bool) {
	bearer := strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ")
	if _, token := ctxActor(ctx); token || bearer || u == nil || u.Kind == "agent" {
		return conv.Purger{}, false
	}
	return conv.Purger{UserID: u.ID, Name: u.Handle, Moderator: s.canModerate(ctx, u, ref)}, true
}

// purgerOrFail responde si quien lo pide no puede: sin sesión, a entrar; con token o agente, 403.
func (s *Server) purgerOrFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (conv.Purger, bool) {
	if u == nil {
		s.toLogin(w, r)
		return conv.Purger{}, false
	}
	who, ok := s.purgerOf(r.Context(), r, ref, u)
	if !ok {
		s.fail(w, r, http.StatusForbidden, "Eliminar es de una persona con su sesión", "Ni un token ni un agente pueden eliminar texto de verdad.")
	}
	return who, ok
}

// confirmed exige la casilla de confirmación del formulario.
func (s *Server) confirmed(w http.ResponseWriter, r *http.Request, to string) bool {
	if formVal(r, "confirmar") == "si" {
		return true
	}
	s.avisoSet(w, "aviso", "No se eliminó nada: falta marcar la casilla de confirmación.")
	http.Redirect(w, r, to, http.StatusSeeOther)
	return false
}

// purgeFail convierte los errores de una eliminación en el aviso de la página a la que se vuelve.
func (s *Server) purgeFail(w http.ResponseWriter, r *http.Request, to string, err error) {
	msg := "No se pudo eliminar. Es un fallo nuestro; inténtalo de nuevo y, si sigue, mira el registro del servidor."
	switch {
	case errors.Is(err, conv.ErrNeedsSecond): // no es un fallo: la petición quedó anotada
		s.avisoSet(w, "aviso", "No se eliminó todavía. "+firstUpper(err.Error())+".")
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	case errors.Is(err, conv.ErrNotFound), errors.Is(err, issues.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, conv.ErrNotAllowed), errors.Is(err, conv.ErrPurged), errors.Is(err, conv.ErrPurgeOff), errors.Is(err, conv.ErrReported), errors.Is(err, conv.ErrKept), errors.Is(err, issues.ErrCurrentTitle):
		msg = firstUpper(err.Error()) + "."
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

const purgedDone = "Eliminado. Si era una contraseña o una clave, cámbiala: borrarla aquí no la hace segura."

// auditPurge anota quién eliminó qué versión y, si el texto era de un agente, de cuál. Nunca el texto.
func (s *Server) auditPurge(r *http.Request, ref ProjectRef, u *store.User, kind, id, subject string, got conv.PurgedVersion, title bool) {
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

func (s *Server) versionDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	done := purgedDone
	if got.IssueCopy != 0 {
		done += " También se quitó la copia en el issue #" + strconv.Itoa(int(got.IssueCopy)) + "."
	}
	if got.DiscussionCopy != 0 {
		done += " También se quitó la copia en la discusión #" + strconv.Itoa(int(got.DiscussionCopy)) + "."
	}
	s.avisoSet(w, "ok", done)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ---------- títulos anteriores de un issue ----------

// OldTitlesVM es la página de títulos anteriores de un issue o de una propuesta.
type OldTitlesVM struct {
	Page
	Ref     ProjectRef
	Kind    string // «issue» o «proposal» (conv.TitleTarget)
	Number  int
	Current string
	Titles  []issues.OldTitle
	Arrived bool                    // llegó de otro proyecto: los títulos que solo tuvo allí están en el issue de origen
	Kept    map[string]bool         // los que quien mira no puede eliminar por ahora (issues.KeptTitles)
	Second  bool                    // el texto es de otra persona: eliminar pide una segunda
	Pending map[string]PendingPurge // por objetivo (conv.TitleTarget)
	Ask     string                  // a dónde preguntar por ellos (askAbout)

	// Href es la página del issue o de la propuesta, y BackLabel el botón que vuelve a ella.
	Href, BackLabel string
	InJig           proposals.InJig // de una propuesta: lo que jig guarda y eliminar aquí no quita
}

// askAbout es la página de contacto de la instalación, o nada si no se configuró.
func (s *Server) askAbout() string {
	if s.cfg.AbuseContact == "" {
		return ""
	}
	return "/legal/abuso"
}

func (s *Server) oldTitlesPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusForbidden, "No puedes eliminar títulos anteriores", "Lo puede hacer quien abrió el issue o quien modera el proyecto.")
		return
	}
	titles, err := s.issues.OldTitles(ctx, p, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	kept, err := s.issues.KeptTitles(ctx, p, n, who)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	moved, err := s.issues.TransferInfoOf(ctx, p, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	opened, err := s.issues.Opened(ctx, p, n, who.UserID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	pending, err := s.pendingPurges(ctx, ref, who.UserID, func(t conv.Target) bool { return t.Subject == "issue" && t.Number == n })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	href := ref.Base() + "/issues/" + strconv.Itoa(n)
	pg := s.lite(w, r, ref, u, "issues", "Títulos anteriores", Crumb{Label: "Issues", Href: ref.Base() + "/issues"}, Crumb{Label: "#" + strconv.Itoa(n), Href: href}, Crumb{Label: "Títulos anteriores"})
	s.render(w, r, http.StatusOK, oldTitlesView(OldTitlesVM{Page: pg, Ref: ref, Kind: "issue", Number: n, Current: i.Title, Titles: titles, Arrived: moved.From != nil, Kept: kept, Second: !opened, Pending: pending, Ask: s.askAbout(), Href: href, BackLabel: "Volver al issue"}))
}

func (s *Server) oldTitleDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	s.avisoSet(w, "ok", purgedDone)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ---------- títulos anteriores de una propuesta ----------

// propTitlesRight es quien pide eliminar títulos de la propuesta n de la URL: responde si no puede.
func (s *Server) propTitlesRight(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (who conv.Purger, n int, ok bool) {
	if who, ok = s.purgerOrFail(w, r, ref, u); !ok {
		return who, 0, false
	}
	if n, ok = s.propNumber(r); !ok {
		s.notFound(w, r)
		return who, 0, false
	}
	return who, n, true
}

func (s *Server) propTitlesPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusForbidden, "No puedes eliminar títulos anteriores", "Lo puede hacer quien abrió la propuesta o quien modera el proyecto.")
		return
	}
	titles, err := s.props.OldTitles(ctx, ref.Project, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	kept, err := s.props.KeptTitles(ctx, ref.Project, n, who)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	inJig, err := s.props.TitleInJig(ctx, ref.Project, n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	opened, err := s.props.OpenedBy(ctx, ref.Project, n, who.UserID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	pending, err := s.pendingPurges(ctx, ref, who.UserID, func(t conv.Target) bool { return t.Subject == "proposal" && t.Number == n })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los títulos", err.Error())
		return
	}
	href := list + "/" + strconv.Itoa(n)
	pg := s.lite(w, r, ref, u, "propuestas", "Títulos anteriores", Crumb{Label: "Propuestas", Href: list}, Crumb{Label: "#" + strconv.Itoa(n), Href: href}, Crumb{Label: "Títulos anteriores"})
	s.render(w, r, http.StatusOK, oldTitlesView(OldTitlesVM{Page: pg, Ref: ref, Kind: "proposal", Number: n, Current: pr.Title, Titles: titles, Kept: kept, Second: !opened, Pending: pending, Ask: s.askAbout(), Href: href, BackLabel: "Volver a la propuesta", InJig: inJig}))
}

func (s *Server) propTitleDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	done := purgedDone
	// Si no se puede mirar, ya está eliminado y lo dijo la confirmación.
	if inJig, err := s.props.TitleInJig(ctx, ref.Project, n); err == nil && inJig.Merged != 0 {
		done += " Puede seguir en el historial del proyecto (@" + strconv.FormatUint(inJig.Merged, 10) + "): si era una clave, cámbiala."
	}
	s.avisoSet(w, "ok", done)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// propTitlesHref es el enlace a los títulos anteriores de pr, si hay uno a la vista y quien mira puede eliminarlo; si no, "".
func (s *Server) propTitlesHref(ctx context.Context, r *http.Request, ref ProjectRef, u *store.User, number int, entries []conv.Entry) (string, error) {
	who, ok := s.purgerOf(ctx, r, ref, u)
	if !ok || !slices.ContainsFunc(entries, func(e conv.Entry) bool {
		return e.Event != nil && e.Event.Kind == "renamed" && str(e.Event.Data["from"]) != ""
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

// TrashRow es un comentario borrado sin eliminar, para la lista (sin su texto).
type TrashRow struct {
	conv.TrashItem
	Where, Href string
	// Own: es de quien mira, o escribió en él, y está guardado: no puede eliminarlo. No se dice por qué.
	Own bool
	// Second: es de otra persona; eliminarlo pide una segunda. Pending: ya está pedido.
	Second  bool
	Pending *PendingPurge
}

// TrashVM es «Ajustes → Borrado».
type TrashVM struct {
	ProjectSettingsVM
	Enabled bool
	Rows    []TrashRow
	Bytes   int64
	Full    bool   // hay más de las que se listan
	Ask     string // a dónde preguntar por lo que no se puede eliminar (askAbout)
}

// byHand dice si la fila se puede eliminar aquí: con la eliminación apagada, solo las páginas de la wiki.
func (vm TrashVM) byHand(r TrashRow) bool { return vm.Enabled || r.SubjectKind == conv.WikiKind }

// canEmpty dice si vaciar la lista eliminaría algo: si no, no se ofrece.
func (vm TrashVM) canEmpty() bool {
	return vm.Enabled && slices.ContainsFunc(vm.Rows, func(r TrashRow) bool { return !r.Reported && !r.Own })
}

func (s *Server) trashPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "borrado", "Texto eliminado")
	if !ok {
		return
	}
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	items, err := s.conv.Trash(r.Context(), ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo borrado", err.Error())
		return
	}
	vm := TrashVM{ProjectSettingsVM: base, Enabled: s.conv.PurgeEnabled, Full: len(items) == conv.MaxTrash, Ask: s.askAbout()}
	pending, err := s.pendingPurges(r.Context(), ref, who.UserID, func(t conv.Target) bool { return t.Kind == "comment" })
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo borrado", err.Error())
		return
	}
	for _, it := range items {
		row := TrashRow{TrashItem: it, Where: it.SubjectKind + " " + it.SubjectKey}
		if p, ok := pending[conv.CommentTarget(it.ID)]; ok {
			row.Pending = &p
		}
		c, err := s.conv.Comment(r.Context(), it.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo borrado", err.Error())
			return
		}
		wrote, err := s.conv.IsWriter(r.Context(), c, who.UserID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo borrado", err.Error())
			return
		}
		row.Second = !wrote
		if err := s.trashKept(r.Context(), &row, who.UserID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo borrado", err.Error())
			return
		}
		if k, found := s.conv.KindOf(it.SubjectKind); found {
			row.Where = k.Label + " " + k.Ref(it.SubjectKey)
			row.Href = ref.Base() + k.Path(it.SubjectKey)
		}
		vm.Rows = append(vm.Rows, row)
		vm.Bytes += it.Bytes
	}
	s.render(w, r, http.StatusOK, trashView(vm))
}

// trashKept marca en row lo que el servidor no le dejaría a user eliminar. Solo se pregunta por lo que puede estar guardado:
// lo suyo, lo reportado, oculto o borrado por otra persona, y lo que tiene traslados (cuenta lo de toda la cadena).
func (s *Server) trashKept(ctx context.Context, row *TrashRow, user uuid.UUID) error {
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
func (s *Server) trashPurge(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	if !who.Moderator {
		s.fail(w, r, http.StatusForbidden, "Los ajustes son de mantenedores", "Pídele el rol de mantenedor a quien es dueño del proyecto.")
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
	kind, msg := "ok", "Comentarios eliminados: "+strconv.Itoa(got.Comments)+"."
	if got.Pending > 0 {
		kind = "aviso"
		msg += " Sin eliminar todavía: " + strconv.Itoa(got.Pending) + " de otras personas, que quedan pedidos hasta que los confirme alguien más."
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurgeRequest, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"proyecto": ref.Project.Slug, "comentarios": got.Pending}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	if got.Reported > 0 {
		kind = "aviso"
		msg += " Sin eliminar: " + strconv.Itoa(got.Reported) + ", porque hay un reporte abierto; se podrá vaciar cuando se resuelva."
	}
	if got.Kept > 0 {
		kind = "aviso"
		msg += " Sin eliminar: " + strconv.Itoa(got.Kept) + " de textos tuyos o en los que escribiste, que no se pueden eliminar del todo por ahora."
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}
