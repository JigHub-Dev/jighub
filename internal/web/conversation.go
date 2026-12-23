package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/live"
	"jighub/internal/md"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
)

// Lo que sigue es la parte de la web que habla con los módulos conv, labels y review: la conversación de un cambio @N,
// las etiquetas, la revisión posterior y los avisos. Los permisos pasan todos por s.authz.Can.

func convProject(ref ProjectRef) conv.Project {
	return conv.Project{ID: ref.Project.ID, OrgID: ref.Org.ID, OrgSlug: ref.Org.Slug, Slug: ref.Project.Slug}
}

func landSubject(ref ProjectRef, tx uint64) conv.Subject {
	return conv.Subject{Project: convProject(ref), Kind: "land", Key: strconv.FormatUint(tx, 10)}
}

// convActor es quien escribe: una persona o un agente con cuenta.
func convActor(u store.User) conv.Actor {
	a := conv.User(u.ID, u.Handle)
	if u.Kind == "agent" {
		a.Kind = "agent"
	}
	return a
}

func (s *Server) can(ctx context.Context, u *store.User, act authz.Action, ref ProjectRef) bool {
	if a, ok := ctxActor(ctx); ok { // petición con token: vale su alcance, no el de la cuenta entera
		return s.authz.Can(ctx, a, act, authz.ProjectRes(ref.Project))
	}
	return s.authz.Can(ctx, actorOf(u), act, authz.ProjectRes(ref.Project))
}

// ---------- avisos de una sola vez (cookie) ----------

// Los avisos tras un formulario viajan en una cookie de 30 s con un código (nunca texto libre), y se muestran una vez.
var flashTexts = map[string][2]string{
	"vacio":            {"aviso", "Escribe algo antes de enviar."},
	"largo":            {"aviso", "El texto es demasiado largo."},
	"etiqueta":         {"aviso", "No se pudo cambiar la etiqueta."},
	"sin-reparo":       {"aviso", "Ese reparo ya está resuelto o ya no existe."},
	"sin-hilo":         {"aviso", "Ese hilo ya no existe. Envía tu respuesta como un comentario nuevo."},
	"no-guardado":      {"peligro", "No pudimos confirmar que se guardara. Es un fallo nuestro: comprueba si aparece antes de enviarlo otra vez."},
	"enlace":           {"aviso", "No encontré ese destino: escribe @12, #7 o proyecto@3."},
	"enlazado":         {"ok", "Enlace guardado."},
	"sinlinea":         {"aviso", "Esa línea ya no está en el diff."},
	"guardado":         {"ok", "Guardado."},
	"descrito":         {"ok", "Descripción guardada."},
	"revisado":         {"ok", "Marcado como revisado. El tronco sigue igual: la revisión nunca lo bloquea."},
	"reparo":           {"ok", "Reparo anotado. El agente que entró el cambio recibe un aviso."},
	"resuelto":         {"ok", "Reparo resuelto."},
	"nopuedes":         {"peligro", "No tienes permiso para hacer eso."},
	"etiq-ok":          {"ok", "Etiqueta guardada."},
	"deps-descarte":    {"ok", "Aviso descartado. Queda con su motivo en la lista de descartados."},
	"deps-reabierto":   {"ok", "Aviso reabierto."},
	"deps-motivo":      {"aviso", "Escribe el motivo, de hasta 500 caracteres."},
	"deps-estado":      {"aviso", "Ese aviso ya estaba así o ya no existe."},
	"etiq-borra":       {"ok", "Etiqueta borrada."},
	"reparo-sin":       {"aviso", "Explica el reparo: qué ves y qué esperabas."},
	"parte":            {"aviso", "Esa persona o agente tiene parte en este cambio y no puede darle el visto bueno. Pídesela a otra."},
	"propio":           {"aviso", "Este cambio es en parte tuyo: el visto bueno lo da otra persona. Sí puedes dejar un reparo."},
	"nombre":           {"aviso", "El nombre debe tener entre 1 y 50 caracteres y no puede llevar comillas ni comas."},
	"color":            {"aviso", "El color debe tener seis cifras hexadecimales, por ejemplo 2563eb."},
	"repetida":         {"aviso", "Ya hay una etiqueta con ese nombre."},
	"descripcion":      {"aviso", "La descripción admite hasta 200 caracteres."},
	"pedida":           {"ok", "Revisión pedida. Lo verá en «Para mirar»; se marca hecha cuando deje su revisión."},
	"ya-pedida":        {"aviso", "Esa revisión ya estaba pedida."},
	"retirada":         {"ok", "Solicitud de revisión retirada."},
	"rev-pedida":       {"ok", "Revisión pedida. Lo verá en «Para mirar» y en sus propuestas por revisar."},
	"rev-no":           {"aviso", "Solo se le puede pedir a quien puede unir en este proyecto."},
	"rev-equipo":       {"ok", "Revisión pedida al equipo: a quienes pueden unir aquí o, si reparte sus revisiones, a las que le tocan."},
	"rev-equipo-uno":   {"ok", "Revisión pedida a una persona del equipo."},
	"rev-equipo-nadie": {"aviso", "No se pidió a nadie más: en ese equipo no hay quien pueda revisarlo, o ya lo tiene pedido."},
	"rev-sin-equipo":   {"aviso", "No hay ningún equipo con ese nombre al que puedas pedírselo."},
	"rev-regla":        {"aviso", "No se pudo pedir: la propuesta ya no está abierta, es de esa persona o ya llegó al máximo de peticiones."},
	"sin-revisor":      {"aviso", "Esa persona o agente no está en el proyecto."},
	"a-ti":             {"aviso", "No puedes pedirte la revisión a ti mismo."},
	"nota-larga":       {"aviso", "La nota de la solicitud admite hasta 500 caracteres."},
	"sin-solicitud":    {"aviso", "Esa solicitud ya no está pendiente."},
	"vista-ok":         {"ok", "Búsqueda guardada."},
	"vista-borrada":    {"ok", "Búsqueda borrada."},
	"vista-repetida":   {"aviso", "Ya tienes una búsqueda guardada con ese nombre."},
	"vista-limite":     {"aviso", "Llegaste a las 20 búsquedas guardadas: borra alguna."},
	"vista-nombre":     {"aviso", "El nombre debe tener entre 1 y 60 caracteres."},
	"vista-busqueda":   {"aviso", "La búsqueda está vacía, es demasiado larga o tiene demasiados valores."},
	"tarea-vieja":      {"aviso", "El texto cambió mientras lo mirabas. Revisa la lista y vuelve a marcar."},
	"bloqueada":        {"aviso", "La conversación está bloqueada: solo quien mantiene el proyecto puede comentar."},
	"moderada":         {"aviso", "Quien mantiene el proyecto bloqueó la conversación de esta propuesta: no puedes comentar en ella, cambiar su título o descripción ni reabrirla. Sí puedes borrar tus comentarios."},
	"pendiente-fija":   {"aviso", "La propuesta espera la aprobación de una zona protegida: hasta que jig la decida, solo quien puede unir en este proyecto cambia su título o descripción."},
	"unida-fija":       {"aviso", "La propuesta ya está unida: su título y su descripción son el registro de lo que entró, y solo quien puede unir en este proyecto los cambia."},
	"lote-enviado":     {"ok", "Revisión enviada. Tus comentarios pendientes ya están publicados."},
	"lote-descarte":    {"ok", "Revisión descartada. Los comentarios pendientes se borraron."},
	"lote-vacio":       {"aviso", "No tienes comentarios pendientes que enviar en este cambio."},
	"lote-estado":      {"aviso", "Elige cómo enviar la revisión: comentar, revisado o con reparos."},
	"lote-invalido":    {"aviso", "Un comentario pendiente solo puede ser un comentario nuevo sobre una línea del diff."},
}

func (s *Server) setFlash(w http.ResponseWriter, code string) {
	http.SetCookie(w, &http.Cookie{Name: "jighub_flash", Value: code, Path: "/", MaxAge: 30, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()})
}

// takeFlash lee y borra el aviso pendiente.
func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) (kind, text string) {
	c, err := r.Cookie("jighub_flash")
	if err != nil {
		return "", ""
	}
	http.SetCookie(w, &http.Cookie{Name: "jighub_flash", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.Secure()})
	if f, ok := flashTexts[c.Value]; ok {
		return f[0], f[1]
	}
	return "", ""
}

// flashFor traduce el error de un módulo a un código de aviso.
func flashFor(err error) string {
	switch {
	case errors.Is(err, conv.ErrEmpty):
		return "vacio"
	case errors.Is(err, conv.ErrTooLong):
		return "largo"
	case errors.Is(err, proposals.ErrModerated):
		return "moderada"
	case errors.Is(err, proposals.ErrMergedRecord):
		return "unida-fija"
	case errors.Is(err, proposals.ErrPendingRecord):
		return "pendiente-fija"
	case errors.Is(err, conv.ErrLocked):
		return "bloqueada"
	case errors.Is(err, conv.ErrBadAnchor):
		return "sinlinea"
	case errors.Is(err, conv.ErrNoPending):
		return "lote-vacio"
	case errors.Is(err, review.ErrBatchState):
		return "lote-estado"
	case errors.Is(err, conv.ErrBadPending):
		return "lote-invalido"
	case errors.Is(err, conv.ErrStale), errors.Is(err, conv.ErrBadTask):
		return "tarea-vieja"
	case errors.Is(err, conv.ErrBadLink):
		return "enlace"
	case errors.Is(err, review.ErrNeedBody):
		return "reparo-sin"
	case errors.Is(err, review.ErrOwnChange):
		return "propio"
	case errors.Is(err, review.ErrPartyReviewer):
		return "parte"
	case errors.Is(err, review.ErrNotOpen):
		return "sin-reparo"
	case errors.Is(err, review.ErrNoReviewer):
		return "sin-revisor"
	case errors.Is(err, review.ErrSelf):
		return "a-ti"
	case errors.Is(err, review.ErrNoteLong):
		return "nota-larga"
	case errors.Is(err, review.ErrNoRequest):
		return "sin-solicitud"
	case errors.Is(err, labels.ErrName):
		return "nombre"
	case errors.Is(err, labels.ErrColor):
		return "color"
	case errors.Is(err, labels.ErrTaken):
		return "repetida"
	case errors.Is(err, labels.ErrDesc):
		return "descripcion"
	case errors.Is(err, labels.ErrNotFound):
		return "etiqueta"
	case errors.Is(err, conv.ErrBadThread):
		return "sin-hilo"
	}
	return "no-guardado"
}

