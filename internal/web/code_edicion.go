package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/escritura"
	"jighub/internal/filtro"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// Edición de archivos desde la web (docs/CODIGO.md, «Edición desde la web»).
//
//   - Con `project.land` el guardado entra al tronco: un `land` con el archivo dentro, a nombre de quien edita.
//   - Sin `project.land` (basta `project.propose`) el guardado crea una propuesta con `proposals.Service.Create`, la misma de
//     «Proponer un cambio». La propuesta guarda el @N con que se abrió el archivo, así que no hace falta detectar choques aquí.
//     Quien tiene `project.land` puede elegir lo mismo (accion=proponer) para que lo revisen antes.
//   - Crear y renombrar son el mismo flujo: un solo land (o una sola propuesta) con la ruta vieja borrada y la nueva escrita.
//   - Mover y eliminar sin abrir el contenido, y las carpetas, están en code_gestion.go.
//
// El editor guarda en campos ocultos el @N con que se abrió el archivo y la huella de su contenido. Antes de entrar un cambio se
// vuelve a leer el archivo en la punta: si ya no es el que se abrió no se sobrescribe, se enseña qué cambió el tronco y qué cambió la persona.

const (
	maxEditBody   = 8 << 20 // cuerpo del formulario: 1 MiB de texto con saltos codificados ocupa hasta 6 MiB
	maxEditMotive = 200     // caracteres del motivo (también el título de una propuesta)
	maxEditNotes  = 20000   // caracteres de las notas
	editSaveMax   = 30      // guardados por persona en la ventana
	editViewMax   = 120     // vistas previas por persona en la ventana
	editPostMax   = 720     // formularios del editor por persona en la ventana, sea cual sea su acción
	editWindow    = 10 * time.Minute
	editBigBody   = 256 << 10 // desde aquí un formulario espera turno: pocos a la vez en toda la instalación
	editFieldsMax = 128 << 10 // ruta, motivo y notas juntos (bytes), muy por encima de lo que se acepta guardar
	editHashMax   = 4 + 128   // la huella más larga que admite validHash («jig:» y 128)

	// Lo que cuenta cada limitador, para su aviso.
	editSaves    = "guardados"
	editViews    = "páginas y comparaciones de edición"
	previewTries = "vistas previas"
)

func init() {
	for k, v := range map[string][2]string{
		"edit-entro":   {"ok", "El cambio entró al tronco. Si el proyecto tiene pruebas y algo las ejecuta, su resultado aparecerá aquí."},
		"edit-borrado": {"ok", "Se eliminó del tronco. Sigue en la historia: puedes verlo en un @N anterior."},
	} {
		flashTexts[k] = v
	}
	for k, v := range map[string]string{
		"code.edit": "Editó un archivo desde la web", "code.create": "Creó un archivo desde la web",
		"code.rename": "Renombró o movió un archivo desde la web", "code.delete": "Eliminó un archivo desde la web",
		"code.rename_dir": "Renombró o movió una carpeta desde la web", "code.delete_dir": "Eliminó una carpeta desde la web",
		"code.copy": "Duplicó un archivo desde la web", "code.copy_dir": "Duplicó una carpeta desde la web",
		"code.mode":    "Cambió el permiso de ejecución desde la web",
		"code.restore": "Restauró un archivo desde la web", "code.multi": "Cambió varios archivos desde la web",
		"code.commit":  "Escribió archivos por la API",
		"code.replace": "Buscó y reemplazó texto desde la web",
	} {
		auditLabels[k] = v
	}
}

// edicionEstado son los límites de ritmo de la edición, por persona.
type edicionEstado struct {
	once sync.Once
	save *limiter
	view *limiter
	live *limiter // vista previa al escribir
	hue  *limiter // color de sintaxis al escribir
	post *limiter // todos los formularios del editor, antes de leerlos

	reading *tope.Pool // formularios grandes en curso: uno por persona; el total acota la memoria
	big     *tope.Pool // turnos para procesarlos, que se toman con el cuerpo ya leído
}

func (e *edicionEstado) limiters() (save, view *limiter) {
	e.once.Do(func() {
		e.save = newLimiter(editSaveMax, editWindow).named(obs.LimiterEdicion)
		e.view = newLimiter(editViewMax, editWindow).named(obs.LimiterEdicion)
		e.live = newLimiter(editPreviewMax, editWindow).named(obs.LimiterEdicion)
		e.post = newLimiter(editPostMax, editWindow).named(obs.LimiterEdicion)
		e.hue = newLimiter(editPreviewMax, editWindow).named(obs.LimiterEdicion)
		e.reading = tope.New(32, 1, 10*time.Second)
		e.big = tope.New(4, 1, 10*time.Second)
	})
	return e.save, e.view
}

func (e *edicionEstado) colourLimiter() *limiter {
	e.limiters()
	return e.hue
}

func (e *edicionEstado) previewLimiter() *limiter {
	e.limiters()
	return e.live
}

var errEditBusy = errors.New("ya hay formularios grandes en curso")

// editBack es cómo recuperar lo escrito desde la página que dice que no hubo sitio (la isla `edicion` lo repone al volver).
const editBack = "vuelve atrás en el navegador y guarda otra vez: tu texto sigue en el editor."

// takeBig lee un formulario grande y después toma un turno para procesarlo. Cada persona tiene uno en curso, y la lectura
// exige un ritmo mínimo (pacedReader, como las subidas): quien envía despacio no ocupa ningún turno de los demás.
// release se llama siempre que no hay error.
func (e *edicionEstado) takeBig(ctx context.Context, w http.ResponseWriter, body io.Reader) (_ io.ReadCloser, release func(), err error) {
	e.limiters()
	leave, ok := e.reading.Acquire(ctx)
	if !ok {
		return nil, nil, errEditBusy
	}
	defer func() {
		if err != nil {
			leave()
		}
	}()
	got, err := tope.Receive(ctx, w, maxEditBody, body) // entero y sin memoria apartada: quien envía despacio no retiene nada
	if err != nil {
		return nil, nil, err
	}
	done, ok := e.big.Acquire(ctx)
	if !ok {
		_ = got.Close()
		return nil, nil, errEditBusy
	}
	return got, func() { _ = got.Close(); done(); leave() }, nil
}

// ---------- rutas ----------

