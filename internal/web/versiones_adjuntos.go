package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/espacio"
	"jighub/internal/nombres"
	"jighub/internal/obs"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	flashTexts["adjunto-subido"] = [2]string{"ok", "Adjunto guardado."}
	flashTexts["adjunto-borrado"] = [2]string{"ok", "Adjunto borrado."}
}

// uploadBodyKey guarda en el contexto el cuerpo de la subida con su tope propio: `writer` lo envuelve con el de 256 KiB, que nunca se
// llega a leer porque el handler multipart lee de este.
type uploadBodyKey struct{}

// uploadWriter es writer para subidas de archivos: mismo permiso y mismas reglas, pero el cuerpo admite hasta max bytes y se lee
// por streaming (multipart), nunca entero en memoria. La petición que ve writer no lleva cuerpo, para que nada (ni el `volver` de
// un permiso denegado) lo lea con ParseMultipartForm, que deja temporales en disco.
func (s *Server) uploadWriter(act authz.Action, max int64, h writeFn) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	inner := s.writer(act, h)
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
		body := http.MaxBytesReader(w, r.Body, max)
		r = r.WithContext(context.WithValue(r.Context(), uploadBodyKey{}, io.Reader(body)))
		r.Body = http.NoBody
		inner(w, r, ref, up)
	}
}

// attachmentBodyLimit es el tope del cuerpo de una subida de adjuntos: la suma que admite una versión más los campos del formulario y
// las cabeceras de cada parte. La capa `guard` lo usa para `.../versiones/{tag}/adjuntos`; el tope por archivo lo pone el servicio.
const attachmentBodyLimit = releases.MaxAttachmentsPerRelease + 4<<20

// isAttachmentUpload dice si la ruta es la de subir adjuntos a una versión.
func isAttachmentUpload(path string) bool {
	return strings.Contains(path, "/versiones/") && strings.HasSuffix(path, "/adjuntos")
}

// Del formulario de adjuntos solo interesan los archivos: lo demás (preámbulo, cabeceras y otros campos) cabe en poco.
const (
	attachExtraParts = 8
	attachExtraBytes = 16 << 10
	multipartBuffer  = 4 << 10 // lo que multipart lee por delante con cada archivo
)

var errFormExtra = errors.New("el formulario trae demasiado además de los archivos")

// extraBudget cuenta lo que se lee fuera del contenido de un archivo y corta al pasar de left.
type extraBudget struct {
	r      io.Reader
	left   int64
	inFile bool
}

func (b *extraBudget) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if !b.inFile {
		if b.left -= int64(n); b.left < 0 {
			return 0, errFormExtra
		}
	}
	return n, err
}

func (s *Server) registerAdjuntos(p *http.ServeMux) {
	const v = "/{org}/{proj}/versiones/{tag}/adjuntos"
	p.HandleFunc("POST "+v, s.project(s.uploadWriter(authz.ProjectLand, attachmentBodyLimit, s.relAttach)))
	p.HandleFunc("POST "+v+"/{id}/borrar", s.project(s.writer(authz.ProjectLand, s.relAttachDelete)))
}