// ---------- escritura: envoltorio común ----------

type writeFn func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User)

// writer exige sesión y el permiso act sobre el proyecto antes de dejar pasar una escritura.
func (s *Server) writer(act authz.Action, h writeFn) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User) {
		r, ok := s.mayWrite(w, r, ref, up, act)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		h(w, r, ref, *up)
		s.pulseWrite(r, ref)
	}
}

// mayWrite dice si esta persona puede escribir en el proyecto: sesión, permiso, bloqueos y límites de interacción. Si no, ya
// respondió. No lee el cuerpo de la petición salvo, al rechazar, el «volver» del formulario.
func (s *Server) mayWrite(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User, act authz.Action) (*http.Request, bool) {
	if up == nil {
		if wantsJSON(r) {
			s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para participar."})
			return r, false
		}
		s.toLogin(w, r)
		return r, false
	}
	if !s.can(r.Context(), up, act, ref) {
		if wantsJSON(r) {
			s.writeJSON(w, http.StatusForbidden, map[string]string{"error": "No tienes permiso para hacer eso."})
			return r, false
		}
		s.setFlash(w, "nopuedes")
		http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
		return r, false
	}
	// Quien mantiene el proyecto bloqueó a esta cuenta (o a su responsable): puede leer, no participar (capa de comunidad).
	if act == authz.ProjectComment || act == authz.ProjectPropose {
		if blocked, _ := s.com.BlockedInProject(r.Context(), ref.Project.ID, *up); blocked {
			if wantsJSON(r) {
				s.writeJSON(w, http.StatusForbidden, map[string]string{"error": "Quien mantiene este proyecto limitó tu participación: puedes leerlo, no participar. Mira la nota y cómo apelar en la pestaña Comunidad."})
				return r, false
			}
			s.avisoSet(w, "peligro", "Quien mantiene este proyecto limitó tu participación: puedes leerlo, no participar. Mira la nota y cómo apelar en la pestaña Comunidad.")
			http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
			return r, false
		}
	}
	// El bloqueo de la organización también frena lo que se hace sobre una propuesta propia (moderacion_avanzada.go).
	if act == authz.ProjectPropose {
		if err := s.com.CheckOrgBlock(r.Context(), ref.Project, *up); err != nil {
			s.refuseGate(w, r, ref, err)
			return r, false
		}
	}
	// Quien hace triaje sigue escribiendo en lo bloqueado (conv.Writable).
	if s.can(r.Context(), up, authz.ProjectLand, ref) {
		r = r.WithContext(conv.WithModerator(r.Context()))
	}
	// Límites de interacción del proyecto (moderacion_avanzada.go). Proponer algo nuevo se comprueba dentro de proposals.
	if act == authz.ProjectComment {
		nr, stop := s.gated(w, r, ref, *up, community.ActComment)
		if stop {
			return r, false
		}
		r = nr
	}
	return r, true
}

// triageCtx deja reaccionar en un issue bloqueado a quien hace triaje (project.land), igual que comentar. Quien modera ya trae la
// marca (gated).
func (s *Server) triageCtx(ctx context.Context, ref ProjectRef, u store.User, kind string) context.Context {
	if kind == "issue" && s.can(ctx, &u, authz.ProjectLand, ref) {
		return conv.WithModerator(ctx)
	}
	return ctx
}

func wantsJSON(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || strings.Contains(r.Header.Get("Accept"), "application/json")
}

// backTo es a dónde vuelve el navegador tras un formulario: la página de origen si es del mismo proyecto.
func backTo(r *http.Request, ref ProjectRef) string {
	if v := r.FormValue("volver"); strings.HasPrefix(v, ref.Base()+"/") && !strings.ContainsAny(v, "\r\n") {
		return v
	}
	return ref.Base()
}

func (s *Server) done(w http.ResponseWriter, r *http.Request, ref ProjectRef, code, anchor string) {
	if code != "" {
		s.setFlash(w, code)
	}
	to := backTo(r, ref)
	if i := strings.IndexByte(to, '#'); i >= 0 {
		to = to[:i]
	}
	if anchor != "" {
		to += "#" + anchor
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// readInput lee el cuerpo como JSON o como formulario.
func readInput(r *http.Request, v any) error {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return json.NewDecoder(r.Body).Decode(v)
	}
	return nil
}

type commentIn struct {
	Body   string `json:"body"`
	Thread string `json:"thread"`
	Path   string `json:"path"`
	Side   string `json:"side"`
	Line   int    `json:"line"`
	Start  int    `json:"start"` // primera línea de un rango que acaba en line; 0, una sola
	Cell   int    `json:"cell"`  // celda (cuaderno) o fila (CSV/TSV) comentada, en lugar de line; 0, ninguna
	// Pending: el comentario por línea queda como pendiente de una revisión por lotes (lote.go): solo su autor lo ve.
	Pending bool `json:"pending"`
}

// wholeFile dice si se comenta un archivo entero: con path y sin línea, rango ni celda.
func (in commentIn) wholeFile() bool {
	return in.Path != "" && in.Line == 0 && in.Start == 0 && in.Cell == 0
}

func (s *Server) parseComment(r *http.Request) commentIn {
	var in commentIn
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		_ = readInput(r, &in)
		return in
	}
	in.Body, in.Thread, in.Path, in.Side = r.FormValue("body"), r.FormValue("thread"), r.FormValue("path"), r.FormValue("side")
	in.Line, _ = strconv.Atoi(r.FormValue("line"))
	in.Start, _ = strconv.Atoi(r.FormValue("start"))
	in.Cell, _ = strconv.Atoi(r.FormValue("cell"))
	in.Pending = r.FormValue("pendiente") == "1"
	return in
}

// landExists comprueba que el @N exista en el índice del tronco.
func (s *Server) landExists(ctx context.Context, ref ProjectRef, tx uint64) bool {
	get := func() bool {
		_, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: ref.Project.ID, Tx: int64(tx)})
		return err == nil
	}
	if get() {
		return true
	}
	// El índice puede ir detrás de la punta (un @N recién entrado): se pone al día una vez y se vuelve a mirar.
	return s.refresh(ctx, ref.Project) == nil && get()
}

// postComment abre un hilo, responde a uno o comenta una línea del diff.
func (s *Server) postComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := parseTx(r)
	if !ok || !s.landExists(ctx, ref, tx) {
		s.notFound(w, r)
		return
	}
	in := s.parseComment(r)
	ci := conv.CommentInput{Body: in.Body}
	if in.Thread != "" {
		id, err := uuid.Parse(in.Thread)
		if err != nil {
			s.commentFail(w, r, ref, conv.ErrBadThread)
			return
		}
		ci.ThreadID = &id
	} else if in.Cell != 0 { // sobre una celda o una fila (proposals.LandCellAnchor)
		if in.Line != 0 || in.Start != 0 {
			s.commentFail(w, r, ref, conv.ErrBadCell)
			return
		}
		a, err := proposals.LandCellAnchor(ctx, s.jd, ref.Project.JigdProject, tx, in.Path, in.Side, in.Cell)
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		ci.Anchor = a
	} else if in.wholeFile() {
		if !s.fileInChange(ctx, ref, tx, in.Path) {
			s.commentFail(w, r, ref, conv.ErrNotInChange)
			return
		}
		ci.Anchor = conv.FileAnchor(tx, in.Path)
	} else if in.Path != "" {
		ctxLines, err := s.diffContext(ctx, ref, tx, in.Path, in.Side, in.Start, in.Line)
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		ci.Anchor = &conv.Anchor{Tx: tx, Path: in.Path, Side: in.Side, Start: in.Start, Line: in.Line, Ctx: ctxLines}
	}
	ci.Pending = in.Pending
	if ci.Pending {
		quiet(r) // un pendiente no avisa a nadie: tampoco a la página en vivo de los demás
	}
	c, err := s.conv.AddComment(ctx, landSubject(ref, tx), convActor(u), ci)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusCreated, s.threadJSONFor(ctx, ref, tx, &u, rootOf(c)))
		return
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

// fileInChange dice si path es uno de los archivos que cambia @tx, tenga o no texto que comparar.
func (s *Server) fileInChange(ctx context.Context, ref ProjectRef, tx uint64, path string) bool {
	d, err := s.fileDiff(ctx, ref, tx, path)
	if err != nil {
		return false
	}
	for _, f := range d.Files {
		if f.Path == path {
			return true
		}
	}
	return false
}