func (s *Server) registerEdicion(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	p.HandleFunc("GET "+b+"/editar/{path...}", s.project(s.openingProject(s.editOpen)))
	p.HandleFunc("GET "+b+"/crear/{path...}", s.project(s.openingProject(s.editCreate)))
	p.HandleFunc("GET "+b+"/restaurar/{path...}", s.project(s.openingProject(s.restoreOpen)))
	p.HandleFunc("POST "+b+"/restaurar/{path...}", s.project(s.openingProject(s.writer(authz.ProjectPropose, s.restorePost))))
	p.HandleFunc("POST "+b+"/editar", s.project(s.openingProject(s.editWriter(s.editPost))))
	p.HandleFunc("POST "+b+"/vista-previa-archivo", s.project(s.editWriter(s.previewPost)))
	p.HandleFunc("POST "+b+"/color-archivo", s.project(s.editColour))
	s.registerVarios(p)
}

// editWriter es writer para los formularios del editor, cuyo cuerpo llega a maxEditBody. Antes de leerlo comprueba sesión y
// permiso y el ritmo por persona (valga la acción que valga). Si pesa más que un formulario corriente, pasa por takeBig.
func (s *Server) editWriter(h writeFn) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User) {
		body := r.Body
		r.Body = http.NoBody // un rechazo (y su «volver») no lee el formulario
		r, ok := s.mayWrite(w, r, ref, up, authz.ProjectPropose)
		if !ok {
			return
		}
		refuse := func(status int, title, msg string) {
			if wantsJSON(r) {
				s.writeJSON(w, status, map[string]string{"error": msg})
				return
			}
			s.fail(w, r, status, title, msg)
		}
		s.edicion.limiters()
		if !s.edicion.post.allow(up.ID.String()) {
			refuse(http.StatusTooManyRequests, "Demasiados envíos seguidos", overRate(w, r, s.edicion.post, up.ID.String(), "envíos del editor"))
			return
		}
		if !subidas.OnlyType(r, "application/x-www-form-urlencoded") {
			refuse(http.StatusUnsupportedMediaType, "Formulario no admitido", "El editor solo acepta el formulario de la página.")
			return
		}
		tooBig := func() {
			obs.CountBodyTooLarge()
			refuse(http.StatusRequestEntityTooLarge, "El cambio es demasiado grande", "El formulario pasa de 8 MiB. El editor web guarda archivos de texto de hasta 1 MiB.")
		}
		var tooLarge *http.MaxBytesError
		r.Body = http.MaxBytesReader(w, body, maxEditBody)
		if r.ContentLength < 0 || r.ContentLength > editBigBody {
			read, release, err := s.edicion.takeBig(r.Context(), w, r.Body)
			var busy *tope.MemoryError
			switch {
			case errors.As(err, &busy):
				busy.SetHeader(w.Header())
				refuse(busy.Status(), "No se hizo", busy.UserMessage())
				return
			case errors.Is(err, errEditBusy):
				w.Header().Set("Retry-After", "10")
				refuse(http.StatusServiceUnavailable, "El servidor está ocupado", "Hay otros archivos grandes guardándose ahora. Espera unos segundos, "+editBack)
				return
			case errors.As(err, &tooLarge):
				tooBig()
				return
			case err != nil:
				refuse(http.StatusRequestTimeout, "El envío tardó demasiado", "El formulario llegaba demasiado despacio. Vuelve a enviarlo cuando tengas mejor conexión.")
				return
			}
			defer release()
			r.Body = read
			// El formulario ya llegó entero: ahora su memoria. Con un turno tomado no se espera.
			held, free, err := tope.Heavy.TryReserve(r.Context(), editorMemory(r.ContentLength))
			if err != nil {
				var mem *tope.MemoryError
				if errors.As(err, &mem) {
					mem.SetHeader(w.Header())
					refuse(mem.Status(), "No se hizo", mem.UserMessage()+" Cuando puedas, "+editBack)
				}
				return
			}
			defer free()
			r = r.WithContext(held)
		}
		if err := r.ParseForm(); err != nil {
			if errors.As(err, &tooLarge) {
				tooBig()
				return
			}
			refuse(http.StatusBadRequest, "No pude leer el formulario", "Vuelve a abrir el editor e inténtalo otra vez.")
			return
		}
		// Recibir el formulario pudo tardar: se vuelve a mirar quién es y qué puede, como en la subida de código.
		ref, u, _, gone := s.uploadRecheck(r.Context(), r, ref, false)
		if gone != nil {
			refuse(gone.Status, "No se hizo", gone.Msg)
			return
		}
		h(w, r, ref, u)
		s.pulseWrite(r, ref)
	}
}

// ---------- el botón en la vista de archivo y de carpeta ----------

// EditAccess dice qué botones de edición se pintan en la vista de un archivo o de una carpeta.
type EditAccess struct {
	Show       bool   // hay algo que pintar
	Editable   bool   // se mira la punta: los botones llevan al editor
	EditHref   string // vacío si el archivo no es de texto editable
	MoveHref   string // renombrar o mover (archivo o carpeta)
	DeleteHref string
	CopyHref   string // duplicar (archivo o carpeta)
	ModeHref   string // permiso de ejecución (solo un archivo)
	CreateHref string // en una carpeta
	UploadHref string // «Subir archivos», en una carpeta (code_subir.go)
	MultiHref  string // «Cambiar varios», en una carpeta y en un archivo (code_varios.go)
	FolderHref string // «Nueva carpeta», en una carpeta
	TipHref    string // en un @N antiguo: la misma página en la punta
	// RestoreHref: en un @N antiguo de un archivo (no un enlace ni uno demasiado grande) o de una carpeta, dejarlo como estaba (code_restaurar.go).
	RestoreHref string
	Folder      bool // lo que se restaura es una carpeta
	Closed      bool // editar está cerrado para quien mira (cerrado.go): en vez de botones va la frase
	Proposes    bool // quien mira no puede entrar al tronco: guardar crea una propuesta
}

