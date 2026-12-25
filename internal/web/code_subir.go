package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/filtro"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Subir archivos y carpetas desde el navegador (docs/CODIGO.md, «Subir desde el navegador»).
//
// Es el mismo camino que el editor: con `project.land` un solo `land {base, files}` (jigd.Client.Land, que decide qué viaja dentro
// de la petición y qué por `blob_put`); sin él, con `project.propose`, una propuesta. Antes de subir se pide una revisión (rutas y
// tamaños, sin contenido) que dice qué reemplaza, qué parece un secreto y qué no se puede subir. La subida vuelve a comprobarlo
// todo y no se fía de lo que dijo el navegador. El contenido pasa por una carpeta temporal que se borra al responder.

const (
	uploadSaveMax    = 20  // subidas por persona en la ventana
	uploadReviewMax  = 200 // revisiones por persona en la ventana
	uploadSlots      = 4   // subidas grandes a la vez en todo el servidor: acota el disco temporal
	uploadSmallSlots = 8   // y pequeñas, en su propio turno: unas lentas y grandes no dejan fuera a las demás
	uploadSmall      = 8 << 20
	proposalOverhead = 2 << 20 // cabeceras, rutas y motivo de un envío multipart
	reviewSlots      = 4       // revisiones a la vez: acota la memoria de las listas
	uploadBodyMax    = 100 << 20
	uploadReviewBody = 8 << 20
	uploadFieldMax   = 128 << 10
	uploadListed     = 200 // rutas que se nombran en una respuesta
	uploadGateEvery  = 4 << 20
	uploadReadTime   = 15 * time.Minute
	uploadMinRate    = 64 << 10 // bytes por segundo: por debajo, la subida se corta y su hueco queda libre
	uploadSweepEvery = 15 * time.Minute
)

// uploadBigFix es qué hacer con un archivo que pasa del máximo. web/src/islands/subir.js dice lo mismo antes de enviar.
const uploadBigFix = "Quítalo: si es algo que se descarga, va mejor como adjunto de una versión."

// subidaEstado son los límites de las subidas.
type subidaEstado struct {
	once   sync.Once
	save   *limiter
	review *limiter
	mu     sync.Mutex
	busy   map[string]bool // una subida a la vez por persona; el valor dice si es grande
	seeing map[string]bool // y una revisión
}

func (e *subidaEstado) init() {
	e.once.Do(func() {
		e.save = newLimiter(uploadSaveMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.review = newLimiter(uploadReviewMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.busy, e.seeing = map[string]bool{}, map[string]bool{}
	})
}

// take aparta en set un hueco para who entre los de su turno (grande o pequeño); false si ya tiene uno o no quedan.
func (e *subidaEstado) take(set map[string]bool, who string, big bool, slots int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, has := set[who]; has {
		return false
	}
	n := 0
	for _, b := range set {
		if b == big {
			n++
		}
	}
	if n >= slots {
		return false
	}
	set[who] = big
	return true
}

func (e *subidaEstado) free(set map[string]bool, who string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(set, who)
}

// pacedReader corta un cuerpo que llega demasiado despacio: tras uploadGrace exige uploadMinRate de media, no espera más de
// uploadStall sin datos y nunca pasa de uploadReadTime. Así una conexión lenta no se queda con un hueco.
type pacedReader struct {
	r        io.Reader
	start    time.Time
	N        int64 `json:"-"`
	now      func() time.Time
	deadline func(time.Time) error // http.ResponseController.SetReadDeadline
	done     bool                  // ya llegó el final: el plazo de la conexión no se vuelve a tocar
}

// Variables para que las pruebas no esperen medio minuto.
var (
	uploadGrace = 30 * time.Second // antes de exigir ritmo
	uploadStall = 30 * time.Second // lo más que se espera sin recibir nada
)

var errUploadSlow = errors.New("la subida llega demasiado despacio")

// limit es hasta cuándo puede seguir llegando lo que falta.
func (p *pacedReader) limit() time.Time {
	due := p.start.Add(min(uploadGrace+time.Duration(p.N/uploadMinRate)*time.Second, uploadReadTime))
	if stall := p.now().Add(uploadStall); stall.Before(due) {
		return stall
	}
	return due
}

func (p *pacedReader) Read(b []byte) (int, error) {
	if p.done {
		return 0, io.EOF
	}
	if !p.now().Before(p.start.Add(min(uploadGrace+time.Duration(p.N/uploadMinRate)*time.Second, uploadReadTime))) {
		return 0, errUploadSlow
	}
	if p.deadline != nil {
		_ = p.deadline(p.limit())
	}
	n, err := p.r.Read(b)
	p.N += int64(n)
	p.done = errors.Is(err, io.EOF)
	return n, err
}

func paced(w http.ResponseWriter, r io.Reader) io.Reader {
	return &pacedReader{r: r, start: time.Now(), now: time.Now, deadline: http.NewResponseController(w).SetReadDeadline}
}

func init() {
	flashTexts["subida-entro"] = [2]string{"ok", "Los archivos entraron al tronco en un solo cambio."}
	vbase.AuditLabels["code.upload"] = "Subió archivos desde la web"
}

// ---------- rutas ----------

func (s *Server) registerSubida(p *http.ServeMux) {
	const b = "/{org}/{proj}/subir"
	s.subida.init()
	root := s.uploadRoot()
	sweepUploads(root)
	go func() { // lo que deje un proceso cortado a mitad no espera al siguiente arranque
		for range time.Tick(uploadSweepEvery) {
			sweepUploads(root)
		}
	}()
	p.HandleFunc("GET "+b+"/{path...}", s.project(s.openingProject(s.growing(s.uploadOpen))))
	p.HandleFunc("POST "+b, s.project(s.openingProject(s.uploadWriter(authz.ProjectPropose, uploadBodyMax, s.uploadPost))))
	p.HandleFunc("POST "+b+"/revisar", s.project(s.openingProject(s.uploadWriter(authz.ProjectPropose, uploadReviewBody, s.uploadReview))))
}

// uploadRoot es donde se guarda el contenido mientras dura una subida. No es /tmp: en la instalación es memoria.
func (s *Server) uploadRoot() string {
	base := s.cfg.DataDir
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "subidas")
}

// sweepUploads borra lo que dejó una subida cortada por un apagón.
func sweepUploads(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > time.Hour {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// ---------- topes ----------

// uploadLimits sale de lo que anuncia jigd; una propuesta, que guarda el contenido en la base de datos, tiene además los suyos.
func (s *Server) uploadLimits(ctx context.Context, direct bool) (vcodigo.UploadLimits, error) {
	l, err := s.jd.LandLimits(ctx)
	if err != nil {
		return vcodigo.UploadLimits{}, err
	}
	out := vcodigo.UploadLimits{Files: l.MaxFiles, Bytes: l.MaxBytes, FileBytes: l.MaxFileBytes}
	if mb := s.cfg.LandMaxMB; mb > 0 { // jigd no lo anuncia: si la instalación admite menos, manda ella
		out.Bytes = min(out.Bytes, mb<<20)
	}
	if !direct {
		lim := proposals.CurrentLimits()
		out = vcodigo.UploadLimits{Files: min(out.Files, lim.Files), Bytes: min(out.Bytes, int64(lim.Total)), FileBytes: min(out.FileBytes, int64(lim.FileBytes))}
	}
	return out, nil
}

// proposalTooBig dice si el cuerpo de quien solo propone no puede ser una propuesta: pasa de lo que admite, con margen
// para las rutas y el motivo que viajan con los archivos, o no dice cuánto mide.
func proposalTooBig(direct bool, length int64) bool {
	return !direct && (length < 0 || length > int64(proposals.CurrentLimits().Total)+proposalOverhead)
}

// ---------- la página ----------

// uploadDir limpia la carpeta de destino que llega en la dirección o en el formulario.
func uploadDir(raw string) (string, error) {
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return "", nil
	}
	p, err := checkUploadPath(raw)
	if err != nil {
		return "", err
	}
	if uploadSkipped(p+"/x") != "" {
		return "", errors.New("Esa carpeta no se sube desde el navegador.")
	}
	return p, nil
}

func (s *Server) uploadPage(ctx context.Context, ref vbase.ProjectRef, u *store.User, dir string) (vcodigo.UploadVM, error) {
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Subir archivos")
	if err != nil {
		return vcodigo.UploadVM{}, err
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		return vcodigo.UploadVM{}, err
	}
	l := vbase.CodeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	vm := vcodigo.UploadVM{Page: pg, Action: ref.Base() + "/subir", ReviewURL: ref.Base() + "/subir/revisar", BackHref: l.Tree(dir), Dir: dir,
		Direct: s.canDirect(ctx, u, ref), Base: tip}
	if dir != "" {
		vm.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, append(s.pathCrumbs(l, dir, true), vbase.Crumb{Label: "Subir archivos"})...)
	} else {
		vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: "Subir archivos"})
	}
	root, err := s.jd.Tree(ctx, ref.Project.JigdProject, tip, "")
	if err != nil && !jigd.IsNotFound(err) {
		return vm, err
	}
	vm.Empty = len(root.Entries) == 0
	vm.Limits, err = s.uploadLimits(ctx, vm.Direct)
	return vm, err
}