func (s *Server) commentFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, err error) {
	if isTextRefusal(err) { // la regla cambió entre mirarla y escribir
		s.refuseIssueText(w, r, ref, err)
		return
	}
	if s.overLimit(w, r, err) {
		return
	}
	if errors.Is(err, conv.ErrReadOnly) { // la ruta de un comentario no dice la sección: lo frena conv.Writable
		if wantsJSON(r) {
			s.writeJSON(w, http.StatusForbidden, map[string]string{"error": firstUpper(err.Error()) + "."})
			return
		}
		s.fail(w, r, http.StatusForbidden, "Solo lectura", firstUpper(err.Error())+".")
		return
	}
	status := http.StatusInternalServerError
	msg := "No se pudo guardar. Reintenta."
	switch {
	case errors.Is(err, conv.ErrOwnRestore), errors.Is(err, conv.ErrNotYourThread):
		status, msg = http.StatusForbidden, firstUpper(err.Error())+"."
	case errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong), errors.Is(err, conv.ErrBadAnchor), errors.Is(err, conv.ErrBadCell), errors.Is(err, conv.ErrBadThread), errors.Is(err, conv.ErrNotFound), errors.Is(err, conv.ErrBadEmoji), errors.Is(err, conv.ErrStale), errors.Is(err, conv.ErrBadTask), errors.Is(err, conv.ErrLocked),
		errors.Is(err, conv.ErrNoPending), errors.Is(err, conv.ErrBadPending), errors.Is(err, review.ErrNeedBody), errors.Is(err, review.ErrBatchState), errors.Is(err, review.ErrNoLand),
		errors.Is(err, review.ErrOwnChange), proposals.IsUserError(err):
		status, msg = http.StatusUnprocessableEntity, err.Error()
	default:
		s.logErr(r, err)
	}
	status = limitStatus(w, r, err, status)
	if wantsJSON(r) {
		s.writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	// Su texto dice qué hacer: no cabe en un aviso fijo.
	if (proposals.IsUserError(err) && !errors.Is(err, conv.ErrLocked)) || errors.Is(err, conv.ErrNotYourThread) {
		s.fail(w, r, status, "No se guardó", msg)
		return
	}
	s.done(w, r, ref, flashFor(err), "")
}

// diffContext busca en el diff del archivo en @N (cacheado para siempre) el contexto de una línea, o de un rango si start > 0.
func (s *Server) diffContext(ctx context.Context, ref ProjectRef, tx uint64, path, side string, start, line int) ([]conv.CtxLine, error) {
	d, err := s.fileDiff(ctx, ref, tx, path)
	if err != nil {
		return nil, conv.ErrBadAnchor
	}
	for _, f := range d.Files {
		if f.Path == path && f.Diff != "" {
			return conv.RangeFromDiff(f.Diff, side, start, line, 3)
		}
	}
	return nil, conv.ErrBadAnchor
}

func (s *Server) logErr(r *http.Request, err error) {
	// El registro del servidor es el lugar de los detalles; a la persona se le dice solo lo que puede hacer.
	slog.ErrorContext(r.Context(), "conversación", "ruta", r.URL.Path, "error", err)
}

// commentOf carga un comentario y comprueba que sea de este proyecto.
func (s *Server) commentOf(r *http.Request, ref ProjectRef) (store.ConvComment, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return store.ConvComment{}, false
	}
	c, err := s.conv.Comment(r.Context(), id)
	if err != nil || c.ProjectID != ref.Project.ID || subjectOff(ref, c.SubjectKind) || s.discussionWithheld(r, ref, c) {
		return store.ConvComment{}, false
	}
	return c, true
}

// ownWithheld carga, solo para borrar o eliminar lo propio, un comentario de una discusión oculta que quien pide no modera. A
// quien no lo escribió se le responde como si no existiera. Quien llama no pinta el hilo ni vuelve a la discusión.
func (s *Server) ownWithheld(r *http.Request, ref ProjectRef, u store.User) (store.ConvComment, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return store.ConvComment{}, false
	}
	c, err := s.conv.Comment(r.Context(), id)
	if err != nil || c.ProjectID != ref.Project.ID || subjectOff(ref, c.SubjectKind) || c.PendingBy != nil || !s.discussionWithheld(r, ref, c) {
		return store.ConvComment{}, false
	}
	wrote, err := s.conv.IsWriter(r.Context(), c, u.ID)
	if err != nil {
		s.logErr(r, err)
	}
	if err != nil || !wrote {
		return store.ConvComment{}, false
	}
	return c, true
}

// awayFromWithheld es a dónde vuelve quien actuó sobre lo suyo en una discusión oculta: la discusión y el historial le dan 404.
func awayFromWithheld(ref ProjectRef) string {
	if !ref.Project.DiscussionsOn {
		return ref.Base()
	}
	return ref.Base() + "/discusiones"
}

// discussionWithheld dice si c está en una discusión oculta que quien pide no modera: para quien no modera no hay historial,
// ni respuesta con el hilo, ni nada que tocar. Ante un fallo de lectura, sí.
func (s *Server) discussionWithheld(r *http.Request, ref ProjectRef, c store.ConvComment) bool {
	if c.SubjectKind != "discussion" {
		return false
	}
	n, err := strconv.ParseInt(c.SubjectKey, 10, 32)
	if err != nil {
		return false
	}
	d, err := s.q.GetDiscussion(r.Context(), store.GetDiscussionParams{ProjectID: c.ProjectID, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !d.Hidden {
		return false
	}
	u, ok := s.currentUser(r)
	return !ok || !s.canModerate(r.Context(), &u, ref)
}

func (s *Server) canEditComment(ctx context.Context, c store.ConvComment, u store.User, ref ProjectRef) bool {
	if c.SubjectKind == conv.WikiKind { // el texto de una página se edita desde la wiki (wiki.go)
		return false
	}
	// La descripción de una propuesta es de quien la propuso, no de quien la escribió el último.
	if c.Role == "description" && c.SubjectKind == "proposal" {
		n, err := strconv.Atoi(c.SubjectKey)
		if err != nil {
			return false
		}
		pr, err := s.props.Get(ctx, ref.Project, n)
		return err == nil && s.canEditProp(ctx, ref, u, pr)
	}
	if c.AuthorID != nil && *c.AuthorID == u.ID {
		return true
	}
	return s.can(ctx, &u, authz.ProjectSettings, ref)
}

func landOfComment(c store.ConvComment) uint64 {
	n, _ := strconv.ParseUint(c.SubjectKey, 10, 64)
	return n
}

func (s *Server) editComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.commentOf(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.canEditComment(r.Context(), c, u, ref) {
		s.deny(w, r, ref)
		return
	}
	ctx, err := s.textWrite(r.Context(), ref, u, c)
	if err != nil {
		s.refuseIssueText(w, r, ref, err)
		return
	}
	r = r.WithContext(ctx)
	in := s.parseComment(r)
	if c.Role == "description" && c.SubjectKind == "proposal" {
		n, _ := strconv.Atoi(c.SubjectKey)
		_, err = s.props.Rewrite(r.Context(), ref.Project, u, n, nil, &in.Body) // con sus reglas, no solo las de un texto
	} else if c.Role == "description" {
		err = s.conv.SetDescription(r.Context(), conv.Subject{Project: convProject(ref), Kind: c.SubjectKind, Key: c.SubjectKey}, convActor(u), in.Body)
	} else {
		_, err = s.conv.EditComment(r.Context(), c.ID, convActor(u), in.Body)
	}
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusOK, s.threadJSONOf(r.Context(), ref, c, &u, rootOf(c)))
		return
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

// toggleTask alterna una casilla `- [ ]` del texto de un comentario o de la descripción. Lo puede hacer quien puede editar
// ese texto; se guarda como una edición normal, con historial. Vuelve a la página desde la que se envió.
func (s *Server) toggleTask(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	c, ok := s.commentOf(r, ref)
	if !ok || c.DeletedAt.Valid {
		s.notFound(w, r)
		return
	}
	// Quien puede editar el texto; y, en la descripción de un cambio, quien puede entrar cambios (como en el formulario de la descripción).
	if !s.canEditComment(ctx, c, u, ref) && !(c.Role == "description" && c.SubjectKind == "land" && s.can(ctx, &u, authz.ProjectLand, ref)) {
		s.deny(w, r, ref)
		return
	}
	ctx, refused := s.textWrite(ctx, ref, u, c)
	if refused != nil {
		s.refuseIssueText(w, r, ref, refused)
		return
	}
	n, _ := strconv.Atoi(r.FormValue("n"))
	rev, _ := strconv.Atoi(r.FormValue("rev"))
	if _, err := s.conv.ToggleTask(ctx, c.ID, convActor(u), n, rev); err != nil {
		if errors.Is(err, conv.ErrStale) || errors.Is(err, conv.ErrBadTask) {
			s.setFlash(w, "tarea-vieja")
			http.Redirect(w, r, s.taskReturn(r, ref, c), http.StatusSeeOther)
			return
		}
		s.commentFail(w, r, ref, err)
		return
	}
	http.Redirect(w, r, s.taskReturn(r, ref, c), http.StatusSeeOther)
}

// taskReturn es a dónde vuelve quien marcó una casilla: la página que estaba mirando (si es de este proyecto) o, si el
// navegador no la dijo, la del objeto del que cuelga el texto; siempre en el texto marcado.
func (s *Server) taskReturn(r *http.Request, ref ProjectRef, c store.ConvComment) string {
	anchor := "#c-" + c.ID.String()
	if c.Role == "description" {
		anchor = "#descripcion"
	}
	if v := r.FormValue("volver"); strings.HasPrefix(v, ref.Base()+"/") && !strings.ContainsAny(v, "\r\n") {
		return strings.SplitN(v, "#", 2)[0] + anchor
	}
	if u, err := url.Parse(r.Referer()); err == nil && strings.HasPrefix(u.Path, ref.Base()+"/") {
		u.Scheme, u.Host, u.Fragment, u.User = "", "", "", nil
		return u.String() + anchor
	}
	if k, ok := s.conv.KindOf(c.SubjectKind); ok {
		return ref.Base() + k.Path(c.SubjectKey) + anchor
	}
	return ref.Base()
}

func rootOf(c store.ConvComment) uuid.UUID {
	if c.ThreadID != nil {
		return *c.ThreadID
	}
	return c.ID
}

func (s *Server) deny(w http.ResponseWriter, r *http.Request, ref ProjectRef) {
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": "No tienes permiso para hacer eso."})
		return
	}
	s.setFlash(w, "nopuedes")
	http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.commentOf(r, ref)
	withheld := false
	if !ok {
		c, ok = s.ownWithheld(r, ref, u)
		withheld = ok
	}
	if !ok || c.Role != "comment" {
		s.notFound(w, r)
		return
	}
	if !s.canEditComment(r.Context(), c, u, ref) {
		s.deny(w, r, ref)
		return
	}
	// Borrar lo que escribió otra persona es moderar y queda en la auditoría.
	mine, err := s.conv.IsWriter(r.Context(), c, u.ID)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if err := s.conv.DeleteComment(r.Context(), c.ID, convActor(u)); err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if !mine {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "moderation.comment.delete", ResourceKind: "comment", ResourceID: c.ID.String(),
			Detail: map[string]any{"sujeto": c.SubjectKind + ":" + c.SubjectKey}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	if withheld {
		if wantsJSON(r) {
			s.writeJSON(w, http.StatusOK, map[string]string{"gone": c.ID.String()})
			return
		}
		s.avisoSet(w, "ok", "Borraste tu comentario.")
		http.Redirect(w, r, awayFromWithheld(ref), http.StatusSeeOther)
		return
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusOK, s.threadJSONOf(r.Context(), ref, c, &u, rootOf(c)))
		return
	}
	s.done(w, r, ref, "", "conversacion")
}

func (s *Server) reactComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.commentOf(r, ref)
	if !ok {
		s.notFound(w, r)
		return
	}
	emoji := r.FormValue("emoji")
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Emoji string `json:"emoji"`
		}
		_ = readInput(r, &in)
		emoji = in.Emoji
	}
	if _, err := s.conv.ToggleReaction(s.triageCtx(r.Context(), ref, u, c.SubjectKind), c.ID, u.ID, emoji); err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusOK, s.threadJSONOf(r.Context(), ref, c, &u, rootOf(c)))
		return
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