// editAccess decide los botones. Solo hay botones con sesión, con `project.propose` y en un proyecto que no esté archivado. En un @N
// que no es la punta se dice que se abra la punta (la edición siempre parte de lo último).
func (s *Server) editAccess(ctx context.Context, ref ProjectRef, u *store.User, rf RefInfo, rel string, kind FileKind, folder bool) EditAccess {
	if ref.Trunk != "" { // el editor guarda en principal: en otro tronco no hay botones
		return EditAccess{}
	}
	if u != nil && !ref.Project.ArchivedAt.Valid && codeClosed(ctx) {
		return EditAccess{Closed: true}
	}
	if u == nil || ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectPropose, ref) {
		return EditAccess{}
	}
	l := codeLinks{Base: ref.Base(), Tx: rf.Tip, AtTip: true}
	if rf.Tx != rf.Tip {
		if folder {
			if rel == "" { // el proyecto entero no se restaura de una vez
				return EditAccess{}
			}
			return EditAccess{Show: true, Folder: true, TipHref: l.Tree(rel), RestoreHref: restoreHref(ref.Base(), rel, rf.Tx), Proposes: !s.canDirect(ctx, u, ref)}
		}
		a := EditAccess{Show: true, TipHref: l.File(rel), Proposes: !s.canDirect(ctx, u, ref)}
		switch kind {
		case KindText, KindMarkdown, KindTable, KindNotebook, KindSVG, KindJSON, KindGeo, KindImage, KindPDF, KindMedia, KindSTL, KindArchive, KindAPI, KindBinary:
			a.RestoreHref = restoreHref(ref.Base(), rel, rf.Tx)
		}
		return a
	}
	a := EditAccess{Show: true, Editable: true, Proposes: !s.canDirect(ctx, u, ref)}
	switch {
	case folder:
		a.CreateHref = ref.Base() + "/crear/" + escPath(rel)
		a.UploadHref = ref.Base() + "/subir/" + escPath(rel)
		a.MultiHref = variosHref(ref.Base(), "")
		a.FolderHref = ref.Base() + "/nueva-carpeta/" + escPath(rel)
		if rel != "" {
			a.MoveHref, a.DeleteHref = ref.Base()+"/mover/"+escPath(rel), ref.Base()+"/eliminar/"+escPath(rel)
			a.CopyHref = ref.Base() + "/duplicar/" + escPath(rel)
		}
	default:
		switch kind { // todo lo que es texto, se pinte como código o con un visor (tabla, cuaderno, SVG, JSON, mapa)
		case KindText, KindMarkdown, KindTable, KindNotebook, KindSVG, KindJSON, KindGeo, KindAPI:
			a.EditHref = ref.Base() + "/editar/" + escPath(rel)
			a.MultiHref = variosHref(ref.Base(), rel)
		}
		if kind != KindLink {
			a.MoveHref, a.DeleteHref = ref.Base()+"/mover/"+escPath(rel), ref.Base()+"/eliminar/"+escPath(rel)
			a.CopyHref = ref.Base() + "/duplicar/" + escPath(rel)
			a.ModeHref = ref.Base() + "/permiso/" + escPath(rel)
		}
	}
	return a
}

// ---------- lo que se lee de jig ----------

// editSnap es un archivo tal como está en un @N.
type editSnap struct {
	Exists  bool
	Kind    string // file | dir | symlink
	Size    int64
	Exec    bool
	Content []byte // vacío si pesa más que maxEditBytes
	Stamp   string // huella: SHA-256 del contenido o, si no se lee, «jig:» y el hash de `cat`
	TooBig  bool
}

// Text dice si el archivo se puede editar como texto.
func (e editSnap) Text() bool {
	return e.Exists && e.Kind == "file" && !e.TooBig && editableText(e.Content) == ""
}

func (s *Server) editTip(ctx context.Context, p store.Project) (uint64, error) {
	lr, err := s.jd.Log(ctx, p.JigdProject, 0, 0, 1)
	return lr.Tip, err
}

// editSnapshot lee un archivo (o dice que no existe) en @tx.
func (s *Server) editSnapshot(ctx context.Context, project string, tx uint64, rel string) (editSnap, error) {
	info, err := s.jd.Cat(ctx, project, tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			return editSnap{}, nil
		}
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == "InvalidArgument" { // un tramo de la ruta es un archivo
			return editSnap{}, nil
		}
		return editSnap{}, err
	}
	snap := editSnap{Exists: true, Kind: "file", Size: info.Size, Exec: info.Executable || modeExec(info.Mode)}
	switch {
	case info.Kind == "dir":
		snap.Kind = "dir"
		return snap, nil
	case info.Kind == "symlink" || info.Kind == "link" || info.Target != "":
		snap.Kind = "symlink"
		return snap, nil
	}
	if info.Size > maxEditBytes {
		snap.TooBig, snap.Stamp = true, "jig:"+info.Hash
		return snap, nil
	}
	b, _, err := s.jd.ReadFile(ctx, project, tx, rel, maxEditBytes)
	if err != nil {
		return snap, err
	}
	snap.Content, snap.Stamp = b, contentHash(b)
	return snap, nil
}

// webIdentity es quién consta en jig de un cambio hecho desde la web: el agente es el nombre de la cuenta (como al unir una propuesta)
// y la persona detrás, la propia cuenta o, si es un agente, su responsable.
func (s *Server) webIdentity(ctx context.Context, u store.User) (agent, human string) {
	return escritura.Identity(ctx, s.q, u)
}

// ---------- errores ----------

// editErr es un fallo con el texto y el estado HTTP con que se le dice a la persona.
type editErr struct {
	Msg    string
	Status int
}

func (e *editErr) Error() string { return e.Msg }

func editFail(status int, format string, a ...any) error {
	return &editErr{Msg: fmt.Sprintf(format, a...), Status: status}
}

// editConflict dice que el archivo ya no es el que se abrió. Snap es cómo está ahora en la punta Tip.
type editConflict struct {
	Snap editSnap
	Tip  uint64
}

func (e *editConflict) Error() string { return "el archivo cambió en el tronco" }

// editJigMessage traduce lo que contesta jig a un land en un texto y un estado. Vacío si no es un caso que se conozca.
func editJigMessage(err error) (string, int) {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return "", 0
	}
	if msg, ok := filtro.Refusal(err); ok {
		return msg, http.StatusUnprocessableEntity
	}
	status := map[string]int{jigd.CodeOutdated: http.StatusConflict, "Conflict": http.StatusConflict, "CheckFailed": http.StatusUnprocessableEntity,
		"Forbidden": http.StatusForbidden, "Busy": http.StatusServiceUnavailable, "BlockedPath": http.StatusUnprocessableEntity,
		"CaseCollision": http.StatusUnprocessableEntity, "InvalidArgument": http.StatusUnprocessableEntity}[je.Code]
	if status == 0 {
		return "", 0
	}
	return jigd.Plain(err), status
}