func (s *Server) relAttach(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	body, _ := ctx.Value(uploadBodyKey{}).(io.Reader)
	mt, params, perr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if body == nil || perr != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.relRender(w, r, ref, &u, "El formulario debe enviar un archivo.", http.StatusBadRequest)
		return
	}
	body = paced(w, body) // como las demás subidas: ritmo mínimo y plazo que se renueva
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadReadTime + writeBudget))
	var org uuid.UUID // el tope por organización es entre clientes: en la instalación de una empresa no se aplica
	if s.cfg.Mode == config.ModeCloud {
		org = ref.Org.ID
	}
	free, ok := s.attaching.take(u.ID, org, clientIP(r))
	if !ok {
		_, _ = io.Copy(io.Discard, body)
		r = r.WithContext(context.WithoutCancel(ctx))
		busy := fmt.Sprintf("Hay otras subidas de adjuntos en marcha: a la vez se admiten %d por cuenta, %d por dirección u organización y %d en toda la instalación. "+
			"Espera a que termine alguna y vuelve a intentarlo.", maxAttachUploads, maxAttachShared, maxAttachAll)
		rateReply(w, r, attachRetry, busy)
		s.relRender(w, r, ref, &u, busy, http.StatusTooManyRequests)
		return
	}
	defer free()
	extra := &extraBudget{r: body, left: attachExtraBytes}
	mr := multipart.NewReader(extra, params["boundary"])
	saved, others := 0, 0
	var sent int64 // lo ya leído, para apartar solo lo que puede quedar
	var failure error
	var current string // el archivo que se estaba guardando: el aviso lo nombra
	for {
		part, err := mr.NextPart()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				failure = err
			}
			break
		}
		if part.FormName() != "archivo" || part.FileName() == "" {
			if others++; others > attachExtraParts {
				failure = errFormExtra
				break
			}
			if _, err := io.Copy(io.Discard, part); err != nil {
				failure = err
				break
			}
			continue
		}
		extra.inFile, extra.left = true, extra.left+multipartBuffer
		current = part.FileName()
		var att releases.Attachment
		checked := atEOF{part, func() error { return s.attachRecheck(r, ref) }}
		att, err = s.rels.AddAttachment(ctx, ref.Project, rel, trunkActor(u), part.FileName(), releases.WithSize(checked, r.ContentLength-sent))
		extra.inFile = false
		sent += att.Size
		if err != nil {
			failure = err
			break
		}
		saved++
		current = ""
	}
	free() // el sitio se suelta al acabar de leer: contestar puede tener que esperar a quien se calló
	// Lo que quedara por llegar conserva su plazo de lectura (sin él, net/http espera sin fin antes de contestar), y ese plazo,
	// al vencer, cancela la petición: la respuesta no depende de ella.
	ctx = context.WithoutCancel(ctx)
	r = r.WithContext(ctx)
	if failure == nil && saved == 0 {
		s.relRender(w, r, ref, &u, "Elige al menos un archivo para subir.", http.StatusUnprocessableEntity)
		return
	}
	if failure != nil {
		_, _ = io.Copy(io.Discard, body) // que el navegador reciba la respuesta y no un corte de conexión
		status, msg := http.StatusUnprocessableEntity, failure.Error()
		var tooBig *http.MaxBytesError
		var full *quota.Exceeded
		var refused *attachRefused
		switch {
		case errors.As(failure, &refused):
			// Sin la página de la versión: quien perdió el permiso puede haber perdido también la vista.
			msg = attachNamed(current, refused.msg)
			if saved > 0 {
				msg += " Los " + strconv.Itoa(saved) + " anteriores sí quedaron guardados."
			}
			s.fail(w, r, refused.status, "No se guardó el adjunto", msg)
			return
		case releases.IsForbidden(failure):
			status = http.StatusForbidden
		case releases.IsUserError(failure):
		case errors.Is(failure, errFormExtra):
			status, msg = http.StatusRequestEntityTooLarge, "El formulario trae demasiadas cosas además de los archivos. Envía solo los archivos."
		case errors.Is(failure, authz.ErrDiskFull):
			status = http.StatusServiceUnavailable
		case errors.Is(failure, espacio.ErrUnmeasured):
			s.logErr(r, failure)
			status, msg = http.StatusServiceUnavailable, "No se pudo comprobar el espacio porque jig no responde. Inténtalo de nuevo en un momento."
		case attachTooSlow(failure):
			status, msg = http.StatusRequestTimeout, "La subida llegaba demasiado despacio y se cortó. Prueba con una conexión mejor o sube los archivos de uno en uno."
		case errors.As(failure, &full):
			status = http.StatusPaymentRequired
			accounts.QuotaRejected(ctx, s.q, accounts.AsQuotaError(full), audit.Event{ResourceKind: "project", ResourceID: ref.Org.Slug + "/" + ref.Project.Slug, IP: clientIP(r)}.By(authz.ActorOf(u)))
			if why := s.space.Explain(ctx, ref.Org.ID, u.ID, int64(full.Add)<<20); why != "" {
				msg = why
			}
		case errors.As(failure, &tooBig):
			obs.CountBodyTooLarge()
			status, msg = http.StatusRequestEntityTooLarge, "La subida pasa el tope de "+vbase.HumanSize(tooBig.Limit)+". Sube menos archivos cada vez."
		default:
			s.logErr(r, failure)
			status, msg = http.StatusInternalServerError, "La subida se cortó antes de terminar. Inténtalo de nuevo."
		}
		msg = attachNamed(current, msg)
		if saved > 0 {
			msg += " Los " + strconv.Itoa(saved) + " anteriores sí quedaron guardados."
		}
		s.relRender(w, r, ref, &u, msg, status)
		return
	}
	s.setFlash(w, "adjunto-subido")
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