func (s *Server) resolveThread(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.commentOf(r, ref)
	if !ok || c.ThreadID != nil {
		s.notFound(w, r)
		return
	}
	resolved := r.FormValue("resuelto") != "0"
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Resolved bool `json:"resolved"`
		}
		_ = readInput(r, &in)
		resolved = in.Resolved
	}
	if err := s.conv.SetResolved(r.Context(), c.ID, resolved, convActor(u)); err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusOK, s.threadJSONOf(r.Context(), ref, c, &u, c.ID))
		return
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

func (s *Server) postDescription(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	if err := s.conv.SetDescription(descriptionBase(r), landSubject(ref, tx), convActor(u), r.FormValue("body")); err != nil {
		if !s.staleDescription(w, r, err) {
			s.commentFail(w, r, ref, err)
		}
		return
	}
	s.done(w, r, ref, "descrito", "descripcion")
}

// descriptionBase ata la escritura a la revisión que la persona tenía delante (campo «base» del formulario). Sin él, manda
// quien guarda.
func descriptionBase(r *http.Request) context.Context {
	if n, err := strconv.Atoi(r.FormValue("base")); err == nil {
		return conv.WithBase(r.Context(), n)
	}
	return r.Context()
}

// staleDescription rechaza una descripción escrita sobre un texto que ya cambió. htmx no pinta un 409: la página no cambia y
// lo escrito se queda en el campo. Dice si respondió.
func (s *Server) staleDescription(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, conv.ErrStale) {
		return false
	}
	s.fail(w, r, http.StatusConflict, "La descripción no se guardó", "Alguien la cambió mientras la editabas. Copia lo que escribiste, recarga la página para ver la versión nueva y vuelve a guardar.")
	return true
}

// reactLand pone una reacción al cambio mismo (cuelga de su descripción).
func (s *Server) reactLand(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	id, err := s.conv.EnsureDescriptionID(r.Context(), landSubject(ref, tx))
	if err == nil {
		_, err = s.conv.ToggleReaction(r.Context(), id, u.ID, r.FormValue("emoji"))
	}
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	s.done(w, r, ref, "", "descripcion")
}

// commentHistory es el historial de ediciones de un comentario (fragmento HTML).
func (s *Server) commentHistory(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User) {
	c, ok := s.commentOf(r, ref)
	if !ok || (c.PendingBy != nil && (up == nil || *c.PendingBy != up.ID)) {
		s.notFound(w, r)
		return
	}
	hidden, err := s.conv.IsHidden(r.Context(), c.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el historial", err.Error())
		return
	}
	v := s.viewerOf(r.Context(), ref, up, s.canModerate(r.Context(), up, ref))
	// El botón de eliminar es de quien además puede leer las versiones (las reglas de History no cambian por poder eliminar).
	// transferred: llegó de otro proyecto, donde quedan sus versiones de antes.
	var right conv.PurgeRight
	transferred := false
	var pending map[string]PendingPurge
	report := ""
	if who, ok := s.purgerOf(r.Context(), r, ref, up); ok {
		var from []store.ConvComment
		right, err = s.conv.PurgeRightOf(r.Context(), c, who)
		if err == nil && right.Can {
			from, err = s.conv.Origins(r.Context(), c)
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el historial", err.Error())
			return
		}
		transferred = len(from) > 0
		if err == nil && right.Second {
			pending, err = s.pendingPurges(r.Context(), ref, who.UserID, func(t conv.Target) bool { return t.Kind == "version" && t.Comment == c.ID })
		}
		if err == nil {
			report, err = s.reportOwnHref(r.Context(), ref, c, who.UserID)
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el historial", err.Error())
			return
		}
	}
	hist, err := s.conv.History(r.Context(), c.ID, convProject(ref), v)
	// Lo oculto no se anuncia a quien no modera; de un borrado ajeno se dice quién y cuándo, sin texto; de una edición ajena a
	// quien no tiene rol, solo cuándo. Lo que nunca se editó no tiene nada que callar.
	withheld := errors.Is(err, conv.ErrNoText) && !hidden && (c.DeletedAt.Valid || c.EditedAt.Valid)
	if errors.Is(err, conv.ErrNoText) && !hidden && !withheld {
		err = nil
	}
	if errors.Is(err, conv.ErrNoText) && !withheld {
		s.notFound(w, r)
		return
	}
	if err != nil && !withheld {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el historial", err.Error())
		return
	}
	active, section, label, back := "tronco", "Tronco", "@"+c.SubjectKey, ref.Base()+"/cambio/"+c.SubjectKey
	where, volver := "el cambio", "Volver al cambio"
	switch c.SubjectKind {
	case "proposal":
		active, section, label, back = "propuestas", "Propuestas", "#"+c.SubjectKey, ref.Base()+"/propuestas/"+c.SubjectKey
		where, volver = "la propuesta", "Volver a la propuesta"
	case "issue":
		active, section, label, back = "issues", "Issues", "#"+c.SubjectKey, ref.Base()+"/issues/"+c.SubjectKey
		where, volver = "el issue", "Volver al issue"
	case "discussion":
		active, section, label, back = "discusiones", "Discusiones", "#"+c.SubjectKey, ref.Base()+"/discusiones/"+c.SubjectKey
		where, volver = "la discusión", "Volver a la discusión"
	case conv.WikiKind:
		active, section, label, back = "wiki", "Wiki", "Página", ref.Base()+"/wiki/-/p/"+c.SubjectKey
		where, volver = "la página", "Volver a la página"
	case conv.ReleaseKind:
		active, section, label, back = "versiones", "Versiones", c.SubjectKey, ref.Base()+"/versiones/"+c.SubjectKey
		where, volver = "la versión", "Volver a la versión"
	}
	vm := HistoryVM{Page: Page{Title: "Historial de ediciones", User: up, Proj: &ref, Active: active, Crumbs: []Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: section, Href: ref.Base() + "/" + active}, {Label: label, Href: back}, {Label: "Historial"}}},
		Revisions: hist, Author: c.AuthorName, Description: c.Role == "description", Deleted: c.DeletedAt.Valid, Hidden: hidden, Withheld: withheld, Back: back + "#c-" + c.ID.String(), Where: where, BackLabel: volver,
		Purged: c.PurgedAt.Valid, CanPurge: right.Can && !withheld, Kept: right.Kept, Right: right, Ask: s.askAbout(), Transferred: transferred && !withheld, Action: ref.Base() + "/comentarios/" + c.ID.String() + "/versiones/",
		Pending: pending, Comment: c.ID, ReportHref: report}
	if c.EditedAt.Valid {
		vm.EditedAt = c.EditedAt.Time
	}
	if c.DeletedAt.Valid {
		vm.DeletedAt = c.DeletedAt.Time
		if c.DeletedBy != nil {
			vm.DeletedBy = *c.DeletedBy
		}
	}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r) // lo que dejó una eliminación (borrado.go)
	s.render(w, r, http.StatusOK, historyView(vm))
}