// ---------- el formulario ----------

// editForm es lo que manda el formulario del editor.
type editForm struct {
	Action  string // editar | cambios | guardar | proponer | vista
	Base    uint64 // el @N con que se abrió el archivo
	Hash    string // huella del archivo que se abrió (vacía si es nuevo)
	Orig    string // ruta con la que se abrió (vacía si es nuevo)
	Path    string // ruta en que se guarda
	EOL     string // saltos del original: lf | crlf
	Exec    bool   // el original era ejecutable
	Content string // con saltos «\n»
	Motive  string
	Notes   string
}

func readEditForm(r *http.Request) editForm {
	v := r.PostFormValue
	base, _ := strconv.ParseUint(strings.TrimSpace(v("base")), 10, 64)
	f := editForm{
		Action: v("accion"), Base: base, Hash: strings.TrimSpace(v("hash")), Orig: strings.TrimSpace(v("ruta_orig")), Path: strings.TrimSpace(v("ruta")),
		EOL: v("eol"), Exec: v("ejecutable") == "1", Content: toLF(v("contenido")), Motive: strings.TrimSpace(v("motivo")), Notes: strings.TrimSpace(toLF(v("notas"))),
	}
	if f.EOL != "crlf" {
		f.EOL = "lf"
	}
	return f
}

// checkEditForm valida lo que no depende de jig. Devuelve la ruta limpia o el texto del problema.
func checkEditForm(f editForm) (string, string) {
	if f.Orig != "" {
		if _, err := checkEditPath(f.Orig); err != nil {
			return "", "La ruta con la que abriste el archivo no es válida: vuelve a abrirlo."
		}
	}
	if !validHash(f.Hash) || (f.Orig != "") != (f.Hash != "") {
		return "", "Al formulario le falta la versión con la que abriste el archivo: vuelve a abrirlo."
	}
	if f.Base == 0 {
		return "", "Al formulario le falta el @N con el que abriste el archivo: vuelve a abrirlo."
	}
	rel, err := checkEditPath(f.Path)
	if err != nil {
		return "", err.Error()
	}
	if m := editableText([]byte(f.Content)); m != "" {
		return "", m
	}
	return rel, ""
}

// checkEditMotive valida el motivo y las notas de un guardado.
func checkEditMotive(f editForm, proposes bool) string {
	switch {
	case f.Motive == "" && proposes:
		return "Escribe el título de la propuesta: dice en una frase qué cambia."
	case f.Motive == "":
		return "Escribe el motivo del cambio: es el «por qué» que jig guarda con él."
	case len([]rune(f.Motive)) > maxEditMotive:
		return fmt.Sprintf("El motivo admite hasta %d caracteres.", maxEditMotive)
	case strings.ContainsAny(f.Motive, "\n\r"):
		return "El motivo es una sola línea; lo largo va en las notas."
	case len([]rune(f.Notes)) > maxEditNotes:
		return fmt.Sprintf("Las notas admiten hasta %d caracteres.", maxEditNotes)
	}
	return ""
}

func editOp(f editForm, rel string) string {
	switch {
	case f.Orig == "":
		return "create"
	case f.Orig != rel:
		return "rename"
	}
	return "edit"
}

func editTask(op, rel, orig string) string {
	switch op {
	case "create":
		return "Crear " + rel + " desde la web"
	case "rename":
		return "Renombrar " + orig + " a " + rel + " desde la web"
	}
	return "Editar " + rel + " desde la web"
}

func editNotes(f editForm) string {
	const pie = "Hecho desde el editor web de jighub."
	if f.Notes == "" {
		return pie
	}
	return f.Notes + "\n\n" + pie
}

// ---------- la página ----------

// EditConflict es el choque entre lo que se abrió, lo que hay ahora en el tronco y lo que escribió la persona.
type EditConflict struct {
	Base, Tip         uint64
	Gone              bool       // el archivo ya no existe en la punta (lo borraron o lo movieron)
	Same              bool       // el tronco ya tiene exactamente el texto de la persona
	Merged            bool       // los dos cambios se combinaron sin choques
	Theirs            []DiffLine // lo que cambió el tronco: @base → punta
	TheirsAdded       int
	TheirsRemoved     int
	Yours             []DiffLine // lo que cambió la persona: @base → su texto
	YoursAdded        int
	YoursRemoved      int
	Hidden            int    // líneas de diff que no caben
	Current           string // el archivo en la punta (para copiar de ahí)
	HistoryHref       string
	CurrentTooBigNote bool
}

// EditVM es el editor y la vista previa de cambios.
type EditVM struct {
	Page
	// markMissing avisa en la vista previa de las imágenes del proyecto que aún no existen en el @N.
	markMissing func(tx uint64, html string) string
	Mode        string // editar | crear
	Tab         string // editar | cambios
	Action      string
	RefBase     string // «/organización/proyecto», para las direcciones de la vista previa
	Tip         uint64
	Base        uint64
	Hash        string
	Orig        string
	Path        string
	EOL         string
	Exec        bool
	Mixed       bool
	Content     string
	Motive      string
	Notes       string
	Direct      bool // guardar entra al tronco; si no, crea una propuesta
	Alert       string
	Zone        *ZoneNote
	ZoneUnsure  string // no se pudo saber de alguna ruta: se trata como si hubiera zona
	Diff        []DiffLine
	Added       int
	Removed     int
	Hidden      int
	CellDiff    string // en «Cambios» de un CSV, un TSV o un cuaderno: la comparación por celdas, escrita
	Renamed     bool
	Conflict    *EditConflict
	FileHref    string // el archivo en la punta (vacío si es nuevo)
	CancelHref  string
	// SoleApprover pide confirmar antes de proteger una zona donde solo aprueba una persona (zonas_aviso.go).
	SoleApprover bool
	// SecretPath es la ruta que parece traer una clave: guardar pide marcar que no lo es.
	SecretPath string
}

func (vm EditVM) Heading() string {
	name := vm.Orig
	if name == "" {
		name = vm.Path
	}
	if vm.Mode == "crear" {
		return "Crear un archivo"
	}
	return "Editar " + path.Base(name)
}

func (vm EditVM) SaveLabel() string {
	if vm.Direct {
		return "Guardar en el tronco"
	}
	return "Proponer el cambio"
}