func (s *Server) uploadOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	dir, err := uploadDir(r.PathValue("path"))
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Esa carpeta no es válida", err.Error())
		return
	}
	vm, err := s.uploadPage(r.Context(), ref, u, dir)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.UploadPageView(vm))
}

// ---------- revisar antes de subir ----------

type uploadReviewRequest struct {
	Files []struct {
		Path string `json:"p"`
		Size int64  `json:"s"`
	} `json:"files"`
}

// uploadReviewItem es lo que se dice de una ruta antes de subirla. Las que son nuevas y sin avisos no se mandan.
type uploadReviewItem struct {
	Path    string `json:"p"`
	Replace bool   `json:"replace,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
	Why     string `json:"why,omitempty"` // no se puede subir
}

type uploadReviewReply struct {
	Base  uint64             `json:"base"`
	Items []uploadReviewItem `json:"items"`
	Zones []string           `json:"zones,omitempty"`
	// ZoneUnsure avisa de que de alguna ruta no se pudo saber si está en una zona: se trata como si lo estuviera.
	ZoneUnsure string `json:"zoneUnsure,omitempty"`
	Full       string `json:"full,omitempty"` // no queda espacio para esto
}

func (s *Server) uploadReview(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	fail := func(status int, msg string) { s.writeJSON(w, status, map[string]string{"error": msg}) }
	if !s.subida.review.allow(u.ID.String()) {
		fail(http.StatusTooManyRequests, overRate(w, r, s.subida.review, u.ID.String(), "revisiones de una subida")+" Tu selección sigue aquí.")
		return
	}
	who := u.ID.String()
	if !s.subida.take(s.subida.seeing, who, false, reviewSlots) {
		w.Header().Set("Retry-After", "5")
		fail(http.StatusServiceUnavailable, "El servidor está revisando otra lista. Espera unos segundos: tu selección sigue aquí.")
		return
	}
	defer s.subida.free(s.subida.seeing, who)
	body, _ := ctx.Value(uploadBodyKey{}).(io.Reader)
	var req uploadReviewRequest
	if body == nil {
		fail(http.StatusBadRequest, "No se pudo leer la lista de archivos.")
		return
	}
	// Primero llega entera, con ritmo y plazo; después se aparta su memoria.
	got, err := tope.Receive(ctx, w, r.ContentLength, body)
	if err != nil {
		var busy *tope.MemoryError
		if errors.As(err, &busy) {
			busy.SetHeader(w.Header())
			fail(busy.Status(), busy.UserMessage())
			return
		}
		fail(http.StatusBadRequest, "No se pudo leer la lista de archivos.")
		return
	}
	defer got.Close()
	_, free, err := tope.Heavy.Reserve(ctx, uploadMemory(got.Size))
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			mem.SetHeader(w.Header())
			fail(mem.Status(), mem.UserMessage())
		}
		return
	}
	defer free()
	if json.NewDecoder(got).Decode(&req) != nil {
		fail(http.StatusBadRequest, "No se pudo leer la lista de archivos.")
		return
	}
	// La lista pudo tardar en llegar: antes de contar qué hay en el tronco se vuelve a mirar quién es y qué puede.
	ref, u, _, gone := s.uploadRecheck(ctx, r, ref, false)
	if gone != nil {
		fail(gone.Status, gone.Msg)
		return
	}
	direct := s.canDirect(ctx, &u, ref)
	limits, err := s.uploadLimits(ctx, direct)
	if err != nil {
		s.logErr(r, err)
		fail(http.StatusServiceUnavailable, jigd.Plain(err))
		return
	}
	if len(req.Files) > limits.Files {
		fail(http.StatusRequestEntityTooLarge, fmt.Sprintf("Son %d archivos y caben %d en una subida. Sube una subcarpeta cada vez.", len(req.Files), limits.Files))
		return
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		s.logErr(r, err)
		fail(http.StatusServiceUnavailable, jigd.Plain(err))
		return
	}
	paths := make([]string, len(req.Files))
	var total int64
	for i, f := range req.Files {
		paths[i] = norm.NFC.String(f.Path) // como las guarda jig
		total += max(f.Size, 0)
	}
	if why := uploadPathsLimit(paths); why != "" {
		fail(http.StatusRequestEntityTooLarge, why)
		return
	}
	why := map[string]string{}
	for _, p := range uploadClashes(paths) {
		why[p.Path] = p.Why
	}
	tree := escritura.NewTree(s.jd, ref.Project.JigdProject, tip)
	rule := reglaclaves.For(r.Context(), s.jd, ref.Project.JigdProject)
	reply := uploadReviewReply{Base: tip, Items: []uploadReviewItem{}}
	var zonePaths []string
	for i, f := range req.Files {
		p := paths[i]
		it := uploadReviewItem{Path: f.Path, Why: why[p]} // la página reconoce cada archivo por la ruta que mandó
		if it.Why == "" && rule.Blocks(p) {
			it.Why = rule.Why(p)
		}
		if it.Why == "" {
			t, err := tree.Target(ctx, p)
			if err != nil {
				s.logErr(r, err)
				fail(http.StatusServiceUnavailable, jigd.Plain(err))
				return
			}
			it.Replace, it.Why, it.Secret = t.Replaces, t.Why, rule.AsksName(p)
			if f.Size > limits.FileBytes {
				it.Why = fmt.Sprintf("Pesa %s y el máximo por archivo es %s. %s", vbase.HumanSize(f.Size), vbase.HumanSize(limits.FileBytes), uploadBigFix)
			}
			if direct && it.Why == "" {
				zonePaths = append(zonePaths, p)
			}
		}
		if it.Replace || it.Secret || it.Why != "" {
			reply.Items = append(reply.Items, it)
		}
	}
	zones := s.askZones(ctx, ref.Project, zonePaths, zoneAskTime)
	if n := zones.Union(); n != nil {
		reply.Zones = n.Zones
	}
	reply.ZoneUnsure = zones.Unsure("lo que vas a subir")
	if err := s.uploadRoom(ctx, ref, u, direct, total); err != nil {
		_, reply.Full = s.uploadSpaceMessage(ctx, r, ref, u, direct, total, err)
	}
	s.writeJSON(w, http.StatusOK, reply)
}

// uploadRoom pregunta si caben bytes en el espacio de quien los paga: con escritura directa, el dueño del proyecto; en una
// propuesta, quien sube (proposals.CheckRoom). Lo que propone alguien de fuera no gasta ni enseña el espacio del proyecto.
func (s *Server) uploadRoom(ctx context.Context, ref vbase.ProjectRef, u store.User, direct bool, bytes int64) error {
	if direct {
		return s.space.CheckRoom(ctx, ref.Org.ID, bytes)
	}
	return s.props.CheckRoom(ctx, ref.Project, u, bytes)
}

// uploadSpaceMessage dice cuánto ocupa lo que se sube y cuánto queda, con el estado de la respuesta.
func (s *Server) uploadSpaceMessage(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u store.User, direct bool, size int64, err error) (int, string) {
	var full *quota.Exceeded
	if !errors.As(err, &full) {
		s.logErr(r, err)
		return http.StatusServiceUnavailable, "No se pudo comprobar el espacio. Inténtalo de nuevo en un momento."
	}
	if full.Installation { // la llena es la instalación: ni cifras del dueño ni nada que pueda liberar en su cuenta
		return http.StatusServiceUnavailable, "No se subió nada: " + full.Error() + "."
	}
	used, limit := int64(full.Used)<<20, int64(full.Limit)<<20
	msg := fmt.Sprintf("No cabe: lo que subes ocupa %s y quedan %s libres de %s.", vbase.HumanSize(max(size, 1)), quota.Size(max(limit-used, 0)), quota.Size(limit))
	if !direct {
		return http.StatusPaymentRequired, msg + " Una propuesta cuenta en tu espacio, no en el del proyecto: haz sitio en Ajustes → Espacio."
	}
	accounts.QuotaRejected(ctx, s.q, accounts.AsQuotaError(full), audit.Event{ResourceKind: "project", ResourceID: ref.Org.Slug + "/" + ref.Project.Slug, IP: clientIP(r)}.By(authz.ActorOf(u)))
	if why := s.space.Explain(ctx, ref.Org.ID, u.ID, int64(full.Add)<<20); why != "" {
		msg += " " + why
	}
	return http.StatusPaymentRequired, msg
}

// ---------- subir ----------

// uploadFail es por qué no se subió nada. Se le dice igual a la isla (JSON) y a la página.
type uploadFail struct {
	Status      int                     `json:"-"`
	Retry       time.Duration           `json:"-"` // un tope por tiempo: cuánto falta (429 con Retry-After)
	Msg         string                  `json:"error"`
	Problems    []vcodigo.UploadProblem `json:"problems,omitempty"`
	NeedReplace []string                `json:"replace,omitempty"`
	NeedSecret  []string                `json:"secret,omitempty"`
}

func uploadError(status int, format string, a ...any) *uploadFail {
	return &uploadFail{Status: status, Msg: fmt.Sprintf(format, a...)}
}

type uploadFile struct {
	Path    string
	Content *jigd.Spooled
	Secret  bool
	Line    int    // línea donde está la clave que se vio en el contenido; 0 si no se vio ninguna
	Kind    string // qué parece esa clave o, sin línea, por qué no se pudo revisar
}

type uploadForm struct {
	Dir     string
	Motive  string
	Notes   string
	Base    uint64
	Replace map[string]bool // rutas cuyo reemplazo se confirmó
	Secrets map[string]bool // posibles secretos que se confirmó subir
	Files   []uploadFile
	Rule    reglaclaves.Rule // la del proyecto, preguntada antes de leer
}

func (f uploadForm) total() (n int64) {
	for _, x := range f.Files {
		n += x.Content.Size
	}
	return n
}

// readUpload lee el formulario por partes. El contenido va a archivos de dir; nunca entero en memoria. Ante un fallo sigue
// leyendo los campos (sin guardar más archivos) para devolver el motivo ya escrito. Sin JavaScript no hay campo `ruta`: cada
// archivo va a la carpeta `carpeta` con su nombre.
func readUpload(body io.Reader, boundary, dir string, limits vcodigo.UploadLimits, gate func(int64) error, rule reglaclaves.Rule) (uploadForm, *uploadFail) {
	f := uploadForm{Rule: rule, Replace: map[string]bool{}, Secrets: map[string]bool{}}
	var fail *uploadFail
	var oversize []vcodigo.UploadProblem
	var total int64
	fields, ruta, kept := 0, "", 0
	broken := func(err error) *uploadFail {
		var big *http.MaxBytesError
		if errors.Is(err, errUploadSlow) || errors.Is(err, os.ErrDeadlineExceeded) {
			return uploadError(http.StatusRequestTimeout, "La subida llegaba demasiado despacio y se cortó. No se subió nada: inténtalo con una conexión mejor o con menos archivos.")
		}
		if errors.As(err, &big) {
			obs.CountBodyTooLarge()
			return uploadError(http.StatusRequestEntityTooLarge, "La subida pasa de %s. No se subió nada: quita archivos y prueba otra vez.", vbase.HumanSize(limits.Bytes))
		}
		return uploadError(http.StatusBadRequest, "La subida se cortó antes de terminar. No se subió nada.")
	}
	mr := multipart.NewReader(body, boundary)
	gr := &gatedReader{gate: gate}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return f, broken(err)
		}
		name := part.FormName()
		if name == "archivo" {
			p := ruta
			ruta = ""
			if p == "" {
				if part.FileName() == "" { // un campo de archivo sin elegir
					continue
				}
				p = path.Join(f.Dir, part.FileName())
			}
			p = norm.NFC.String(p)
			switch {
			case fail != nil:
			case uploadPathLimit(p) != "":
				fail = uploadError(http.StatusUnprocessableEntity, "%s No se subió nada.", uploadPathLimit(p))
			case kept+len(p) > uploadPathsMax:
				fail = uploadError(http.StatusRequestEntityTooLarge, "Las rutas de estos archivos juntas son demasiado largas. No se subió nada.")
			case len(f.Files)+len(oversize) >= limits.Files:
				fail = uploadError(http.StatusRequestEntityTooLarge, "Caben %d archivos en una subida. No se subió nada: sube una subcarpeta cada vez.", limits.Files)
			default:
				kept += len(p)
				gr.r = part
				sp, err := jigd.Spool(dir, gr, limits.FileBytes)
				switch {
				case gr.err != nil:
					fail = gateFail(gr.err)
				case errors.Is(err, jigd.ErrSpoolTooLarge):
					oversize = append(oversize, vcodigo.UploadProblem{Path: p, Why: "Pesa más de " + vbase.HumanSize(limits.FileBytes) + ", el máximo por archivo. " + uploadBigFix})
				case err != nil:
					var pe *os.PathError
					if errors.As(err, &pe) {
						fail = uploadError(http.StatusServiceUnavailable, "El servidor no pudo guardar los archivos mientras los subía. No se subió nada.")
					} else {
						return f, broken(err)
					}
				default:
					if total += sp.Size; total > limits.Bytes {
						fail = uploadError(http.StatusRequestEntityTooLarge, "Los archivos pasan de %s en total. No se subió nada: súbelos en varias veces.", vbase.HumanSize(limits.Bytes))
						continue
					}
					var line int
					var kind string
					if rule.AsksContent(p) {
						line, kind = scanUpload(p, sp.File, sp.Size, rule.Except(p))
					}
					f.Files = append(f.Files, uploadFile{Path: p, Content: sp, Secret: rule.AsksName(p) || kind != "", Line: line, Kind: kind})
				}
			}
			continue
		}
		if fields++; fields > 3*limits.Files+16 {
			return f, uploadError(http.StatusBadRequest, "El formulario trae demasiados campos.")
		}
		raw, err := io.ReadAll(io.LimitReader(part, uploadFieldMax+1))
		if err != nil {
			return f, broken(err)
		}
		if len(raw) > uploadFieldMax {
			return f, uploadError(http.StatusRequestEntityTooLarge, "Un campo del formulario es demasiado largo.")
		}
		v := string(raw)
		if name == "reemplaza" || name == "secreto" {
			v = norm.NFC.String(v) // confirman rutas, que se guardan en NFC
		}
		switch name {
		case "carpeta":
			d, err := uploadDir(v)
			if err != nil && fail == nil {
				fail = uploadError(http.StatusUnprocessableEntity, "%s", err.Error())
			}
			f.Dir = d
		case "motivo":
			f.Motive = strings.TrimSpace(v)
		case "notas":
			f.Notes = strings.TrimSpace(vbase.ToLF(v))
		case "base":
			f.Base, _ = strconv.ParseUint(v, 10, 64)
		case "reemplaza", "secreto":
			// Una confirmación más larga que una ruta no confirma nada; y juntas no pasan de lo que ocupan las rutas.
			if len(v) <= vcodigo.MaxEditPath && kept+len(v) <= 2*uploadPathsMax {
				kept += len(v)
				if name == "reemplaza" {
					f.Replace[v] = true
				} else {
					f.Secrets[v] = true
				}
			}
		case "ruta":
			if len(v) > vcodigo.MaxEditPath && fail == nil {
				fail = uploadError(http.StatusUnprocessableEntity, "Hay una ruta demasiado larga. No se subió nada.")
			}
			ruta = v[:min(len(v), vcodigo.MaxEditPath)]
		}
	}
	if fail == nil && len(oversize) > 0 {
		fail = &uploadFail{Status: http.StatusUnprocessableEntity, Msg: "Hay archivos que pasan del máximo. No se subió nada.", Problems: oversize}
	}
	return f, fail
}

// gatedReader pregunta a gate antes de entregar el primer byte y cada uploadGateEvery: es lo que se va a escribir en disco.
type gatedReader struct {
	r       io.Reader
	gate    func(written int64) error
	N, next int64
	err     error
}

func (g *gatedReader) Read(p []byte) (int, error) {
	if g.err != nil {
		return 0, g.err
	}
	if g.N >= g.next {
		if g.err = g.gate(g.N); g.err != nil {
			return 0, g.err
		}
		g.next = g.N + uploadGateEvery
	}
	n, err := g.r.Read(p)
	g.N += int64(n)
	return n, err
}

// gateError es por qué el freno de disco o la cuota cortan una subida.
type gateError struct {
	status int
	msg    string
}

func (e *gateError) Error() string { return e.msg }

func gateFail(err error) *uploadFail {
	var g *gateError
	if errors.As(err, &g) {
		return uploadError(g.status, "%s", g.msg)
	}
	return uploadError(http.StatusServiceUnavailable, "No se pudo comprobar si cabe la subida. No se subió nada: inténtalo en un momento.")
}

// diskBrake frena cada trozo que se va a escribir mientras se lee el cuerpo. La cuota no se vuelve a mirar ahí: el tamaño entero ya
// está apartado, y preguntarla contaría dos veces lo mismo.
func diskBrake(int64) error {
	if authz.DiskFull() {
		return &gateError{http.StatusServiceUnavailable, authz.DiskFullMessage}
	}
	return nil
}

// scanUpload busca una clave en el archivo entero que se guardó como p. Sin línea pero con texto, no se pudo revisar: se
// confirma igual que una clave.
func scanUpload(p, file string, size int64, except func(string) bool) (line int, kind string) {
	if size > escritura.SecretScanMax {
		return 0, escritura.Unscanned
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, "el servidor no pudo leerlo para revisarlo"
	}
	return secretLine(p, b, except)
}

func (s *Server) uploadPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	var f uploadForm
	body, _ := ctx.Value(uploadBodyKey{}).(io.Reader)
	if body != nil {
		body = paced(w, body) // también lo que se descarta al rechazar
	}
	answer := func(fail *uploadFail) {
		if body != nil {
			_, _ = io.Copy(io.Discard, body) // que el navegador reciba la respuesta y no un corte de conexión
		}
		s.uploadFailed(w, r, ref, u, f, fail)
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if body == nil || err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		answer(uploadError(http.StatusUnsupportedMediaType, "El formulario tiene que enviar archivos."))
		return
	}
	who := u.ID.String()
	// Quien puede entrar al tronco puede elegir proponer. Va en la dirección y no en el formulario porque los topes con los que se
	// lee el cuerpo ya dependen de ello.
	direct := s.canDirect(ctx, &u, ref) && r.URL.Query().Get("accion") != "proponer"
	if proposalTooBig(direct, r.ContentLength) { // antes de ocupar un turno: quien solo propone no retiene uno con lo que no cabe
		answer(uploadError(http.StatusRequestEntityTooLarge, "Una propuesta admite hasta %s en total. Sube menos archivos a la vez.", vbase.HumanSize(int64(proposals.CurrentLimits().Total))))
		return
	}
	if !s.subida.save.allow(who) {
		answer(uploadError(http.StatusTooManyRequests, "%s", overRate(w, r, s.subida.save, who, "subidas")))
		return
	}
	big, slots := r.ContentLength < 0 || r.ContentLength > uploadSmall, uploadSmallSlots
	if big {
		slots = uploadSlots
	}
	if !s.subida.take(s.subida.busy, who, big, slots) {
		w.Header().Set("Retry-After", "30")
		answer(uploadError(http.StatusServiceUnavailable, "Ya tienes una subida en marcha, o el servidor está recibiendo otras. Espera un momento y vuelve a intentarlo."))
		return
	}
	defer s.subida.free(s.subida.busy, who)

	limits, err := s.uploadLimits(ctx, direct)
	if err != nil {
		s.logErr(r, err)
		answer(uploadError(http.StatusServiceUnavailable, "%s", jigd.Plain(err)))
		return
	}
	if err := diskBrake(0); err != nil { // antes de crear siquiera la carpeta temporal
		answer(gateFail(err))
		return
	}
	// El sitio se comprueba antes de leer, contra quien paga. Con escritura directa además se aparta, para que dos subidas a la vez
	// no cuenten con el mismo hueco; una propuesta lo aparta al guardarse (proposals).
	declared := r.ContentLength
	if declared < 0 || declared > limits.Bytes {
		declared = limits.Bytes
	}
	release := func() {}
	if direct {
		release, err = s.space.Reserve(ctx, ref.Org.ID, declared)
	} else {
		err = s.uploadRoom(ctx, ref, u, false, declared)
	}
	defer release()
	if err != nil {
		status, msg := s.uploadSpaceMessage(ctx, r, ref, u, direct, declared, err)
		answer(uploadError(status, "%s", msg))
		return
	}
	root := s.uploadRoot()
	sweepUploads(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		s.logErr(r, err)
		answer(uploadError(http.StatusServiceUnavailable, "El servidor no puede recibir archivos ahora mismo."))
		return
	}
	dir, err := os.MkdirTemp(root, "s-*")
	if err != nil {
		s.logErr(r, err)
		answer(uploadError(http.StatusServiceUnavailable, "El servidor no puede recibir archivos ahora mismo."))
		return
	}
	defer os.RemoveAll(dir)

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadReadTime + writeBudget))
	f, fail := readUpload(body, params["boundary"], dir, limits, diskBrake, reglaclaves.For(ctx, s.jd, ref.Project.JigdProject))
	if fail != nil {
		answer(fail)
		return
	}
	// Leer pudo tardar minutos: se vuelve a mirar quién es, qué puede y cómo está el proyecto.
	ref, u, direct, fail = s.uploadRecheck(ctx, r, ref, direct)
	if fail != nil {
		s.uploadFailed(w, r, ref, u, f, fail)
		return
	}
	release() // lo apartado no puede contar dos veces al comprobar lo que de verdad pesa
	// La memoria se aparta ahora, con todo ya en disco: recibir despacio no retiene la de nadie.
	held, free, err := tope.Heavy.Reserve(ctx, uploadMemory(r.ContentLength))
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			mem.SetHeader(w.Header())
			s.uploadFailed(w, r, ref, u, f, uploadError(mem.Status(), "%s", mem.UserMessage()))
		}
		return
	}
	defer free()
	// Ya se leyó todo: lo que sigue no se corta porque el navegador cierre la pestaña a mitad.
	ctx = context.WithoutCancel(held)
	out, fail := s.uploadSave(ctx, r, ref, u, f, direct)
	if fail != nil {
		s.uploadFailed(w, r, ref, u, f, fail)
		return
	}
	s.uploadDone(ctx, w, r, ref, u, f, out)
}

// uploadRecheck repite, con datos recién leídos, lo que se comprobó antes de leer el cuerpo. direct solo puede bajar: lo leído con
// los topes de una escritura directa no se convierte en otra cosa.
func (s *Server) uploadRecheck(ctx context.Context, r *http.Request, ref vbase.ProjectRef, direct bool) (vbase.ProjectRef, store.User, bool, *uploadFail) {
	u, ok := s.currentUser(r)
	if !ok {
		return ref, u, false, uploadError(http.StatusUnauthorized, "Tu sesión se cerró mientras se enviaba. No se guardó nada: entra de nuevo.")
	}
	p, err := s.q.GetProjectByID(ctx, ref.Project.ID)
	switch {
	case err != nil || !s.canView(ctx, p, &u):
		return ref, u, false, uploadError(http.StatusNotFound, "El proyecto ya no está a tu alcance. No se guardó nada.")
	case p.ArchivedAt.Valid:
		return ref, u, false, uploadError(http.StatusForbidden, "El proyecto se archivó mientras se enviaba y es de solo lectura. No se guardó nada.")
	}
	ref.Project = p
	if !s.can(ctx, &u, authz.ProjectPropose, ref) {
		return ref, u, false, uploadError(http.StatusForbidden, "Ya no tienes permiso para proponer cambios aquí. No se guardó nada.")
	}
	if blocked, err := s.com.BlockedInProject(ctx, p.ID, u); err != nil || blocked || s.com.CheckOrgBlock(ctx, p, u) != nil {
		return ref, u, false, uploadError(http.StatusForbidden, "Quien mantiene este proyecto limitó tu participación. No se guardó nada.")
	}
	if direct && !s.canDirect(ctx, &u, ref) {
		return ref, u, false, uploadError(http.StatusForbidden, "Ya no puedes escribir directo en el tronco. No se guardó nada: vuelve a cargar la página para proponerlo.")
	}
	return ref, u, direct, nil
}

// uploadOutcome es lo que pasó al subir.
type uploadOutcome struct {
	editOutcome
}

// uploadSave vuelve a comprobarlo todo y entra los archivos en un solo cambio (o una sola propuesta).
func (s *Server) uploadSave(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u store.User, f uploadForm, direct bool) (uploadOutcome, *uploadFail) {
	var none uploadOutcome
	broken := func(err error) *uploadFail {
		s.logErr(r, err)
		return uploadError(http.StatusServiceUnavailable, "%s", jigd.Plain(err))
	}
	if len(f.Files) == 0 {
		return none, uploadError(http.StatusUnprocessableEntity, "Elige al menos un archivo para subir.")
	}
	paths := make([]string, len(f.Files))
	for i, x := range f.Files {
		paths[i] = x.Path
	}
	if bad := uploadClashes(paths); len(bad) > 0 {
		return none, &uploadFail{Status: http.StatusUnprocessableEntity, Msg: "Hay rutas que no se pueden subir. No se subió nada.", Problems: bad}
	}
	var keyFiles []vcodigo.UploadProblem
	for _, p := range paths {
		if f.Rule.Blocks(p) {
			keyFiles = append(keyFiles, vcodigo.UploadProblem{Path: p, Why: f.Rule.Why(p)})
		}
	}
	if len(keyFiles) > 0 {
		return none, &uploadFail{Status: http.StatusUnprocessableEntity, Msg: "Hay archivos de claves o contraseñas, que jig no deja entrar. No se subió nada: quítalos de la selección y vuelve a subir.", Problems: keyFiles}
	}
	if msg := checkEditMotive(editForm{Motive: f.Motive, Notes: f.Notes}, !direct); msg != "" {
		return none, uploadError(http.StatusUnprocessableEntity, "%s", msg)
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		return none, broken(err)
	}
	base := f.Base
	if base == 0 { // sin @N solo entra lo nuevo: se compara con la punta
		base = tip
	}
	if base > tip {
		return none, uploadError(http.StatusUnprocessableEntity, "El @%d de la revisión no existe: el tronco va en @%d. Vuelve a cargar la página.", base, tip)
	}
	var keyed, keyedAt []string
	since := f.Rule.Since(escritura.Before(ctx, s.jd, ref.Project.JigdProject, base))
	for _, x := range f.Files {
		if x.Line == 0 || !since.Strict() {
			continue
		}
		where := escritura.SecretAt(x.Path, x.Line, x.Kind)
		if data, err := x.Content.Bytes(); err == nil {
			where = escritura.KeyIn(since, x.Path, data)
		}
		if where != "" { // la que el archivo ya traía solo pide confirmarse
			keyed, keyedAt = append(keyed, x.Path), append(keyedAt, where)
		}
	}
	if no := escritura.Unconfirmable(f.Rule, keyed, keyedAt); no != nil {
		fail := &uploadFail{Status: no.Status, Msg: no.Msg}
		for _, p := range no.Problems {
			fail.Problems = append(fail.Problems, vcodigo.UploadProblem{Path: p.Path, Why: p.Why})
		}
		return none, fail
	}
	tree := escritura.NewTree(s.jd, ref.Project.JigdProject, tip)
	var bad, changed, suspect []vcodigo.UploadProblem
	var replace, secrets []string
	for _, x := range f.Files {
		t, err := tree.Target(ctx, x.Path)
		if err != nil {
			return none, broken(err)
		}
		switch {
		case t.Why != "":
			bad = append(bad, vcodigo.UploadProblem{Path: x.Path, Why: t.Why})
		case t.Replaces && t.LastTx > base:
			changed = append(changed, vcodigo.UploadProblem{Path: x.Path, Why: fmt.Sprintf("Cambió en @%d, después de que revisaras la lista.", t.LastTx)})
		case t.Replaces && (f.Base == 0 || !f.Replace[x.Path]): // una confirmación sin @N no dice qué se vio
			replace = append(replace, x.Path)
		}
		if x.Secret && !f.Secrets[x.Path] {
			secrets = append(secrets, x.Path)
			suspect = append(suspect, vcodigo.UploadProblem{Path: x.Path, Why: secretWhy(x)})
		}
	}
	switch {
	case len(bad) > 0:
		return none, &uploadFail{Status: http.StatusConflict, Msg: "Hay rutas que chocan con lo que ya está en el proyecto. No se subió nada.", Problems: bad}
	case len(changed) > 0:
		return none, &uploadFail{Status: http.StatusConflict, Msg: "Alguien cambió esos archivos mientras preparabas la subida. No se subió nada: revisa la lista y vuelve a subir.", Problems: changed}
	case len(replace) > 0 || len(secrets) > 0:
		msg := "Confirma lo que se reemplaza antes de subir. No se subió nada."
		if len(secrets) > 0 {
			msg = "Hay archivos que parecen guardar secretos. No se subió nada: quítalos o confirma que quieres subirlos."
		}
		return none, &uploadFail{Status: http.StatusConflict, Msg: msg, Problems: suspect, NeedReplace: replace, NeedSecret: secrets}
	}
	if err := diskBrake(0); err != nil {
		return none, gateFail(err)
	}
	if !direct {
		return s.uploadPropose(ctx, r, ref, u, f, base)
	}
	// Lo apartado antes de leer ya se soltó (uploadPost): se aparta lo que de verdad pesa, en el tope de este proyecto, hasta que
	// el `land` entre.
	done, err := s.space.HoldLand(ctx, ref.Org.ID, ref.Project.ID, f.total())
	if err != nil {
		status, msg := s.uploadSpaceMessage(ctx, r, ref, u, true, f.total(), err)
		return none, uploadError(status, "%s", msg)
	}
	entered := false
	defer func() { done(entered) }()
	files := make([]jigd.LandFile, len(f.Files))
	var replaced []string // lo que la persona ya confirmó que reemplaza
	for i, x := range f.Files {
		files[i] = jigd.LandFile{Path: x.Path, Source: x.Content, KeepMode: true}
		if f.Replace[x.Path] {
			replaced = append(replaced, x.Path)
		}
	}
	agent, human := s.webIdentity(ctx, u)
	task := "Subir " + vbase.Plural(len(files), "archivo", "archivos") + " desde la web"
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	// `if_unchanged_since`: jig rechaza en vez de unir a ciegas si alguien tocó una de estas rutas desde la revisión.
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: ref.Project.JigdProject, Base: base, IfUnchangedSince: base, Files: files,
		Task: task, Agent: agent, Human: human, Motive: f.Motive, Notes: editNotes(editForm{Notes: f.Notes}), Replace: replaced, ClobberGuard: true,
		Gate: func() error {
			if authz.DiskFull() {
				return authz.ErrDiskFull
			}
			return nil
		}})
	if err != nil {
		return none, s.uploadRefused(ctx, r, ref, u, err)
	}
	switch {
	case landed.NothingToLand:
		return none, uploadError(http.StatusUnprocessableEntity, "No hay nada que subir: el tronco ya tiene exactamente estos archivos.")
	case landed.IsPending():
		return uploadOutcome{editOutcome: editOutcome{Pending: true, Approval: landed.Approval}}, nil
	}
	entered = true
	s.registrarAutoria(ctx, ref.Project.ID, landed.Tx, u.ID, u.ID)
	return uploadOutcome{editOutcome: editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped, Warnings: filtro.Warnings(landed.Warnings)}}, nil
}

func (s *Server) uploadPropose(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u store.User, f uploadForm, base uint64) (uploadOutcome, *uploadFail) {
	files := make([]proposals.FileInput, len(f.Files))
	for i, x := range f.Files {
		b, err := x.Content.Bytes()
		if err != nil {
			s.logErr(r, err)
			return uploadOutcome{}, uploadError(http.StatusServiceUnavailable, "El servidor no pudo leer lo que subiste. No se subió nada.")
		}
		files[i] = proposals.FileInput{Path: x.Path, Content: b}
	}
	pr, err := s.props.Create(ctx, ref.Project, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: base, Files: files})
	if err != nil {
		if conv.IsHeld(err) { // primera contribución (primeras.go)
			return uploadOutcome{}, uploadError(http.StatusConflict, "%s", heldMessage(err))
		}
		var ue *proposals.Error
		if errors.As(err, &ue) {
			fail := uploadError(http.StatusUnprocessableEntity, "%s", ue.Msg)
			if ue.Retry > 0 {
				fail.Status, fail.Retry = http.StatusTooManyRequests, ue.Retry
			}
			return uploadOutcome{}, fail
		}
		s.logErr(r, err)
		return uploadOutcome{}, uploadError(http.StatusServiceUnavailable, "%s", jigd.Plain(err))
	}
	return uploadOutcome{editOutcome: editOutcome{Proposal: pr.Number, Already: pr.AlreadyOpen}}, nil
}

// secretWhy dice por qué se sospecha de un archivo: el archivo y la línea, nunca el valor.
func secretWhy(x uploadFile) string {
	if x.Line == 0 && x.Kind != "" {
		return "Puede traer claves: " + x.Kind + ". Marca que lo quieres subir solo si sabes que no lleva ninguna."
	}
	if x.Line == 0 {
		return "Por su nombre, suele guardar secretos."
	}
	return fmt.Sprintf("Parece traer %s en la línea %d. Si es de verdad, quítala y cámbiala: lo que entra en la historia no se borra.", x.Kind, x.Line)
}

// uploadRefused traduce un rechazo de jig, archivo por archivo cuando jig dice cuáles.
func (s *Server) uploadRefused(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u store.User, err error) *uploadFail {
	if errors.Is(err, authz.ErrDiskFull) {
		return uploadError(http.StatusServiceUnavailable, "%s", authz.DiskFullMessage)
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		s.logErr(r, err)
		return uploadError(http.StatusBadGateway, "%s", jigd.Plain(err))
	}
	var d struct {
		Reason string `json:"reason"`
		Files  []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
			Fix  string `json:"fix"`
		} `json:"files"`
		Paths   []string `json:"paths"`
		Changed []struct {
			Path string `json:"path"`
			Tx   uint64 `json:"tx"`
		} `json:"changed"`
		Conflicts []jigd.Conflict `json:"conflicts"`
	}
	_ = json.Unmarshal(je.Details, &d)
	out := &uploadFail{Status: http.StatusUnprocessableEntity}
	switch {
	case d.Reason == "scan":
		out.Msg, _ = filtro.Refusal(err)
		for _, x := range filtro.Findings(err) {
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: x.Path, Why: x.Why})
		}
	case je.Code == "BlockedPath" && len(d.Paths) > 0:
		out.Msg = "jig no deja entrar estos archivos. No se subió nada: quítalos y vuelve a subir."
		for _, p := range d.Paths {
			why := "jig lo bloquea por seguridad. Quítalo de la selección."
			if jig := reglaclaves.Full(); jig.Blocks(p) { // lo rechazó jig: se explica con su lista
				why = jig.Why(p)
			}
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: p, Why: why})
		}
	case d.Reason == "not_source":
		out.Msg = "jig solo guarda código fuente y rechazó estos archivos. No se subió nada: quítalos y vuelve a subir."
		for _, f := range d.Files {
			why := filtro.Why(f.Why)
			if f.Fix != "" {
				why += ". " + f.Fix
			}
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: f.Path, Why: strings.TrimSuffix(why, ".") + "."})
		}
	case d.Reason == "ignored_path":
		out.Msg = "El proyecto ignora estos archivos (.gitignore o .jigignore). No se subió nada: quítalos y vuelve a subir."
		for _, p := range d.Paths {
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: p, Why: "El proyecto lo ignora."})
		}
		if len(out.Problems) == 0 {
			out.Msg += " " + je.Message
		}
	case d.Reason == "changed_since" || d.Reason == "merge":
		out.Status, out.Msg = http.StatusConflict, "Alguien cambió esos archivos mientras preparabas la subida. No se subió nada: revisa la lista y vuelve a subir."
		for _, c := range d.Changed {
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: c.Path, Why: fmt.Sprintf("Cambió en @%d.", c.Tx)})
		}
		for _, c := range d.Conflicts {
			out.Problems = append(out.Problems, vcodigo.UploadProblem{Path: c.Path, Why: "Cambió en el tronco."})
		}
	case je.Code == "QuotaExceeded":
		out.Status = http.StatusPaymentRequired
		if out.Msg = s.space.Explain(ctx, ref.Org.ID, u.ID, 0); out.Msg == "" {
			out.Msg, _ = filtro.Refusal(err)
		}
	default:
		if msg, ok := filtro.Refusal(err); ok {
			out.Msg = msg
			break
		}
		if d.Reason == "too_large" {
			out.Status, out.Msg = http.StatusRequestEntityTooLarge, je.Message
			break
		}
		s.logErr(r, err)
		out.Msg = jigd.Plain(err)
		if je.Code == "Busy" {
			out.Status = http.StatusServiceUnavailable
		}
	}
	return out
}

// uploadFailed responde que no se subió nada, a la isla o con la página, sin perder el motivo escrito.
func (s *Server) uploadFailed(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, f uploadForm, fail *uploadFail) {
	fail.Problems = fail.Problems[:min(len(fail.Problems), uploadListed)]
	if fail.Retry > 0 {
		rateReply(w, r, fail.Retry, fail.Msg)
	}
	if wantsJSON(r) {
		s.writeJSON(w, fail.Status, fail)
		return
	}
	vm, err := s.uploadPage(r.Context(), ref, &u, f.Dir)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Motive, vm.Notes, vm.Alert, vm.Problems = f.Motive, f.Notes, fail.Msg, fail.Problems
	// Sin JavaScript hay que volver a elegir los archivos: las confirmaciones quedan marcables, con lo ya confirmado incluido.
	if len(fail.NeedReplace)+len(fail.NeedSecret) > 0 {
		vm.NeedReplace = slices.Compact(slices.Sorted(slices.Values(append(fail.NeedReplace, keys(f.Replace)...))))
		vm.NeedSecret = slices.Compact(slices.Sorted(slices.Values(append(fail.NeedSecret, keys(f.Secrets)...))))
	}
	s.render(w, r, fail.Status, vcodigo.UploadPageView(vm))
}

// clipFlash corta un aviso a lo que cabe en su cookie (avisoTake descarta los largos).
func clipFlash(s string) string {
	if len(s) <= 400 {
		return s
	}
	return strings.ToValidUTF8(s[:396], "") + "…"
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// uploadDone deja constancia de la subida y lleva al cambio, a la propuesta o a la aprobación que espera.
func (s *Server) uploadDone(ctx context.Context, w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, f uploadForm, out uploadOutcome) {
	named := make([]string, 0, 20)
	for _, x := range f.Files[:min(len(f.Files), 20)] {
		named = append(named, x.Path)
	}
	detail := map[string]any{"files": len(f.Files), "paths": named, "via": "land"}
	var href string
	switch {
	case out.Proposal != 0:
		detail["via"], detail["proposal"] = "proposal", out.Proposal
		href = ref.Base() + "/propuestas/" + strconv.Itoa(out.Proposal)
		s.setFlash(w, propFlash(out.Already))
	case out.Pending:
		detail["pending"], detail["approval"] = true, out.Approval
		href = ref.Base() + "/aprobaciones"
		s.avisoSet(w, "aviso", "Una zona protegida retuvo la subida: espera una aprobación ("+out.Approval+"). El tronco sigue como estaba.")
	default:
		detail["tx"] = out.Tx
		href = vbase.TxHref(ref.Base(), out.Tx)
		if len(out.Warnings) > 0 {
			s.avisoSet(w, "aviso", clipFlash("Los archivos entraron al tronco. "+strings.Join(out.Warnings[:min(len(out.Warnings), 3)], " ")))
		} else {
			s.setFlash(w, flashAlEntrar("subida-entro", out.SinCheck))
		}
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "code.upload", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	// La punta acaba de moverse: sin olvidar el estado guardado, la página del cambio nuevo diría que «todavía no existe».
	s.cache.drop("status:"+jigKey(ref.Project), "refresh:"+jigKey(ref.Project))
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusOK, map[string]string{"href": href})
		return
	}
	http.Redirect(w, r, href, http.StatusSeeOther)
}