// ---------- JSON para la isla del diff ----------

type jsonReaction struct {
	Key   string `json:"key"`
	Glyph string `json:"glyph"`
	Label string `json:"label"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine"`
	Who   string `json:"who"`
}

type jsonComment struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Agent  bool   `json:"agent,omitempty"`
	// AuthorID es la cuenta que firmó, para saber quién responde por ella; no viaja.
	AuthorID *uuid.UUID `json:"-"`
	Resp     string     `json:"resp,omitempty"`     // quien responde por el agente, sin «@»
	RespHref string     `json:"respHref,omitempty"` // vacío: se nombra sin enlace
	Photo    string     `json:"photo,omitempty"`    // dirección de la foto del autor; sin ella, iniciales
	HTML     string     `json:"html"`
	Raw      string     `json:"raw"`
	At       string     `json:"at"`
	Title    string     `json:"title"`
	Edited   bool       `json:"edited,omitempty"`
	Deleted  bool       `json:"deleted,omitempty"`
	CanEdit  bool       `json:"canEdit,omitempty"`
	Pending  bool       `json:"pending,omitempty"` // comentario de una revisión por lotes sin enviar (solo lo recibe su autor)
	Hidden   bool       `json:"hidden,omitempty"`  // oculto por moderación
	Mine     bool       `json:"mine,omitempty"`    // lo escribió quien mira
	EditedAt string     `json:"editedAt,omitempty"`
	// De un borrado: quién y cuándo. CanHistory: quien mira puede leer en el historial el texto anterior (de un borrado o de
	// una edición).
	DeletedBy  string         `json:"deletedBy,omitempty"`
	DeletedAt  string         `json:"deletedAt,omitempty"`
	CanHistory bool           `json:"canHistory,omitempty"`
	Reactions  []jsonReaction `json:"reactions,omitempty"`
	// Qué es del proyecto quien escribió, en una palabra, y su explicación (relacion.go). Creado no viaja: decide «Primera vez».
	Rel    string    `json:"rel,omitempty"`
	RelWhy string    `json:"relWhy,omitempty"`
	Creado time.Time `json:"-"`
}

type jsonThread struct {
	ID       string         `json:"id"`
	Path     string         `json:"path"`
	Side     string         `json:"side"`
	Line     int            `json:"line"`
	Start    int            `json:"start,omitempty"` // primera línea del rango; sin él, solo line
	Cell     int            `json:"cell,omitempty"`  // celda o fila comentada (celdas.jsx)
	Resolved bool           `json:"resolved,omitempty"`
	Pending  bool           `json:"pending,omitempty"`
	By       string         `json:"by,omitempty"`
	Ctx      []conv.CtxLine `json:"ctx,omitempty"`
	Comments []jsonComment  `json:"comments"`
	Omitted  int            `json:"omitted,omitempty"`  // respuestas que no van aquí: se leen en la conversación
	Outdated bool           `json:"outdated,omitempty"` // su línea ya no está: sale aparte, con lo que comentaba (Ctx)
}

func toJSONComment(c conv.Comment, base string) jsonComment {
	j := jsonComment{ID: c.ID.String(), Author: ui.NombreVisible(c.Author.Name), AuthorID: c.Author.ID, Agent: c.Author.Kind == "agent", HTML: c.HTML, Raw: c.Raw, At: ui.Rel(c.CreatedAt),
		Title: ui.FechaHora(c.CreatedAt.Local()), Edited: c.EditedAt != nil, Deleted: c.Deleted, CanEdit: c.CanEdit, Pending: c.Pending, Hidden: c.Hidden != nil, Mine: c.Mine, Creado: c.CreatedAt}
	j.CanHistory = c.CanHistory
	if c.EditedAt != nil {
		j.EditedAt = ui.Rel(*c.EditedAt)
	}
	if c.Deleted {
		j.DeletedBy, j.DeletedAt, j.Edited = c.DeletedBy, ui.Rel(c.DeletedAt), false
	}
	if c.Hidden != nil { // la isla del diff pinta HTML: el aviso ya va escrito (moderacion_avanzada.go)
		j.HTML = hiddenNoticeHTML(c, base) + j.HTML
		if c.Hidden.By == "" { // no modera (Load no le dice quién ocultó): el historial le respondería 404
			j.Edited = false
		}
	}
	for _, r := range c.Reactions {
		j.Reactions = append(j.Reactions, jsonReaction{Key: r.Emoji.Key, Glyph: r.Emoji.Glyph, Label: r.Emoji.Label, Count: r.Count, Mine: r.Mine, Who: strings.Join(r.Who, ", ")})
	}
	return j
}

func toJSONThread(t conv.Thread, base string) jsonThread {
	a := t.Root.Anchor
	j := jsonThread{ID: t.Root.ID.String(), Resolved: t.Resolved, By: t.ResolvedBy, Pending: t.Root.Pending}
	if a != nil {
		j.Path, j.Side, j.Start, j.Line, j.Ctx = a.Path, a.Side, a.Start, a.Line, a.Ctx
		j.Cell = a.Cell()
	}
	j.Omitted, j.Outdated = t.Omitted, t.Outdated
	j.Comments = append(j.Comments, toJSONComment(t.Root, base))
	for _, c := range t.Replies {
		j.Comments = append(j.Comments, toJSONComment(c, base))
	}
	return j
}

// conResponsablesJSON pone a cada comentario la foto de su autor y, a los de agentes, quién responde por cada uno (de:
// s.responsables, el mismo para todos los hilos de la petición).
func (s *Server) conResponsablesJSON(ctx context.Context, de func(string, *uuid.UUID) ui.Responsable, j jsonThread) jsonThread {
	for i := range j.Comments {
		c := &j.Comments[i]
		c.Photo = ui.FotoDe(ctx, c.Author, c.Agent)
		if c.Agent {
			r := de(c.Author, c.AuthorID)
			c.Resp, c.RespHref = r.Nombre, r.Href
		}
	}
	return j
}

// viewerOf es quien mira una conversación del proyecto. Con token vale su actor, como en can().
func (s *Server) viewerOf(ctx context.Context, ref ProjectRef, u *store.User, admin bool) conv.Viewer {
	if u == nil {
		return conv.Viewer{}
	}
	actor, ok := ctxActor(ctx)
	if !ok {
		actor = actorOf(u)
	}
	role, err := s.authz.HasRole(ctx, actor, authz.ProjectRes(ref.Project))
	return conv.Viewer{UserID: &u.ID, Admin: admin, Moderator: admin && u.Kind != "agent", HasRole: err == nil && role, Member: s.isMember(ctx, ref.Project, u)}
}

func (s *Server) threadJSONFor(ctx context.Context, ref ProjectRef, tx uint64, u *store.User, root uuid.UUID) any {
	v := s.viewerOf(ctx, ref, u, s.can(ctx, u, authz.ProjectSettings, ref))
	v.ApplySuggestions, v.ApplyBlocked = s.can(ctx, u, authz.ProjectLand, ref), s.suggestionBlocked(ctx, ref, u)
	out := s.threadIn(ctx, landSubject(ref, tx), v, u, root)
	if j, ok := out.(jsonThread); ok {
		s.conRelacionesJSON(ctx, ref, u, landSubject(ref, tx), []jsonThread{j})
	}
	return out
}

// threadJSONOf repinta el hilo de un comentario que ya existe, cuelgue de un cambio del tronco o de una propuesta.
func (s *Server) threadJSONOf(ctx context.Context, ref ProjectRef, c store.ConvComment, u *store.User, root uuid.UUID) any {
	n, _ := strconv.Atoi(c.SubjectKey)
	if c.SubjectKind != "proposal" {
		return s.threadJSONFor(ctx, ref, landOfComment(c), u, root)
	}
	pr, err := s.props.Get(ctx, ref.Project, n)
	if err != nil {
		return unreadThread(ctx, err)
	}
	return s.propThreadJSON(ctx, ref, pr, u, root)
}

func (s *Server) threadIn(ctx context.Context, sub conv.Subject, v conv.Viewer, u *store.User, root uuid.UUID) any {
	t, err := s.conv.LoadThread(ctx, sub, v, root)
	if err != nil {
		return unreadThread(ctx, err)
	}
	if t != nil && t.Root.Anchor != nil {
		return s.conResponsablesJSON(ctx, s.responsables(ctx, u), toJSONThread(*t, "/"+sub.Project.OrgSlug+"/"+sub.Project.Slug))
	}
	return map[string]string{"gone": root.String()}
}

// lineCursor es el `?antes=` con el que la isla pide los hilos por línea anteriores; sin él, o ilegible, los más nuevos.
func lineCursor(r *http.Request) *uuid.UUID {
	if id, err := uuid.Parse(r.URL.Query().Get("antes")); err == nil {
		return &id
	}
	return nil
}