func (vm EditVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// editCrumbs son las migas de las páginas del editor: la carpeta, el archivo y la acción.
func (s *Server) editCrumbs(ref ProjectRef, tip uint64, rel, label string) []Crumb {
	l := codeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	var out []Crumb
	if rel != "" {
		dir := path.Dir(rel)
		if dir != "." && dir != "" {
			out = append(out, s.pathCrumbs(l, dir, true)...)
		}
		out = append(out, Crumb{Label: path.Base(rel), Href: l.File(rel)})
	}
	return append(out, Crumb{Label: label})
}

// editPage arma lo común de las páginas del editor.
func (s *Server) editPage(ctx context.Context, ref ProjectRef, u *store.User, rel, label string) (EditVM, error) {
	title := label
	if rel != "" {
		title = label + " " + path.Base(rel)
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		return EditVM{}, err
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", title, s.editCrumbs(ref, tip, rel, label)...)
	if err != nil {
		return EditVM{}, err
	}
	l := codeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	vm := EditVM{Page: pg, Tab: "editar", Action: ref.Base() + "/editar", RefBase: ref.Base(), Tip: tip, Base: tip, EOL: "lf", Direct: s.canDirect(ctx, u, ref), CancelHref: l.Tree("")}
	vm.markMissing = func(tx uint64, html string) string {
		return s.markMissingImages(ctx, ref.Project, tx, l.rawBase(tx), html)
	}
	if rel != "" {
		vm.FileHref = l.File(rel)
		vm.CancelHref = vm.FileHref
	}
	return vm, nil
}

// editZone da la nota de zona protegida de las rutas que toca el cambio y, si de alguna no se pudo saber, el aviso.
func (s *Server) editZone(ctx context.Context, p store.Project, paths ...string) (note *ZoneNote, unsure string) {
	zones := s.askZones(ctx, p, paths, zoneAskTime)
	return zones.Union(), zones.Unsure("este cambio")
}

// editFromForm devuelve la página con lo que mandó el formulario (para volver a pintarla con un aviso o la vista previa).
func (s *Server) editFromForm(ctx context.Context, ref ProjectRef, u *store.User, f editForm, mode string) (EditVM, error) {
	label := "Editar"
	if mode == "crear" {
		label = "Crear archivo"
	}
	vm, err := s.editPage(ctx, ref, u, f.Orig, label)
	if err != nil {
		return vm, err
	}
	vm.Mode = mode
	vm.Base, vm.Hash, vm.Orig, vm.Path, vm.EOL, vm.Exec = f.Base, f.Hash, f.Orig, f.Path, f.EOL, f.Exec
	vm.Content, vm.Motive, vm.Notes = f.Content, f.Motive, f.Notes
	vm.Renamed = f.Orig != "" && f.Path != "" && f.Path != f.Orig
	if clean, err := checkEditPath(f.Path); err == nil {
		vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, clean, f.Orig)
	} else if f.Orig != "" {
		vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, f.Orig)
	}
	return vm, nil
}

// ---------- abrir ----------

func (s *Server) editGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if !s.can(r.Context(), u, authz.ProjectPropose, ref) {
		s.deny(w, r, ref)
		return false
	}
	if ref.Project.ArchivedAt.Valid {
		s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura. Quien es dueño puede reabrirlo en Ajustes → Avanzado.")
		return false
	}
	if t := s.otroTronco(r, ref.Project, r.PathValue("path")); t != "" {
		detail := "El tronco " + t + " se lee desde la web, pero sus archivos no se editan aquí."
		if s.jigFolders() {
			detail = "El tronco " + t + " se lee desde la web, pero sus archivos se cambian con jig (jig start \"tarea\" --trunk " + t + ")."
		}
		s.fail(w, r, http.StatusNotFound, "La edición solo cubre principal", detail)
		return false
	}
	return true
}

// editFile lee en la punta el archivo de la ruta de la dirección y responde con el motivo si no se puede abrir.
func (s *Server) editFile(w http.ResponseWriter, r *http.Request, ref ProjectRef) (rel string, tip uint64, snap editSnap, ok bool) {
	ctx := r.Context()
	rel, err := checkEditPath(r.PathValue("path"))
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Esa ruta no es válida", err.Error())
		return
	}
	if tip, err = s.editTip(ctx, ref.Project); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if snap, err = s.editSnapshot(ctx, ref.Project.JigdProject, tip, rel); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	l := codeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	switch {
	case !snap.Exists:
		s.fail(w, r, http.StatusNotFound, "Ese archivo no existe en la punta", "Puede que lo borraran o lo movieran. Mira su historia para saber dónde está ahora.")
	case snap.Kind == "dir":
		http.Redirect(w, r, l.Tree(rel), http.StatusSeeOther)
	case snap.Kind == "symlink":
		s.fail(w, r, http.StatusUnprocessableEntity, "Es un enlace simbólico", "El editor web no abre enlaces simbólicos.")
	case snap.TooBig:
		s.fail(w, r, http.StatusUnprocessableEntity, "El archivo es demasiado grande", msgEditTooBig)
	case !snap.Text():
		s.fail(w, r, http.StatusUnprocessableEntity, "No se puede editar como texto", editableText(snap.Content))
	default:
		ok = true
	}
	return
}

func (s *Server) editOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	rel, tip, snap, ok := s.editFile(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	vm, err := s.editPage(ctx, ref, u, rel, "Editar")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Mode = "editar"
	vm.Base, vm.Hash, vm.Orig, vm.Path, vm.Exec = tip, snap.Stamp, rel, rel, snap.Exec
	vm.EOL, vm.Mixed = eolOf(snap.Content)
	vm.Content = toLF(string(snap.Content))
	vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, rel)
	s.render(w, r, http.StatusOK, editorPage(vm))
}