// attachTooSlow dice si lo que falló fue el envío. Un jig que no contesta a tiempo también es un plazo vencido, y no es eso.
// attachNamed dice qué archivo se quedó sin guardar, si el motivo no lo nombra ya. También cuando lo rechazado es el nombre:
// entonces sin carpetas ni caracteres que no se ven, y acortado.
func attachNamed(name, msg string) string {
	clean, err := releases.CleanAttachmentName(name)
	if err != nil {
		clean = path.Base(strings.ReplaceAll(strings.ToValidUTF8(name, ""), `\`, "/"))
		clean = strings.TrimSpace(strings.Map(func(r rune) rune {
			if nombres.Hidden(string(r)) {
				return -1
			}
			return r
		}, clean))
		if r := []rune(clean); len(r) > 80 {
			clean = string(r[:80]) + "…"
		}
	}
	if clean == "" || clean == "." || clean == "/" || clean == ".." || strings.Contains(msg, "«"+clean+"»") {
		return msg
	}
	return "No se guardó «" + clean + "». " + msg
}

func attachTooSlow(err error) bool {
	return !errors.Is(err, espacio.ErrUnmeasured) && (errors.Is(err, errUploadSlow) || errors.Is(err, os.ErrDeadlineExceeded))
}

// attachRefused es que, al terminar de llegar un archivo, quien lo subía ya no podía guardarlo.
type attachRefused struct {
	status int
	msg    string
}

func (e *attachRefused) Error() string { return e.msg }

// attachRecheck repite, con datos recién leídos, lo que se comprobó antes de recibir: una subida puede durar minutos (como
// uploadRecheck en la subida de código).
func (s *Server) attachRecheck(r *http.Request, ref vbase.ProjectRef) error {
	ctx := r.Context()
	u, ok := s.currentUser(r)
	if !ok {
		return &attachRefused{http.StatusUnauthorized, "Tu sesión se cerró mientras subías. Entra de nuevo y vuelve a subirlo."}
	}
	p, err := s.q.GetProjectByID(ctx, ref.Project.ID)
	switch {
	case err != nil || !s.canView(ctx, p, &u):
		return &attachRefused{http.StatusNotFound, "El proyecto ya no está a tu alcance."}
	case p.ArchivedAt.Valid:
		return &attachRefused{http.StatusForbidden, "El proyecto se archivó mientras subías y es de solo lectura."}
	}
	ref.Project = p
	if !s.can(ctx, &u, authz.ProjectLand, ref) {
		return &attachRefused{http.StatusForbidden, "Ya no tienes permiso para guardar adjuntos aquí."}
	}
	return nil
}

// atEOF llama a check cuando el archivo ha llegado entero, antes de que quien lo lee lo dé por bueno.
type atEOF struct {
	r     io.Reader
	check func() error
}

func (a atEOF) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if errors.Is(err, io.EOF) {
		if cerr := a.check(); cerr != nil {
			return n, cerr
		}
	}
	return n, err
}

func (s *Server) relAttachDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	id, perr := uuid.Parse(r.PathValue("id"))
	if err != nil || perr != nil {
		s.notFound(w, r)
		return
	}
	if err := s.rels.DeleteAttachment(ctx, ref.Project, trunkActor(u), rel, id); err != nil {
		if errors.Is(err, releases.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		if releases.IsForbidden(err) {
			s.relRender(w, r, ref, &u, err.Error(), http.StatusForbidden)
			return
		}
		s.logErr(r, err)
		s.relRender(w, r, ref, &u, ownFault(ctx, "No se pudo borrar el adjunto. Es un fallo nuestro; inténtalo otra vez.", err), http.StatusInternalServerError)
		return
	}
	s.setFlash(w, "adjunto-borrado")
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

// countsAsDownload dice si la petición baja el archivo entero (no una parte, ni una consulta HEAD).
func countsAsDownload(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("HX-Request") != "" { // a htmx no se le entrega: la baja es la navegación que sigue
		return false
	}
	rg := r.Header.Get("Range")
	return rg == "" || strings.HasPrefix(rg, "bytes=0-")
}

// attachmentDownload sirve un adjunto (o su `.sha256`) como binario descargable.
func (s *Server) attachmentDownload(w http.ResponseWriter, r *http.Request, p store.Project, rel releases.Release, name string, sumOnly bool) {
	f, a, err := s.rels.OpenAttachment(r.Context(), rel, name)
	if err != nil {
		if errors.Is(err, releases.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		status, why := http.StatusServiceUnavailable, "Vuelve a intentarlo en un momento."
		if releases.IsUserError(err) {
			status, why = http.StatusConflict, err.Error()
		}
		s.fail(w, r, status, "Ese adjunto no está disponible", why)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	relCache(h, p, rel.Draft)
	if sumOnly {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name + ".sha256"}))
		_, _ = w.Write([]byte(a.SHA256 + "  " + a.Name + "\n"))
		return
	}
	h.Set("Content-Type", a.Mime)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	h.Set("ETag", `"`+a.SHA256+`"`)
	h.Set("X-Checksum-SHA256", a.SHA256)
	if countsAsDownload(r) && r.Header.Get("If-None-Match") != h.Get("ETag") {
		s.rels.CountDownload(r.Context(), rel.ID, a.Name)
	}
	http.ServeContent(w, r, a.Name, a.UploadedAt, f)
}

const (
	maxAttachUploads = 2                // subidas de adjuntos a la vez por cuenta
	maxAttachAll     = 8                // y entre todas las cuentas
	attachRetry      = 10 * time.Second // Retry-After del 429
)

// maxAttachShared es cuántas a la vez admiten una dirección (IPv6, por /64) y, en la nube, una organización.
var maxAttachShared = 4

// attachSlots cuenta las subidas de adjuntos en marcha en este proceso: en total y por cuenta, dirección y organización. Los
// últimos sitios son para las cuentas que no tienen ninguna.
type attachSlots struct {
	mu  sync.Mutex
	N   map[string]int `json:"-"`
	All int            `json:"-"`
}

// take aparta un sitio; free lo devuelve y da igual llamarlo dos veces. org vacío: sin tope por organización.
func (s *attachSlots) take(user, org uuid.UUID, ip string) (free func(), ok bool) {
	account, origin, owner := "cuenta "+user.String(), "dirección "+tope.OriginKey(ip), "organización "+org.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := []string{account, origin}
	if org != uuid.Nil {
		keys = append(keys, owner)
	}
	if s.N[account] >= maxAttachUploads || s.N[origin] >= maxAttachShared || s.N[owner] >= maxAttachShared ||
		s.All >= maxAttachAll || (s.N[account] > 0 && s.All >= maxAttachAll*3/4) {
		return nil, false
	}
	if s.N == nil {
		s.N = map[string]int{}
	}
	for _, k := range keys {
		s.N[k]++
	}
	s.All++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.All--
		for _, k := range keys {
			if s.N[k]--; s.N[k] <= 0 {
				delete(s.N, k)
			}
		}
	}), true
}