// changeComments entrega los hilos por línea de un cambio y lo que la isla necesita para comentar.
func (s *Server) changeComments(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	v := s.viewerOf(ctx, ref, u, s.can(ctx, u, authz.ProjectSettings, ref))
	v.ApplySuggestions, v.ApplyBlocked = s.can(ctx, u, authz.ProjectLand, ref), s.suggestionBlocked(ctx, ref, u)
	threads, next, pending, err := s.conv.LinePage(ctx, landSubject(ref, tx), v, lineCursor(r))
	if errors.Is(err, conv.ErrBadCursor) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La lista cambió: recarga la página."})
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer los comentarios.", err)})
		return
	}
	out := struct {
		Threads    []jsonThread   `json:"threads"`
		CanComment bool           `json:"canComment"`
		LoggedIn   bool           `json:"loggedIn"`
		Emojis     []jsonReaction `json:"emojis"`
		// Revisión por lotes: Batch dice que este cambio la admite (las propuestas no); Pending cuenta los pendientes de quien
		// mira; CanReview es quien puede dejar «revisado» o «con reparos» al enviar (quien puede entrar cambios).
		Batch     bool `json:"batch"`
		Pending   int  `json:"pending"`
		CanReview bool `json:"canReview"`
		// OwnChange: es en parte de quien mira, así que puede dejar un reparo pero no el visto bueno.
		OwnChange bool `json:"ownChange"`
		// Next pide los hilos anteriores (`?antes=`); Conversation es la página donde se leen enteros los hilos largos.
		Next         *uuid.UUID `json:"next,omitempty"`
		Conversation string     `json:"conversation"`
	}{Threads: []jsonThread{}, CanComment: s.can(ctx, u, authz.ProjectComment, ref), LoggedIn: u != nil, Batch: true, Pending: pending,
		Next: next, Conversation: ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10)}
	out.CanReview = out.CanComment && s.can(ctx, u, authz.ProjectLand, ref)
	if out.CanReview {
		out.OwnChange = s.ownChange(ctx, ref, u, tx)
	}
	de := s.responsables(ctx, u)
	for _, t := range threads {
		out.Threads = append(out.Threads, s.conResponsablesJSON(ctx, de, toJSONThread(t, ref.Base())))
	}
	s.conRelacionesJSON(ctx, ref, u, landSubject(ref, tx), out.Threads)
	for _, e := range conv.Emojis {
		out.Emojis = append(out.Emojis, jsonReaction{Key: e.Key, Glyph: e.Glyph, Label: e.Label})
	}
	s.writeJSON(w, http.StatusOK, out)
}

// ---------- etiquetas puestas a un cambio ----------

func (s *Server) postLabel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	id, err := uuid.Parse(r.FormValue("etiqueta"))
	if err != nil {
		s.done(w, r, ref, "etiqueta", "etiquetas")
		return
	}
	sub := landSubject(ref, tx)
	if r.FormValue("accion") == "quitar" {
		_, err = s.labels.Remove(r.Context(), sub, id, convActor(u))
	} else {
		_, err = s.labels.Apply(r.Context(), sub, id, convActor(u))
	}
	if s.overLimit(w, r, err) {
		return
	}
	code := ""
	if err != nil {
		code = flashFor(err)
	}
	s.done(w, r, ref, code, "etiquetas")
}

// ---------- enlaces propios ----------

func (s *Server) postLink(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	sub := landSubject(ref, tx)
	var err error
	if id, perr := strconv.ParseInt(r.FormValue("quitar"), 10, 64); perr == nil {
		err = s.conv.RemoveLink(r.Context(), sub, convActor(u), id)
	} else {
		err = s.conv.AddLink(r.Context(), sub, convActor(u), r.FormValue("rel"), r.FormValue("destino"))
	}
	if s.overLimit(w, r, err) {
		return
	}
	code := ""
	if err != nil {
		code = flashFor(err)
	}
	s.done(w, r, ref, code, "enlaces")
}

// ---------- revisión posterior ----------

// ownChange dice si la página no debe ofrecer el visto bueno a u; quien decide de verdad es review.Add. Si no se puede saber, no
// se ofrece.
func (s *Server) ownChange(ctx context.Context, ref ProjectRef, u *store.User, tx uint64) bool {
	if u == nil {
		return false
	}
	s.landExists(ctx, ref, tx) // un @N recién entrado se indexa antes de preguntar: sin índice se ofrecería sobre lo propio
	own, err := s.reviews.OwnChange(ctx, convProject(ref), tx, convActor(*u))
	if errors.Is(err, review.ErrNoLand) { // todavía sin indexar: tampoco se puede revisar
		return false
	}
	if err != nil {
		slog.WarnContext(ctx, "no se pudo saber de quién es el cambio", "tx", tx, "error", err)
		return true
	}
	return own
}

func (s *Server) postReview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) { // un @N recién entrado se indexa aquí, como al comentarlo
		s.notFound(w, r)
		return
	}
	state := r.FormValue("estado")
	_, err := s.reviews.Add(r.Context(), convProject(ref), ref.Project.JigdProject, tx, convActor(u), state, r.FormValue("body"))
	if err != nil {
		if errors.Is(err, review.ErrNoLand) {
			s.notFound(w, r)
			return
		}
		if s.overLimit(w, r, err) {
			return
		}
		s.done(w, r, ref, flashFor(err), "revision")
		return
	}
	code := "revisado"
	if state == "concern" {
		code = "reparo"
	}
	s.done(w, r, ref, code, "revision")
}

func (s *Server) resolveReview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if err := s.reviews.Resolve(r.Context(), convProject(ref), ref.Project.JigdProject, id, convActor(u), r.FormValue("resolucion")); err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		if errors.Is(err, review.ErrNotYourConcern) { // su texto dice qué hacer: no cabe en un aviso fijo
			s.fail(w, r, http.StatusForbidden, "No se cerró el reparo", firstUpper(err.Error())+".")
			return
		}
		s.done(w, r, ref, flashFor(err), "revision")
		return
	}
	s.done(w, r, ref, "resuelto", "revision")
}

// JigNote es una nota de revisión que ya está en jig (`jig note @N`), leída tal cual de la ficha.
type JigNote struct {
	ID       string
	Kind     string
	Text     string
	By       string
	At       time.Time
	Resolved bool
}

// parseJigNotes lee `post_notes` (`id`, `kind`, `agent`, `time_unix_ms`, `text`, `closed_by`) con tolerancia: el protocolo no
// documenta su forma.
func parseJigNotes(raw []json.RawMessage) []JigNote {
	var out []JigNote
	for _, r := range raw {
		var m map[string]any
		if json.Unmarshal(r, &m) != nil {
			continue
		}
		str := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
			return ""
		}
		n := JigNote{ID: str("id", "note_id"), Kind: str("kind", "type"), Text: str("text", "note", "body"), By: str("agent", "by", "author")}
		if v, ok := m["time_unix_ms"].(float64); ok {
			n.At = time.UnixMilli(int64(v))
		}
		n.Resolved = m["closed_by"] != nil
		out = append(out, n)
	}
	return out
}

// jigNoteRefs son los ids de las notas y las revisiones que enlazan: con eso se buscan sus copias sin traerlas todas.
func jigNoteRefs(notes []JigNote) (ids []string, linked []uuid.UUID) {
	ids, linked = []string{}, []uuid.UUID{}
	for _, n := range notes {
		ids = append(ids, n.ID)
		if i := strings.LastIndex(n.Text, "#rev-"); i >= 0 {
			if id, err := uuid.Parse(n.Text[i+len("#rev-"):]); err == nil {
				linked = append(linked, id)
			}
		}
	}
	return ids, linked
}

// otherJigNotes quita las notas que son la copia de una revisión que ya se ve al lado. La de un reparo que alguien cerró en jig y
// aquí sigue abierto se enseña. Al revés no se mira: la ficha guardada puede ser anterior al cierre.
func otherJigNotes(notes []JigNote, reviews []review.Item) []JigNote {
	copies := map[string]review.Item{}
	for _, it := range reviews {
		if it.JigNoteID != "" {
			copies[it.JigNoteID] = it
		}
	}
	return slices.DeleteFunc(notes, func(n JigNote) bool {
		it, copied := copies[n.ID]
		if !copied { // al reenlazar con jig se olvidan los ids: su nota se reconoce por el enlace y por quién la firma
			i := slices.IndexFunc(reviews, func(r review.Item) bool {
				return r.Reviewer == n.By && strings.HasSuffix(n.Text, "#rev-"+r.ID.String())
			})
			if i < 0 {
				return false
			}
			it = reviews[i]
		}
		return !(n.Resolved && it.Open)
	})
}

// ---------- avisos personales ----------

// NoticesVM es el dato de la página de avisos.
type NoticesVM struct {
	Page
	Items []NoticeItem
}

// NoticeItem es un aviso listo para pintar.
type NoticeItem struct {
	Kind    string
	From    string
	Project string
	Subject string
	Href    string
	Excerpt string
	At      time.Time
	Unread  bool
}

func (s *Server) noticesPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	rows, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 100})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
		return
	}
	vm := NoticesVM{Page: Page{Title: "Avisos", User: &u, Active: "avisos", Crumbs: []Crumb{{Label: "Avisos"}}}}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	ref := s.noticeRefs(ctx, u)
	readers, me := notify.NewReader(s.q), actorOf(&u)
	for _, n := range rows {
		if !readers.Shows(ctx, me, n.Kind, &n.ProjectID, nil) {
			continue // perdió el acceso después: ni extracto ni enlace
		}
		if !n.ReadAt.Valid && n.SnoozedUntil.Valid && n.SnoozedUntil.Time.After(ui.Ahora()) {
			continue // pospuesta: vuelve a su hora y mientras tanto solo se ve en «Para mirar», sección «Pospuestos»
		}
		it := NoticeItem{Kind: n.Kind, From: n.FromName, Project: ui.FullName(n.OrgSlug, n.ProjectSlug), Excerpt: n.Excerpt, At: n.CreatedAt.Time, Unread: !n.ReadAt.Valid}
		if k, ok := s.conv.KindOf(n.SubjectKind); ok {
			it.Subject = ref(n.ProjectID, n.SubjectKind, n.SubjectKey)
			it.Href = "/" + n.OrgSlug + "/" + n.ProjectSlug + k.Path(n.SubjectKey)
			if n.CommentID != nil {
				it.Href += "#c-" + n.CommentID.String()
			}
		}
		if purgeNotice(n.Kind) {
			it.Href = "/" + n.OrgSlug + "/" + n.ProjectSlug + "/eliminaciones"
		}
		vm.Items = append(vm.Items, it)
	}
	s.render(w, r, http.StatusOK, noticesPageView(vm))
}