func (s *Server) editCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	dir := strings.Trim(r.PathValue("path"), "/")
	if dir != "" {
		clean, err := cleanPath(dir)
		if err != nil || udiff.ValidPath(clean+"/x") != nil {
			s.fail(w, r, http.StatusNotFound, "Esa carpeta no es válida", "La ruta no puede salirse del proyecto.")
			return
		}
		dir = clean
	}
	vm, err := s.editPage(ctx, ref, u, "", "Crear archivo")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Mode = "crear"
	l := codeLinks{Base: ref.Base(), Tx: vm.Tip, AtTip: true}
	vm.CancelHref = l.Tree(dir)
	if dir != "" {
		vm.Path = dir + "/"
		vm.Crumbs = append([]Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, append(s.pathCrumbs(l, dir, true), Crumb{Label: "Crear archivo"})...)
	}
	if name := r.URL.Query().Get("archivo"); name != "" { // «Nueva carpeta»: la carpeta y su primer archivo ya puestos
		if full, err := checkEditPath(vm.Path + name); err == nil {
			vm.Path = full
		}
	}
	if r.URL.Query().Get("readme") == "1" && vm.Path == "" { // «Añade un README»: con el nombre puesto y las plantillas a elegir
		vm.Path = "README.md"
	}
	// «?plantilla=biblioteca» abre el editor ya con README.md y esa plantilla (nunca pisa nada: es un archivo nuevo).
	if id := r.URL.Query().Get("plantilla"); id != "" {
		f := editForm{Path: vm.Path, Content: vm.Content}
		if applyReadmeTemplate(&f, id, ref.Project.Name) == "" {
			vm.Path, vm.Content = f.Path, f.Content
		}
	}
	// «?plantilla=comunidad-guia»: el texto de partida de un archivo de comunidad, en la ruta que ya trae la dirección.
	if key, ok := strings.CutPrefix(r.URL.Query().Get("plantilla"), "comunidad-"); ok && vm.Content == "" {
		vm.Content, _ = community.StarterText(key, ref.Project.Name)
	}
	s.render(w, r, http.StatusOK, editorPage(vm))
}

// ---------- guardar ----------

// editOutcome es lo que pasó al guardar.
type editOutcome struct {
	Tx       uint64 // entró como @Tx
	Pending  bool   // una zona protegida lo retuvo
	Approval string
	Proposal int    // se creó la propuesta #N
	SinCheck string // por qué entró sin `check` (jigd.Landed.CheckSkipped)
}

// editBaseContent lee el archivo con el que se abrió el editor (en su @N) y comprueba que sea el de la huella del formulario.
func (s *Server) editBaseContent(ctx context.Context, project string, f editForm) ([]byte, error) {
	b, _, err := s.jd.ReadFile(ctx, project, f.Base, f.Orig, maxEditBytes)
	if err != nil {
		if jigd.IsNotFound(err) {
			return nil, editFail(http.StatusUnprocessableEntity, "El archivo no existe en @%d, el cambio con el que lo abriste. Vuelve a abrirlo.", f.Base)
		}
		return nil, err
	}
	if contentHash(b) != f.Hash {
		return nil, editFail(http.StatusUnprocessableEntity, "El formulario no corresponde a @%d de %s. Vuelve a abrir el archivo.", f.Base, f.Orig)
	}
	return b, nil
}

// editPrecheck comprueba, contra @tx, que el archivo sigue siendo el que se abrió y que la ruta nueva está libre.
func (s *Server) editPrecheck(ctx context.Context, project string, tx uint64, f editForm, rel string) error {
	if f.Orig != "" {
		cur, err := s.editSnapshot(ctx, project, tx, f.Orig)
		if err != nil {
			return err
		}
		if !cur.Exists || cur.Kind != "file" || cur.Stamp != f.Hash {
			return &editConflict{Snap: cur, Tip: tx}
		}
	}
	if f.Orig == "" || rel != f.Orig {
		why, err := s.destinoLibre(ctx, project, tx, f.Orig, rel)
		if err != nil {
			return err
		}
		if why != "" {
			return editFail(http.StatusConflict, "%s", why)
		}
	}
	return nil
}

// editSave guarda el cambio: entra al tronco con quien puede land y es una propuesta para quien no o para quien lo pide.
func (s *Server) editSave(ctx context.Context, ref ProjectRef, u store.User, f editForm, rel string) (editOutcome, error) {
	if f.Action != "proponer" && s.canDirect(ctx, &u, ref) {
		return s.editLand(ctx, ref.Project, u, f, rel)
	}
	return s.editPropose(ctx, ref.Project, u, f, rel)
}

// editLand entra el cambio al tronco a nombre de quien edita: un `land` con el archivo dentro, escrito sobre la punta.
func (s *Server) editLand(ctx context.Context, p store.Project, u store.User, f editForm, rel string) (editOutcome, error) {
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle}) // por red, el `land` lo firma quien edita
	at, err := s.editTip(ctx, p)
	if err != nil {
		return editOutcome{}, err
	}
	if err := s.editPrecheck(ctx, p.JigdProject, at, f, rel); err != nil {
		return editOutcome{}, err
	}
	var files []jigd.LandFile
	if f.Orig != "" && f.Orig != rel {
		files = append(files, jigd.LandFile{Path: f.Orig, Delete: true})
	}
	files = append(files, jigd.LandFile{Path: rel, Content: []byte(withEOL(f.Content, f.EOL)), Exec: f.Exec})
	agent, human := s.webIdentity(ctx, u)
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se cierre la pestaña
	defer cancel()
	// `if_unchanged_since`: si alguien toca el archivo entre la comprobación y el land, jig lo rechaza en vez de unir a ciegas.
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: p.JigdProject, Base: at, IfUnchangedSince: at, Files: files,
		Task: editTask(editOp(f, rel), rel, f.Orig), Agent: agent, Human: human, Motive: f.Motive, Notes: editNotes(f)})
	if err != nil {
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == "Conflict" {
			if tip, terr := s.editTip(ctx, p); terr == nil {
				if cerr := s.editPrecheck(ctx, p.JigdProject, tip, f, rel); cerr != nil {
					return editOutcome{}, cerr
				}
			}
		}
		return editOutcome{}, err
	}
	switch {
	case landed.NothingToLand:
		return editOutcome{}, editFail(http.StatusUnprocessableEntity, "jig dice que no hay nada que entrar: el tronco ya tiene exactamente este contenido.")
	case landed.IsPending():
		return editOutcome{Pending: true, Approval: landed.Approval}, nil
	}
	s.registrarAutoria(ctx, p.ID, landed.Tx, u.ID, u.ID)
	return editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped}, nil
}

// editPropose crea una propuesta con el cambio, sobre el @N con que se abrió el archivo.
func (s *Server) editPropose(ctx context.Context, p store.Project, u store.User, f editForm, rel string) (editOutcome, error) {
	var files []proposals.FileInput
	if f.Orig != "" && f.Orig != rel {
		files = append(files, proposals.FileInput{Path: f.Orig, Delete: true})
	}
	files = append(files, proposals.FileInput{Path: rel, Content: []byte(withEOL(f.Content, f.EOL)), Executable: f.Exec})
	pr, err := s.props.Create(ctx, p, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: f.Base, Files: files})
	if err != nil {
		return editOutcome{}, err
	}
	return editOutcome{Proposal: pr.Number}, nil
}

// editConflictVM llena la página con el choque: qué cambió el tronco, qué cambió la persona y el texto con el que seguir.
func (s *Server) editConflictVM(ctx context.Context, ref ProjectRef, vm *EditVM, f editForm, base []byte, c editConflict) {
	cur := toLF(string(c.Snap.Content))
	baseLF := toLF(string(base))
	gone := !c.Snap.Exists || c.Snap.Kind != "file"
	cf := &EditConflict{Base: f.Base, Tip: c.Tip, Gone: gone, HistoryHref: ref.Base() + "/historia/" + escPath(f.Orig)}
	yoursDiff := udiff.Make(ctx, baseLF, f.Content)
	cf.Yours, cf.YoursAdded, cf.YoursRemoved, cf.Hidden = diffOf(ctx, baseLF, f.Content)
	vm.Base = c.Tip
	vm.Content = f.Content
	switch {
	case gone:
		vm.Orig, vm.Hash = "", "" // al guardar se vuelve a crear
		vm.Renamed = false
	case c.Snap.TooBig || editableText(c.Snap.Content) != "":
		cf.Gone = true
		cf.CurrentTooBigNote = true
		vm.Orig, vm.Hash = "", ""
	default:
		cf.Theirs, cf.TheirsAdded, cf.TheirsRemoved, _ = diffOf(ctx, baseLF, cur)
		cf.Current = cur
		cf.Same = cur == f.Content
		switch {
		case !yoursDiff.Compared(): // sin diff no se puede mezclar: se queda el texto de la persona
		case yoursDiff.Text == "":
			cf.Merged, vm.Content = true, cur
		default:
			if merged, err := udiff.Apply(cur, yoursDiff.Text); err == nil {
				cf.Merged, vm.Content = true, merged
			}
		}
		vm.Hash, vm.Exec = c.Snap.Stamp, c.Snap.Exec
		vm.EOL, vm.Mixed = eolOf(c.Snap.Content)
	}
	vm.Conflict = cf
	vm.Tab = "editar"
}

// editFailPage pinta el editor otra vez con un aviso.
func (s *Server) editFailPage(w http.ResponseWriter, r *http.Request, vm EditVM, status int, msg string) {
	vm.Alert, vm.Tab = msg, "editar"
	s.render(w, r, status, editorPage(vm))
}

// writeProblem dice con qué estado y qué frase se cuenta un guardado que no se hizo; ok es false si el fallo no es de los que se
// le explican a la persona en su formulario.
func (s *Server) writeProblem(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, err error) (status int, msg string, ok bool) {
	var (
		ee  *editErr
		ue  *proposals.Error
		mem *tope.MemoryError
	)
	switch {
	case errors.As(err, &mem): // sin sitio en la memoria al proponer
		mem.SetHeader(w.Header())
		return mem.Status(), mem.UserMessage() + " Lo que escribiste sigue aquí.", true
	case errors.As(err, &ee):
		return ee.Status, ee.Msg, true
	case errors.As(err, &ue):
		return limitStatus(w, r, ue, http.StatusUnprocessableEntity), ue.Msg, true
	}
	if msg, status := editJigMessage(err); msg != "" {
		if full := s.noRoom(r.Context(), err, ref.Org.ID, u.ID); full != "" {
			msg = full
		}
		return status, msg, true
	}
	return 0, "", false
}

// editHandleErr responde al fallo de un guardado.
func (s *Server) editHandleErr(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, vm EditVM, f editForm, base []byte, err error) {
	var (
		c   *editConflict
		mem *tope.MemoryError
	)
	if errors.As(err, &mem) { // sin sitio en la memoria al proponer: el editor vuelve con lo escrito
		mem.SetHeader(w.Header())
		s.editFailPage(w, r, vm, mem.Status(), mem.UserMessage()+" Tu texto sigue aquí.")
		return
	}
	if errors.As(err, &c) {
		s.editConflictVM(r.Context(), ref, &vm, f, base, *c)
		s.render(w, r, http.StatusConflict, editorPage(vm))
		return
	}
	if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
		s.editFailPage(w, r, vm, status, msg)
		return
	}
	s.logErr(r, err)
	s.jigdFail(w, r, err)
}

// editDone deja constancia del guardado.
func (s *Server) editDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, f editForm, rel string, out editOutcome) {
	detail := map[string]any{"path": rel}
	if f.Orig != "" && f.Orig != rel {
		detail["from"] = f.Orig
	}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code." + editOp(f, rel), What: "Guardar " + rel, Detail: detail, Flash: "edit-entro", Back: parentDir(rel)})
}

// webChange es un cambio hecho desde la web, para la auditoría y la respuesta.
type webChange struct {
	Action string // code.edit, code.create, code.rename, code.delete_dir…
	What   string // «Guardar a.go», para la página de un cambio retenido
	Detail map[string]any
	Flash  string // aviso cuando entró al tronco
	Back   string // carpeta a la que volver si quedó retenido
}

// webChangeDone deja constancia y responde: a la propuesta, al cambio o a la página que explica que quedó retenido.
func (s *Server) webChangeDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, out editOutcome, c webChange) {
	ctx := r.Context()
	c.Detail["via"] = "land"
	switch {
	case out.Proposal != 0:
		c.Detail["via"], c.Detail["proposal"] = "proposal", out.Proposal
	case out.Pending:
		c.Detail["pending"], c.Detail["approval"] = true, out.Approval
	default:
		c.Detail["tx"] = out.Tx
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: c.Action, ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: c.Detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	// La punta acaba de moverse: sin olvidar el estado guardado, la página del cambio nuevo diría que «todavía no existe».
	s.cache.drop("status:"+jigKey(ref.Project), "refresh:"+jigKey(ref.Project))
	switch {
	case out.Proposal != 0:
		s.setFlash(w, "prop-creada")
		http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(out.Proposal), http.StatusSeeOther)
	case out.Pending:
		if conservado(r) { // no redirige, pero lo escrito ya está entregado
			entered(w, "si")
		}
		pg, err := s.projectPage(ctx, ref, &u, "codigo", "Cambio retenido", Crumb{Label: "Cambio retenido"})
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, editPendingPage(EditDoneVM{Page: pg, Approval: out.Approval, What: c.What,
			ApprovalsHref: ref.Base() + "/aprobaciones", CanApprove: s.can(ctx, &u, authz.ProjectApprove, ref),
			TroncoHref: ref.Base() + "/tronco", BackHref: codeLinks{Base: ref.Base(), AtTip: true}.Tree(c.Back)}))
	default:
		s.setFlash(w, flashAlEntrar(c.Flash, out.SinCheck))
		http.Redirect(w, r, txHref(ref.Base(), out.Tx), http.StatusSeeOther)
	}
}