func (s *Server) noticesRead(w http.ResponseWriter, r *http.Request, u store.User) {
	_ = s.q.MarkNoticesRead(r.Context(), &u.ID)
	http.Redirect(w, r, "/avisos", http.StatusSeeOther)
}

// ---------- la conversación de un cambio, para la página ----------

// ChangeConv reúne lo de jighub que se pinta en la página de un cambio.
type ChangeConv struct {
	Conv        conv.Conversation
	Labels      []labels.Label // puestas a este cambio
	Available   []labels.Label // las que se pueden poner todavía
	Review      []review.Item
	ReviewGaps  []review.Gap // revisiones sin cargar (review.LoadPage)
	RevSummary  review.Summary
	JigNotes    []JigNote
	Links       []conv.Link
	Grafts      []trunks.Graft     // injertos que entraron como este @N (por ejemplo una propuesta unida)
	GraftsOut   []trunks.Graft     // injertos que salieron de este @N hacia otro tronco
	Also        []trunks.Graft     // troncos injertados que hoy lo tienen, con el @K que lo trajo (llevar.go)
	Gone        map[string]bool    // troncos a los que se injertó y ya no lo tienen
	Issues      []issues.LandIssue // issues que este cambio nombra (issues.go)
	Solic       SolicitudesVM      // solicitudes de revisión y revisores sugeridos (solicitudes.go)
	CanComment  bool
	CanWrite    bool // contribuidor: descripción, etiquetas y revisión
	OwnChange   bool // es en parte de quien mira: puede dejar un reparo, no el visto bueno
	CanDescribe bool // propuesta: quien la propuso o puede unir cambia su título y descripción
	CanSettings bool
	Emojis      []conv.Emoji
	Viewed      int // archivos que quien mira marcó como vistos (vistos.go)
	// Relaciones dice qué es del proyecto cada quien firma (relacion.go).
	Relaciones *community.Relations
	// Purge son los textos de revisión que quien mira puede eliminar, por objetivo (borrado_revisiones.go).
	Purge map[string]PurgeButton
}

// loadConv arma la conversación, etiquetas y revisión de un cambio para quien mira.
func (s *Server) loadConv(ctx context.Context, ref ProjectRef, u *store.User, c Change, req conv.PageRequest, rreq review.PageRequest) (ChangeConv, error) {
	var out ChangeConv
	tx := c.Show.Tx
	sub := landSubject(ref, tx)
	out.CanComment = s.can(ctx, u, authz.ProjectComment, ref)
	out.CanWrite = s.can(ctx, u, authz.ProjectLand, ref)
	out.CanSettings = s.can(ctx, u, authz.ProjectSettings, ref)
	out.Emojis = conv.Emojis
	// Las referencias del motivo y de las notas del agente se registran una sola vez por cambio.
	// Las de la historia subida desde git no: un `#3` de un mensaje viejo no comenta nada en el issue de hoy.
	if !c.Show.Uploaded() {
		_, _ = memo(s.cache, "refs:"+jigKey(ref.Project)+":"+strconv.FormatUint(tx, 10), forever, func() (struct{}, error) {
			return struct{}{}, s.conv.SyncSourceRefs(ctx, sub, c.Show.AgentSays.Motive+"\n\n"+c.NotesRaw)
		})
	}
	if out.CanWrite {
		out.OwnChange = s.ownChange(ctx, ref, u, tx)
	}
	v := s.viewerOf(ctx, ref, u, out.CanSettings)
	v.EditsDescription = out.CanWrite
	v.ApplySuggestions, v.ApplyBlocked = out.CanWrite, s.suggestionBlocked(ctx, ref, u)
	cv, err := s.conv.LoadPage(ctx, sub, v, req)
	if err != nil {
		return out, err
	}
	out.Conv = cv
	out.Relaciones = s.relaciones(ctx, ref, u, sub, cv)
	if cv.Lock != nil && !cv.Moderator { // hilo bloqueado: sin respuestas ni reacciones nuevas para quien no modera
		out.CanComment = false
	}
	key := strconv.FormatUint(tx, 10)
	all, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		return out, err
	}
	applied, err := s.labels.ForSubjects(ctx, convProject(ref), "land", []string{key})
	if err != nil {
		return out, err
	}
	out.Labels = applied[key]
	have := map[uuid.UUID]bool{}
	for _, l := range out.Labels {
		have[l.ID] = true
	}
	for _, l := range all {
		if !have[l.ID] {
			out.Available = append(out.Available, l)
		}
	}
	paged, err := s.reviews.LoadPage(ctx, convProject(ref), tx, rreq)
	if err != nil {
		return out, err
	}
	out.Review, out.ReviewGaps = paged.Items, paged.Gaps
	sums, err := s.reviews.Summaries(ctx, convProject(ref), []uint64{tx})
	if err != nil {
		return out, err
	}
	out.RevSummary = sums[tx]
	reviewers, err := s.reviews.Reviewers(ctx, convProject(ref), tx)
	if err != nil {
		return out, err
	}
	if out.Solic, err = s.loadSolicitudes(ctx, ref, u, c, reviewers); err != nil {
		return out, err
	}
	notes := parseJigNotes(c.Show.PostNotes)
	noteIDs, linked := jigNoteRefs(notes)
	copies, err := s.reviews.Copies(ctx, convProject(ref), tx, noteIDs, linked)
	if err != nil {
		return out, err
	}
	out.JigNotes = otherJigNotes(notes, copies)
	out.Issues, _ = s.issues.IssuesOfLand(ctx, convProject(ref), tx)
	if out.Links, err = s.conv.Links(ctx, sub); err != nil {
		return out, err
	}
	s.titleLinks(ctx, ref.Project.ID, out.Links)
	out.Grafts, out.GraftsOut = changeGrafts(c)
	out.Also, out.Gone = s.carried(ctx, ref.Project, c.Show.Tx, out.GraftsOut)
	if u != nil && out.CanComment {
		out.Viewed, _ = s.reviews.ViewedCount(ctx, convProject(ref), u.ID, tx)
	}
	return out, nil
}

// changeGrafts saca de la ficha del cambio (`show` de jig) los injertos que entraron como este @N y los que salieron de él.
func changeGrafts(c Change) (into, out []trunks.Graft) {
	return trunks.GraftsOfShow(trunks.Principal, c.Show.Tx, c.Show)
}

// mdPreview devuelve el HTML de un texto para la vista previa del editor.
func (s *Server) mdPreview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	// «texto» es como llama al suyo el formulario de una discusión nueva.
	html := s.conv.RenderMarkdown(r.Context(), convProject(ref), firstNonEmpty(r.FormValue("body"), r.FormValue("texto")))
	if html == "" {
		html = "<p class=\"mut\">Nada que mostrar todavía.</p>"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(html))
}

// ---------- tronco con etiquetas ----------

// TrunkExtra es lo que jighub añade a cada fila del tronco y al filtro de la página.
type TrunkExtra struct {
	Labels   map[uint64][]labels.Label
	Comments map[uint64]int
	Review   map[uint64]review.Summary
	Query    string   // lo que escribió la persona
	Wanted   []string // etiquetas del filtro
	Unknown  []string // etiquetas del filtro que no existen
	Problem  string   // por qué no se pudo leer la búsqueda
	Cut      uint64   // no nulo: esta página solo miró los cambios posteriores a este @N
	All      []labels.Label
	Markers  map[uint64][]ui.MarkerChip // marcadores que apuntan a cada @N (troncos.go)
	Refs     []md.Autolink              // referencias automáticas de los motivos
}