// EditDoneVM es la página de un cambio que una zona protegida retuvo.
type EditDoneVM struct {
	Page
	Approval      string
	ApprovalsHref string
	CanApprove    bool
	TroncoHref    string
	BackHref      string
	What          string
}

// editPost atiende el formulario del editor: volver a editar, ver los cambios o guardar.
func (s *Server) editPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	f := readEditForm(r)
	// Lo que no cabe no se pinta, sea cual sea la acción: ni se arma la página ni se pregunta a jig.
	if len(f.Content) > maxEditBytes || len(f.Hash) > editHashMax || len(f.Path)+len(f.Orig)+len(f.Motive)+len(f.Notes) > editFieldsMax {
		s.fail(w, r, http.StatusRequestEntityTooLarge, "El cambio es demasiado grande", "El editor web guarda archivos de texto de hasta 1 MiB, con un motivo corto y notas de hasta 20000 caracteres. Vuelve atrás: tu texto sigue en el formulario.")
		return
	}
	mode := "editar"
	if f.Orig == "" {
		mode = "crear"
	}
	template, problem := r.PostFormValue("plantilla"), ""
	if template != "" {
		problem = applyReadmeTemplate(&f, template, ref.Project.Name)
	}
	vm, err := s.editFromForm(ctx, ref, &u, f, mode)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if template != "" {
		if problem != "" {
			s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, problem)
			return
		}
		s.render(w, r, http.StatusOK, editorPage(vm))
		return
	}
	switch f.Action {
	case "editar":
		s.render(w, r, http.StatusOK, editorPage(vm))
		return
	case "vista":
		if live := s.edicion.previewLimiter(); !live.allow(u.ID.String()) {
			s.editFailPage(w, r, vm, http.StatusTooManyRequests, overRate(w, r, live, u.ID.String(), previewTries)+" Tu texto sigue aquí.")
			return
		}
		if !vm.PreviewActive() {
			s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, previewKindsMsg+" Escribe antes la ruta.")
			return
		}
		s.render(w, r, http.StatusOK, editorPage(vm))
		return
	case "cambios", "guardar", "proponer":
	default:
		s.fail(w, r, http.StatusBadRequest, "Acción desconocida", "El formulario no trae una acción válida: vuelve a abrir el editor.")
		return
	}
	saving := f.Action != "cambios"
	direct := vm.Direct && f.Action != "proponer" // entra al tronco; una propuesta guarda el @N de partida y no choca aquí
	save, view := s.edicion.limiters()
	lim, what := view, editViews
	if saving {
		lim, what = save, editSaves
	}
	if !lim.allow(u.ID.String()) {
		s.editFailPage(w, r, vm, http.StatusTooManyRequests, overRate(w, r, lim, u.ID.String(), what)+" Tu texto sigue aquí.")
		return
	}
	rel, msg := checkEditForm(f)
	if msg != "" {
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, msg)
		return
	}
	if saving {
		if msg := checkEditMotive(f, !vm.Direct); msg != "" {
			s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, msg)
			return
		}
	}
	project := ref.Project.JigdProject
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if f.Base > tip {
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, fmt.Sprintf("El @%d con el que abriste el archivo no existe: el tronco va en @%d. Vuelve a abrirlo.", f.Base, tip))
		return
	}
	var orig []byte
	if f.Orig != "" {
		if orig, err = s.editBaseContent(ctx, project, f); err != nil {
			s.editHandleErr(w, r, ref, u, vm, f, nil, err)
			return
		}
	}
	origLF := toLF(string(orig))
	if f.Orig != "" && rel == f.Orig && f.Content == origLF {
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, fmt.Sprintf("No cambiaste nada: el texto y la ruta son los de @%d.", f.Base))
		return
	}
	if direct {
		if err := s.editPrecheck(ctx, project, tip, f, rel); err != nil {
			s.editHandleErr(w, r, ref, u, vm, f, orig, err)
			return
		}
	}
	if !saving {
		vm.Tab = "cambios"
		vm.Diff, vm.Added, vm.Removed, vm.Hidden = diffOf(r.Context(), origLF, f.Content)
		var before []byte // nil: el archivo es nuevo
		if f.Orig != "" {
			before = []byte(origLF)
		}
		vm.CellDiff = editCellDiff(ctx, f.Orig, rel, before, []byte(f.Content))
		s.render(w, r, http.StatusOK, editorPage(vm))
		return
	}
	before := origLF
	if f.Orig != rel { // lo que hoy no es jig.toml no protege nada
		before = ""
	}
	if rel == "jig.toml" && r.PostFormValue("zona_sola") != "1" && addsProtection(before, f.Content) && s.soleApprover(ctx, ref.Project) {
		vm.SoleApprover = true
		s.render(w, r, http.StatusOK, editorPage(vm))
		return
	}
	// Una clave no se guarda ni se propone sin que quien escribe diga que no lo es: lo que entra en la historia no se borra.
	if r.PostFormValue("secreto") != rel {
		var old []byte
		if f.Orig != "" {
			old = []byte(origLF)
		}
		if where := escritura.AddedSecret(rel, old, []byte(f.Content), f.Orig != rel); where != "" {
			vm.SecretPath = rel
			s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, "Todavía no se guardó: esto parece una clave, en "+where+". Si es de verdad, quítala y cámbiala en su proveedor. Si no lo es, marca la casilla de abajo y vuelve a guardar.")
			return
		}
	}
	out, err := s.editSave(ctx, ref, u, f, rel)
	if err != nil {
		s.editHandleErr(w, r, ref, u, vm, f, orig, err)
		return
	}
	s.editDone(w, r, ref, u, f, rel, out)
}