// loadTrunkFiltered lista el tronco aplicando `etiqueta:x` y `agente:y` de la búsqueda, y le añade etiquetas, comentarios y revisión.
func (s *Server) loadTrunkFiltered(ctx context.Context, ref ProjectRef, u *store.User, st Status, to uint64, agent, rawQ string, extra []int64) (TrunkPage, error) {
	q := labels.ParseQuery(rawQ)
	if q.Agent != "" {
		agent = q.Agent
	}
	var only []int64
	var unknown []string
	if len(q.Labels) > 0 {
		keys, unk, err := s.labels.Filter(ctx, convProject(ref), "land", q.Labels)
		if err != nil {
			return TrunkPage{}, err
		}
		unknown = unk
		only = []int64{}
		for _, k := range keys {
			if n, err := strconv.ParseInt(k, 10, 64); err == nil {
				only = append(only, n)
			}
		}
	}
	only = intersectTxs(only, extra)                                                         // filtros de tarea y ruta (tronco_vivo.go)
	text, only, badReview, reviewCut, err := s.trunkByReview(ctx, ref, st, to, q.Text, only) // revisión:x (tronco_revision.go)
	if err != nil {
		return TrunkPage{}, err
	}
	only, problem, cut, err := s.trunkByMotive(ctx, ref, st, to, agent, text, only) // palabras, fechas… (cambios_global.go)
	if err != nil {
		return TrunkPage{}, err
	}
	if badReview != "" {
		problem = badReview
	}
	cut = max(cut, reviewCut)
	tp, err := s.loadTrunkOnly(ctx, ref.Project, st, to, agent, only)
	if err != nil {
		return tp, err
	}
	if cut > 0 && tp.NextTo == 0 {
		tp.NextTo = cut
	} else {
		cut = 0
	}
	tp.Agent = agent
	tp.X = TrunkExtra{Query: strings.TrimSpace(rawQ), Wanted: q.Labels, Unknown: unknown, Problem: problem, Cut: cut}
	if tp.X.All, err = s.labels.Effective(ctx, convProject(ref)); err != nil {
		return tp, err
	}
	keys := make([]string, 0, len(tp.Rows))
	txs := make([]uint64, 0, len(tp.Rows))
	for _, r := range tp.Rows {
		keys = append(keys, strconv.FormatUint(r.Tx, 10))
		txs = append(txs, r.Tx)
	}
	p := convProject(ref)
	if tp.X.Labels = map[uint64][]labels.Label{}; len(keys) > 0 {
		byKey, err := s.labels.ForSubjects(ctx, p, "land", keys)
		if err != nil {
			return tp, err
		}
		for k, v := range byKey {
			n, _ := strconv.ParseUint(k, 10, 64)
			tp.X.Labels[n] = v
		}
	}
	counts, err := s.conv.Counts(ctx, p, "land", keys)
	if err != nil {
		return tp, err
	}
	tp.X.Comments = map[uint64]int{}
	for k, v := range counts {
		n, _ := strconv.ParseUint(k, 10, 64)
		tp.X.Comments[n] = v
	}
	if tp.X.Review, err = s.reviews.Summaries(ctx, p, txs); err != nil {
		return tp, err
	}
	return tp, nil
}

// HistoryVM es el dato de la página del historial de un comentario.
type HistoryVM struct {
	Page
	Revisions   []conv.Revision
	Author      string
	Description bool
	Deleted     bool // no hay versión vigente
	Hidden      bool // oculto por moderación: aquí solo llega quien modera
	Withheld    bool // quien mira no puede leer el texto anterior (conv.ReadsVersions): sin contenido
	EditedAt    time.Time
	DeletedBy   string
	DeletedAt   time.Time
	Back        string
	Where       string // dónde está la versión vigente: «el issue»
	BackLabel   string
	Purged      bool                    // lo borrado ya se eliminó: no queda texto
	CanPurge    bool                    // quien mira puede eliminar versiones
	Kept        bool                    // es de quien mira y algo no lo puede eliminar por ahora (conv.PurgeRight)
	Right       conv.PurgeRight         // qué versiones puede eliminar (Allows)
	Pending     map[string]PendingPurge // eliminaciones pedidas, por objetivo (conv.VersionTarget)
	Comment     uuid.UUID
	ReportHref  string // es de quien mira y otra persona lo tocó: reportarlo
	Ask         string // a dónde preguntar por ello (askAbout)
	Transferred bool   // llegó de otro proyecto: allí quedan las versiones de antes del traslado
	Action      string // prefijo del formulario de cada versión
}

// ---------- en vivo ----------

// pulse avisa a quien mire un cambio de que su conversación, etiquetas o revisión cambiaron. Es una señal del Bus (la misma
// capa que usan Enjambre y Para mirar); sin Bus no hace nada y las páginas siguen funcionando al recargar.
func (s *Server) pulse(ref ProjectRef, kind string, tx uint64) {
	if s.vivo.bus != nil && tx > 0 {
		s.vivo.bus.Send(live.Signal{Project: ref.Project.ID, Kind: kind, Tx: tx})
	}
}

// pulseWrite señala el cambio tocado por una escritura: la ruta trae el @N (`cambio/{tx}/...`) o el id de un comentario o de
// una revisión, de los que sale su sujeto. Solo los lands tienen página viva; las señales de otros sujetos llevan su tipo
// (`conversacion:issue`) para que Issues y Propuestas escuchen las suyas.
func (s *Server) pulseWrite(r *http.Request, ref ProjectRef) {
	if s.vivo.bus == nil || r.Method != http.MethodPost || strings.HasSuffix(r.URL.Path, "/visto") || r.Header.Get(quietHeader) != "" { // lo visto y los borradores de una revisión son personales: no avisan a nadie
		return
	}
	if n, err := strconv.ParseUint(r.PathValue("n"), 10, 64); err == nil {
		// Issues, propuestas y discusiones: la ruta dice de cuál (`/issues/3/...`).
		for seg, kind := range map[string]string{"/issues/": "issue", "/propuestas/": "proposal", "/discusiones/": "discussion"} {
			if strings.Contains(r.URL.Path, seg) {
				s.pulse(ref, "conversacion:"+kind, n)
				return
			}
		}
	}
	if tx, ok := parseTx(r); ok {
		s.pulse(ref, "conversacion", tx)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return
	}
	if c, err := s.conv.Comment(r.Context(), id); err == nil && c.ProjectID == ref.Project.ID {
		if c.PendingBy != nil { // editar o borrar un pendiente no cambia nada para los demás
			return
		}
		kind := "conversacion"
		if c.SubjectKind != "land" {
			kind += ":" + c.SubjectKind
		}
		n, _ := strconv.ParseUint(c.SubjectKey, 10, 64)
		s.pulse(ref, kind, n)
		return
	}
	if rv, err := s.q.GetReview(r.Context(), id); err == nil && rv.ProjectID == ref.Project.ID {
		s.pulse(ref, "conversacion", uint64(rv.Tx))
	}
}

// liveKinds son las señales que cambian algo visible en cualquier cambio aunque no lleven su @N: un incidente, una reversión
// (que lleva el @N de la reversión, no el del revertido), una aprobación o un reparo.
var liveKinds = map[string]bool{"incidente": true, "incidente-cerrado": true, "reversion": true, "aprobacion": true, "reparo": true}

// changeLive es el flujo SSE de la página de un cambio: avisa cuando cambia su conversación (de jighub), su estado respecto
// al verde, su reversión o sus notas de revisión (de jig). No lleva textos: la página se vuelve a pedir y decide jighub qué
// puede ver cada quien. Las señales llegan del Bus que alimenta el Watcher con los `events` de jig.
func (s *Server) changeLive(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.notFound(w, r)
		return
	}
	// La franja de estado cambia seguido (carpetas, fotos); a esta página solo le importa lo que toca a este @N.
	state := func(ctx context.Context) string {
		st, err := s.loadStatus(ctx, ref.Project)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("%d/%d/%d/%t", st.Green, st.GreenFull, st.Reverts[tx], st.Incident)
	}
	s.streamLive(w, r, ref, "conversacion", tx, state, func(sg live.Signal) bool { return sg.Tx == tx || liveKinds[sg.Kind] })
}

// liveObject es el flujo de un objeto que solo cambia con su conversación (una discusión). La ficha de un issue y la de una
// propuesta tienen el suyo (issueLive, propLive).
func (s *Server) liveObject(kind string) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
		n, err := strconv.ParseUint(r.PathValue("n"), 10, 64)
		if err != nil || n == 0 {
			s.notFound(w, r)
			return
		}
		s.streamLive(w, r, ref, "conversacion:"+kind, n, nil, nil)
	}
}

// streamLive escribe el flujo SSE de un objeto: un mensaje `{tipo, tx}` (sin nombre, como pide vivo-sse) cuando llega una señal de `kind` con su número,
// cuando cambia lo que mide state (si no es nil) o cuando accept (si no es nil) acepta una señal de otro tipo.
func (s *Server) streamLive(w http.ResponseWriter, r *http.Request, ref ProjectRef, kind string, n uint64, state func(context.Context) string, accept func(live.Signal) bool) {
	if s.vivo.bus == nil {
		http.Error(w, "la capa en vivo no está conectada", http.StatusServiceUnavailable)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "el servidor no puede transmitir eventos", http.StatusInternalServerError)
		return
	}
	release, ok := s.streamSlot(w, r)
	if !ok {
		return
	}
	defer release()
	ctx, fin := s.liveContext(r.Context())
	defer fin()
	s.touch(ref)
	ch, cancel := s.vivo.bus.Subscribe(ref.Project.ID)
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	last := ""
	if state != nil {
		last = state(ctx)
	}
	emit := func(tipo string) {
		data, _ := json.Marshal(map[string]any{"tipo": tipo, "tx": n})
		fmt.Fprintf(w, "data: %s\n\n", data) // sin nombre: la isla vivo-sse trata así los eventos durables
		fl.Flush()
	}
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	check := time.NewTicker(s.streams.ttl() + 100*time.Millisecond) // sin señales también se nota que perdió el permiso
	defer check.Stop()
	view := s.liveView(r, ref.Project)
	view.allowed() // lo que era al conectar: si deja de ser del proyecto, se corta
	for {
		select {
		case <-ctx.Done():
			s.bye(w, fl.Flush)
			return
		case <-check.C:
			if !view.allowed() {
				return
			}
		case <-beat.C:
			if !view.allowed() {
				return
			}
			fmt.Fprint(w, ": latido\n\n")
			fl.Flush()
		case sg := <-ch:
			if !view.allowed() {
				return
			}
			switch {
			case sg.Kind == kind:
				if sg.Tx == n {
					emit("conversacion")
				}
			case sg.Kind == "estado" && state != nil:
				if cur := state(ctx); cur != last {
					last = cur
					emit("estado")
				}
			case accept != nil && accept(sg):
				emit(sg.Kind)
			}
		}
	}
}
