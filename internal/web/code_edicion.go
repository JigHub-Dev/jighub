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
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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

// codigoEditarES es el contexto de lo que sigue en español: lo que se guarda y los avisos que aún no se traducen al pintar.
var codigoEditarES = idioma.Con(context.Background(), "es")

func init() {
	flashAdd("edit-entro", "ok", textos.CodigoEditarFlashEntro)
	flashAdd("edit-borrado", "ok", textos.CodigoEditarFlashBorrado)
	for k, v := range map[string]idioma.Texto{
		"code.edit": textos.CodigoEditarAudEditar, "code.create": textos.CodigoEditarAudCrear,
		"code.rename": textos.CodigoEditarAudRenombrar, "code.delete": textos.CodigoEditarAudEliminar,
		"code.rename_dir": textos.CodigoEditarAudRenombrarDir, "code.delete_dir": textos.CodigoEditarAudEliminarDir,
		"code.copy": textos.CodigoEditarAudDuplicar, "code.copy_dir": textos.CodigoEditarAudDuplicarDir,
		"code.mode":    textos.CodigoEditarAudPermiso,
		"code.restore": textos.CodigoEditarAudRestaurar, "code.multi": textos.CodigoEditarAudVarios,
		"code.commit":  textos.CodigoEditarAudPorAPI,
		"code.replace": textos.CodigoEditarAudReemplazar,
	} {
		vbase.AuditText(k, v)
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
		e.save = newLimiter(vcodigo.EditSaveMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.view = newLimiter(vcodigo.EditViewMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.live = newLimiter(vcodigo.EditPreviewMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.post = newLimiter(vcodigo.EditPostMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
		e.hue = newLimiter(vcodigo.EditPreviewMax, vcodigo.EditWindow).named(obs.LimiterEdicion)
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

var errEditBusy = errors.New("ya hay formularios grandes en curso") // idioma: no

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
	got, err := tope.Receive(ctx, w, vcodigo.MaxEditBody, body) // entero y sin memoria apartada: quien envía despacio no retiene nada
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
	s.registerParche(p)
}

// editWriter es writer para los formularios del editor, cuyo cuerpo llega a maxEditBody. Antes de leerlo comprueba sesión y
// permiso y el ritmo por persona (valga la acción que valga). Si pesa más que un formulario corriente, pasa por takeBig.
func (s *Server) editWriter(h writeFn) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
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
			refuse(http.StatusTooManyRequests, textos.CodigoEditarMuchosEnvios.T(r.Context()), overRate(w, r, s.edicion.post, up.ID.String(), "envíos del editor"))
			return
		}
		if !subidas.OnlyType(r, "application/x-www-form-urlencoded") {
			refuse(http.StatusUnsupportedMediaType, textos.CodigoEditarFormNoAdmitido.T(r.Context()), textos.CodigoEditarSoloForm.T(r.Context()))
			return
		}
		tooBig := func() {
			obs.CountBodyTooLarge()
			refuse(http.StatusRequestEntityTooLarge, textos.CodigoEditarCambioGrande.T(r.Context()), textos.CodigoEditarPasa8MiB.T(r.Context()))
		}
		var tooLarge *http.MaxBytesError
		r.Body = http.MaxBytesReader(w, body, vcodigo.MaxEditBody)
		if r.ContentLength < 0 || r.ContentLength > vcodigo.EditBigBody {
			read, release, err := s.edicion.takeBig(r.Context(), w, r.Body)
			var busy *tope.MemoryError
			switch {
			case errors.As(err, &busy):
				busy.SetHeader(w.Header())
				refuse(busy.Status(), textos.CodigoEditarNoSeHizo.T(r.Context()), busy.UserMessageIn(r.Context()))
				return
			case errors.Is(err, errEditBusy):
				w.Header().Set("Retry-After", "10")
				refuse(http.StatusServiceUnavailable, textos.CodigoEditarOcupado.T(r.Context()), textos.CodigoEditarOcupadoDetalle.T(r.Context()))
				return
			case errors.As(err, &tooLarge):
				tooBig()
				return
			case err != nil:
				refuse(http.StatusRequestTimeout, textos.CodigoEditarEnvioTardo.T(r.Context()), textos.CodigoEditarEnvioLento.T(r.Context()))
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
					refuse(mem.Status(), textos.CodigoEditarNoSeHizo.T(r.Context()), textos.CodigoEditarVuelveAtras.T(r.Context(), mem.UserMessageIn(r.Context())))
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
			refuse(http.StatusBadRequest, textos.CodigoEditarNoLeiForm.T(r.Context()), textos.CodigoEditarReabreEditor.T(r.Context()))
			return
		}
		// Recibir el formulario pudo tardar: se vuelve a mirar quién es y qué puede, como en la subida de código.
		ref, u, _, gone := s.uploadRecheck(r.Context(), r, ref, false)
		if gone != nil {
			refuse(gone.Status, textos.CodigoEditarNoSeHizo.T(r.Context()), gone.Msg)
			return
		}
		h(w, r, ref, u)
		s.pulseWrite(r, ref)
	}
}

// ---------- el botón en la vista de archivo y de carpeta ----------

// editAccess decide los botones. Solo hay botones con sesión, con `project.propose` y en un proyecto que no esté archivado. En un @N
// que no es la punta se dice que se abra la punta (la edición siempre parte de lo último).
func (s *Server) editAccess(ctx context.Context, ref vbase.ProjectRef, u *store.User, rf vbase.RefInfo, rel string, kind vbase.FileKind, folder bool) vbase.EditAccess {
	if ref.Trunk != "" { // el editor guarda en principal: en otro tronco no hay botones
		return vbase.EditAccess{}
	}
	if u != nil && !ref.Project.ArchivedAt.Valid && vbase.CodeClosed(ctx) {
		return vbase.EditAccess{Closed: true}
	}
	if u == nil || ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectPropose, ref) {
		return vbase.EditAccess{}
	}
	if vbase.ReceiveOnly(ctx) {
		return vbase.EditAccess{ReceiveOnly: true}
	}
	l := vbase.CodeLinks{Base: ref.Base(), Tx: rf.Tip, AtTip: true}
	if rf.Tx != rf.Tip {
		if folder {
			if rel == "" { // el proyecto entero no se restaura de una vez
				return vbase.EditAccess{}
			}
			return vbase.EditAccess{Show: true, Folder: true, TipHref: l.Tree(rel), RestoreHref: vcodigo.RestoreHref(ref.Base(), rel, rf.Tx), Proposes: !s.canDirect(ctx, u, ref)}
		}
		a := vbase.EditAccess{Show: true, TipHref: l.File(rel), Proposes: !s.canDirect(ctx, u, ref)}
		switch kind {
		case vbase.KindText, vbase.KindMarkdown, vbase.KindTable, vbase.KindNotebook, vbase.KindSVG, vbase.KindJSON, vbase.KindGeo, vbase.KindImage, vbase.KindPDF, vbase.KindMedia, vbase.KindSTL, vbase.KindArchive, vbase.KindAPI, vbase.KindBinary:
			a.RestoreHref = vcodigo.RestoreHref(ref.Base(), rel, rf.Tx)
		}
		return a
	}
	a := vbase.EditAccess{Show: true, Editable: true, Proposes: !s.canDirect(ctx, u, ref)}
	switch {
	case folder:
		a.CreateHref = ref.Base() + "/crear/" + vbase.EscPath(rel)
		a.UploadHref = ref.Base() + "/subir/" + vbase.EscPath(rel)
		a.MultiHref = variosHref(ref.Base(), "")
		a.PatchHref = ref.Base() + "/parche"
		a.FolderHref = ref.Base() + "/nueva-carpeta/" + vbase.EscPath(rel)
		if rel != "" {
			a.MoveHref, a.DeleteHref = ref.Base()+"/mover/"+vbase.EscPath(rel), ref.Base()+"/eliminar/"+vbase.EscPath(rel)
			a.CopyHref = ref.Base() + "/duplicar/" + vbase.EscPath(rel)
		}
	default:
		switch kind { // todo lo que es texto, se pinte como código o con un visor (tabla, cuaderno, SVG, JSON, mapa)
		case vbase.KindText, vbase.KindMarkdown, vbase.KindTable, vbase.KindNotebook, vbase.KindSVG, vbase.KindJSON, vbase.KindGeo, vbase.KindAPI:
			a.EditHref = ref.Base() + "/editar/" + vbase.EscPath(rel)
			a.MultiHref = variosHref(ref.Base(), rel)
		}
		if kind != vbase.KindLink {
			a.MoveHref, a.DeleteHref = ref.Base()+"/mover/"+vbase.EscPath(rel), ref.Base()+"/eliminar/"+vbase.EscPath(rel)
			a.CopyHref = ref.Base() + "/duplicar/" + vbase.EscPath(rel)
			a.ModeHref = ref.Base() + "/permiso/" + vbase.EscPath(rel)
		}
	}
	return a
}

// ---------- lo que se lee de jig ----------

func (s *Server) editTip(ctx context.Context, p store.Project) (uint64, error) {
	lr, err := s.jd.Log(ctx, p.JigdProject, 0, 0, 1)
	return lr.Tip, err
}

// editSnapshot lee un archivo (o dice que no existe) en @tx.
func (s *Server) editSnapshot(ctx context.Context, project string, tx uint64, rel string) (vcodigo.EditSnap, error) {
	info, err := s.jd.Cat(ctx, project, tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			return vcodigo.EditSnap{}, nil
		}
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == "InvalidArgument" { // un tramo de la ruta es un archivo
			return vcodigo.EditSnap{}, nil
		}
		return vcodigo.EditSnap{}, err
	}
	snap := vcodigo.EditSnap{Exists: true, Kind: "file", Size: info.Size, Exec: info.Executable || vcodigo.ModeExec(info.Mode)}
	switch {
	case info.Kind == "dir":
		snap.Kind = "dir"
		return snap, nil
	case info.Kind == "symlink" || info.Kind == "link" || info.Target != "":
		snap.Kind = "symlink"
		return snap, nil
	}
	if info.Size > vcodigo.MaxEditBytes {
		snap.TooBig, snap.Stamp = true, "jig:"+info.Hash
		return snap, nil
	}
	b, _, err := s.jd.ReadFile(ctx, project, tx, rel, vcodigo.MaxEditBytes)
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

func editFail(status int, format string, a ...any) error {
	return &vcodigo.EditErr{Msg: fmt.Sprintf(format, a...), Status: status}
}

// editConflict dice que el archivo ya no es el que se abrió. Snap es cómo está ahora en la punta Tip.
type editConflict struct {
	Snap vcodigo.EditSnap
	Tip  uint64
}

func (e *editConflict) Error() string { return "el archivo cambió en el tronco" } // idioma: no

// editJigMessage traduce lo que contesta jig a un land en un texto y un estado. Vacío si no es un caso que se conozca.
func editJigMessage(ctx context.Context, err error) (string, int) {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return "", 0
	}
	if errors.Is(je, authz.ErrDiskFull) {
		return jigd.PlainIn(ctx, err), http.StatusServiceUnavailable
	}
	if msg, ok := filtro.RefusalIn(ctx, err); ok {
		return msg, http.StatusUnprocessableEntity
	}
	status := map[string]int{jigd.CodeOutdated: http.StatusConflict, jigd.CodeClobber: http.StatusConflict, "Conflict": http.StatusConflict, "CheckFailed": http.StatusUnprocessableEntity,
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
	Replace []string // rutas donde se confirmó reemplazar casi todo lo que había
}

func readEditForm(r *http.Request) editForm {
	v := r.PostFormValue
	base, _ := strconv.ParseUint(strings.TrimSpace(v("base")), 10, 64)
	f := editForm{
		Action: v("accion"), Base: base, Hash: strings.TrimSpace(v("hash")), Orig: strings.TrimSpace(v("ruta_orig")), Path: strings.TrimSpace(v("ruta")),
		EOL: v("eol"), Replace: r.PostForm["reemplazar"], Exec: v("ejecutable") == "1", Content: vbase.ToLF(v("contenido")), Motive: strings.TrimSpace(v("motivo")), Notes: strings.TrimSpace(vbase.ToLF(v("notas"))),
	}
	if f.EOL != "crlf" {
		f.EOL = "lf"
	}
	return f
}

// checkEditForm valida lo que no depende de jig. Devuelve la ruta limpia o el texto del problema, en español.
func checkEditForm(f editForm) (string, string) { return checkEditFormIn(codigoEditarES, f) }

// checkEditFormIn es checkEditForm con el problema en el idioma de ctx.
func checkEditFormIn(ctx context.Context, f editForm) (string, string) {
	if f.Orig != "" {
		if _, err := vcodigo.CheckEditPath(f.Orig); err != nil {
			return "", textos.CodigoEditarRutaAbrirMala.T(ctx)
		}
	}
	if !validHash(f.Hash) || (f.Orig != "") != (f.Hash != "") {
		return "", textos.CodigoEditarFaltaVersion.T(ctx)
	}
	if f.Base == 0 {
		return "", textos.CodigoEditarFaltaCambio.T(ctx)
	}
	rel, err := vcodigo.CheckEditPath(f.Path)
	if err != nil {
		return "", idioma.Mensaje(ctx, err)
	}
	if m := vcodigo.EditableTextIn(ctx, []byte(f.Content)); m != "" {
		return "", m
	}
	return rel, ""
}

// checkEditMotive valida el motivo y las notas de un guardado; el problema sale en español.
func checkEditMotive(f editForm, proposes bool) string {
	return checkEditMotiveIn(codigoEditarES, f, proposes)
}

// checkEditMotiveIn es checkEditMotive con el problema en el idioma de ctx.
func checkEditMotiveIn(ctx context.Context, f editForm, proposes bool) string {
	switch {
	case f.Motive == "" && proposes:
		return textos.CodigoEditarEscribeTitulo.T(ctx)
	case f.Motive == "":
		return textos.CodigoEditarEscribeMotivo.T(ctx)
	case len([]rune(f.Motive)) > vcodigo.MaxEditMotive:
		return textos.CodigoEditarMotivoLargo.T(ctx, vcodigo.MaxEditMotive)
	case strings.ContainsAny(f.Motive, "\n\r"):
		return textos.CodigoEditarMotivoUnaLinea.T(ctx)
	case len([]rune(f.Notes)) > vcodigo.MaxEditNotes:
		return textos.CodigoEditarNotasLargas.T(ctx, vcodigo.MaxEditNotes)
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

func editTask(ctx context.Context, op, rel, orig string) string {
	switch op {
	case "create":
		return textos.CodigoEditarTareaCrear.T(ctx, rel)
	case "rename":
		return textos.CodigoEditarTareaRenombrar.T(ctx, orig, rel)
	}
	return textos.CodigoEditarTareaEditar.T(ctx, rel)
}

func editNotes(ctx context.Context, f editForm) string {
	pie := textos.CodigoEditarNotaEditor.T(ctx)
	if f.Notes == "" {
		return pie
	}
	return f.Notes + "\n\n" + pie
}

// ---------- la página ----------

// editCrumbs son las migas de las páginas del editor: la carpeta, el archivo y la acción.
func (s *Server) editCrumbs(ref vbase.ProjectRef, tip uint64, rel, label string) []vbase.Crumb {
	l := vbase.CodeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	var out []vbase.Crumb
	if rel != "" {
		dir := path.Dir(rel)
		if dir != "." && dir != "" {
			out = append(out, s.pathCrumbs(l, dir, true)...)
		}
		out = append(out, vbase.Crumb{Label: path.Base(rel), Href: l.File(rel)})
	}
	return append(out, vbase.Crumb{Label: label})
}

// editPage arma lo común de las páginas del editor.
func (s *Server) editPage(ctx context.Context, ref vbase.ProjectRef, u *store.User, rel, label string) (vcodigo.EditVM, error) {
	title := label
	if rel != "" {
		title = label + " " + path.Base(rel)
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		return vcodigo.EditVM{}, err
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", title, s.editCrumbs(ref, tip, rel, label)...)
	if err != nil {
		return vcodigo.EditVM{}, err
	}
	l := vbase.CodeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	vm := vcodigo.EditVM{Page: pg, Tab: "editar", Action: ref.Base() + "/editar", RefBase: ref.Base(), Tip: tip, Base: tip, EOL: "lf", Direct: s.canDirect(ctx, u, ref), CancelHref: l.Tree("")}
	if u != nil && ref.Trunk == "" && ref.Project.OriginProjectID != nil && vm.Direct {
		if o, org := s.visibleOrigin(ctx, ref.Project, u); o != nil && s.proposeOriginHref(ctx, ref, u, *o, *org) != "" {
			vm.ProposeTo = ui.FullName(org.Slug, o.Slug)
		}
	}
	vm.MarkMissing = func(tx uint64, html string) string {
		return s.markMissingImages(ctx, ref.Project, tx, l.RawBase(tx), html)
	}
	vm.SinEdConfig = func(rel string) []string { return s.foldersWithoutEditorConfig(ctx, ref.Project, l, rel) }
	if rel != "" {
		vm.FileHref = l.File(rel)
		vm.CancelHref = vm.FileHref
	}
	return vm, nil
}

// editZone da la nota de zona protegida de las rutas que toca el cambio y, si de alguna no se pudo saber, el aviso.
func (s *Server) editZone(ctx context.Context, p store.Project, paths ...string) (note *vbase.ZoneNote, unsure string) {
	zones := s.askZones(ctx, p, paths, zoneAskTime)
	return zones.Union(), zones.Unsure("este cambio")
}

// editFromForm devuelve la página con lo que mandó el formulario (para volver a pintarla con un aviso o la vista previa).
func (s *Server) editFromForm(ctx context.Context, ref vbase.ProjectRef, u *store.User, f editForm, mode string) (vcodigo.EditVM, error) {
	label := textos.ComunEditar.T(ctx)
	if mode == "crear" {
		label = textos.CodigoEditarCrearArchivo.T(ctx)
	}
	vm, err := s.editPage(ctx, ref, u, f.Orig, label)
	if err != nil {
		return vm, err
	}
	vm.Mode = mode
	vm.Base, vm.Hash, vm.Orig, vm.Path, vm.EOL, vm.Exec = f.Base, f.Hash, f.Orig, f.Path, f.EOL, f.Exec
	vm.Content, vm.Motive, vm.Notes = f.Content, f.Motive, f.Notes
	vm.Renamed = f.Orig != "" && f.Path != "" && f.Path != f.Orig
	if clean, err := vcodigo.CheckEditPath(f.Path); err == nil {
		vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, clean, f.Orig)
	} else if f.Orig != "" {
		vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, f.Orig)
	}
	return vm, nil
}

// ---------- abrir ----------

func (s *Server) editGate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if !s.can(r.Context(), u, authz.ProjectPropose, ref) {
		s.deny(w, r, ref)
		return false
	}
	if ref.Project.ArchivedAt.Valid {
		s.fail(w, r, http.StatusForbidden, textos.CodigoEditarArchivado.T(r.Context()), textos.CodigoEditarArchivadoDetalle.T(r.Context()))
		return false
	}
	if t := s.otroTronco(r, ref.Project, r.PathValue("path")); t != "" {
		detail := textos.CodigoEditarOtroTronco.T(r.Context(), t)
		if s.jigFolders() {
			detail = textos.CodigoEditarOtroTroncoJig.T(r.Context(), t, t)
		}
		s.fail(w, r, http.StatusNotFound, textos.CodigoEditarSoloPrincipal.T(r.Context()), detail)
		return false
	}
	return true
}

// editFile lee en la punta el archivo de la ruta de la dirección y responde con el motivo si no se puede abrir.
func (s *Server) editFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef) (rel string, tip uint64, snap vcodigo.EditSnap, ok bool) {
	ctx := r.Context()
	rel, err := vcodigo.CheckEditPath(r.PathValue("path"))
	if err != nil {
		s.fail(w, r, http.StatusNotFound, textos.CodigoEditarRutaNoValida.T(ctx), idioma.Mensaje(ctx, err))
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
	l := vbase.CodeLinks{Base: ref.Base(), Tx: tip, AtTip: true}
	switch {
	case !snap.Exists:
		s.fail(w, r, http.StatusNotFound, textos.CodigoEditarNoEnPunta.T(ctx), textos.CodigoEditarBorradoMovido.T(ctx))
	case snap.Kind == "dir":
		http.Redirect(w, r, l.Tree(rel), http.StatusSeeOther)
	case snap.Kind == "symlink":
		s.fail(w, r, http.StatusUnprocessableEntity, textos.CodigoEditarEsEnlace.T(ctx), textos.CodigoEditarNoAbreEnlaces.T(ctx))
	case snap.TooBig:
		s.fail(w, r, http.StatusUnprocessableEntity, textos.CodigoEditarArchivoGrande.T(ctx), textos.CodigoEditarPesaDemasiado.T(ctx))
	case !snap.Text():
		s.fail(w, r, http.StatusUnprocessableEntity, textos.CodigoEditarNoEsTexto.T(ctx), vcodigo.EditableTextIn(ctx, snap.Content))
	default:
		ok = true
	}
	return
}

func (s *Server) editOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	rel, tip, snap, ok := s.editFile(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	vm, err := s.editPage(ctx, ref, u, rel, textos.ComunEditar.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Mode = "editar"
	vm.Base, vm.Hash, vm.Orig, vm.Path, vm.Exec = tip, snap.Stamp, rel, rel, snap.Exec
	vm.EOL, vm.Mixed = eolOf(snap.Content)
	vm.Content = vbase.ToLF(string(snap.Content))
	vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, rel)
	s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
}

func (s *Server) editCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	dir := strings.Trim(r.PathValue("path"), "/")
	if dir != "" {
		clean, err := cleanPath(dir)
		if err != nil || udiff.ValidPath(clean+"/x") != nil {
			s.fail(w, r, http.StatusNotFound, textos.CodigoEditarCarpetaNoValida.T(ctx), textos.CodigoEditarFueraProyecto.T(ctx))
			return
		}
		dir = clean
	}
	vm, err := s.editPage(ctx, ref, u, "", textos.CodigoEditarCrearArchivo.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Mode = "crear"
	l := vbase.CodeLinks{Base: ref.Base(), Tx: vm.Tip, AtTip: true}
	vm.CancelHref = l.Tree(dir)
	if dir != "" {
		vm.Path = dir + "/"
		vm.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, append(s.pathCrumbs(l, dir, true), vbase.Crumb{Label: textos.CodigoEditarCrearArchivo.T(ctx)})...)
	}
	if name := r.URL.Query().Get("archivo"); name != "" { // «Nueva carpeta»: la carpeta y su primer archivo ya puestos
		if full, err := vcodigo.CheckEditPath(vm.Path + name); err == nil {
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
	s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
}

// ---------- guardar ----------

// editOutcome es lo que pasó al guardar.
type editOutcome struct {
	Tx       uint64 // entró como @Tx
	Pending  bool   // una zona protegida lo retuvo
	Approval string
	Proposal int      // se creó la propuesta #N
	Already  bool     // la propuesta ya estaba abierta con esto
	SinCheck string   // por qué entró sin `check` (jigd.Landed.CheckSkipped)
	Warnings []string // avisos con que entró (filtro.Warnings): con ruta, línea y clase
}

// editBaseContent lee el archivo con el que se abrió el editor (en su @N) y comprueba que sea el de la huella del formulario.
func (s *Server) editBaseContent(ctx context.Context, project string, f editForm) ([]byte, error) {
	b, _, err := s.jd.ReadFile(ctx, project, f.Base, f.Orig, vcodigo.MaxEditBytes)
	if err != nil {
		if jigd.IsNotFound(err) {
			return nil, &vcodigo.EditErr{Status: http.StatusUnprocessableEntity, Msg: textos.CodigoEditarNoExisteEn.T(ctx, f.Base)}
		}
		return nil, err
	}
	if contentHash(b) != f.Hash {
		return nil, &vcodigo.EditErr{Status: http.StatusUnprocessableEntity, Msg: textos.CodigoEditarNoCorresponde.T(ctx, f.Base, f.Orig)}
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
func (s *Server) editSave(ctx context.Context, ref vbase.ProjectRef, u store.User, f editForm, rel string) (editOutcome, error) {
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
		Task: editTask(ctx, editOp(f, rel), rel, f.Orig), Agent: agent, Human: human, Motive: f.Motive, Notes: editNotes(ctx, f), Replace: f.Replace, ClobberGuard: true})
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
		return editOutcome{}, &vcodigo.EditErr{Status: http.StatusUnprocessableEntity, Msg: textos.CodigoEditarNadaMismo.T(ctx)}
	case landed.IsPending():
		return editOutcome{Pending: true, Approval: landed.Approval}, nil
	}
	s.registrarAutoria(ctx, p.ID, landed.Tx, u.ID, u.ID)
	return editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped, Warnings: filtro.WarningsIn(ctx, landed.Warnings)}, nil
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
	return editOutcome{Proposal: pr.Number, Already: pr.AlreadyOpen}, nil
}

// editConflictVM llena la página con el choque: qué cambió el tronco, qué cambió la persona y el texto con el que seguir.
func (s *Server) editConflictVM(ctx context.Context, ref vbase.ProjectRef, vm *vcodigo.EditVM, f editForm, base []byte, c editConflict) {
	cur := vbase.ToLF(string(c.Snap.Content))
	baseLF := vbase.ToLF(string(base))
	gone := !c.Snap.Exists || c.Snap.Kind != "file"
	cf := &vcodigo.EditConflict{Base: f.Base, Tip: c.Tip, Gone: gone, HistoryHref: ref.Base() + "/historia/" + vbase.EscPath(f.Orig)}
	yoursDiff := udiff.Make(ctx, baseLF, f.Content)
	cf.Yours, cf.YoursAdded, cf.YoursRemoved, cf.Hidden = diffOf(ctx, baseLF, f.Content)
	vm.Base = c.Tip
	vm.Content = f.Content
	switch {
	case gone:
		vm.Orig, vm.Hash = "", "" // al guardar se vuelve a crear
		vm.Renamed = false
	case c.Snap.TooBig || vcodigo.EditableText(c.Snap.Content) != "":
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
func (s *Server) editFailPage(w http.ResponseWriter, r *http.Request, vm vcodigo.EditVM, status int, msg string) {
	vm.Alert, vm.Tab = msg, "editar"
	s.render(w, r, status, vcodigo.EditorPage(vm))
}

// writeProblem dice con qué estado y qué frase se cuenta un guardado que no se hizo; ok es false si el fallo no es de los que se
// le explican a la persona en su formulario.
func (s *Server) writeProblem(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, err error) (status int, msg string, ok bool) {
	var (
		ee  *vcodigo.EditErr
		ue  *proposals.Error
		mem *tope.MemoryError
	)
	switch {
	case conv.IsHeld(err): // primera contribución: queda en espera o no cabe en la cola
		return http.StatusConflict, heldMessageIn(r.Context(), err), true
	case errors.As(err, &mem): // sin sitio en la memoria al proponer
		mem.SetHeader(w.Header())
		return mem.Status(), textos.CodigoEditarSigueEscrito.T(r.Context(), mem.UserMessageIn(r.Context())), true
	case errors.As(err, &ee):
		return ee.Status, ee.Msg, true
	case errors.As(err, &ue):
		return limitStatus(w, r, ue, http.StatusUnprocessableEntity), ue.Msg, true
	}
	if msg, status := editJigMessage(r.Context(), err); msg != "" {
		if full := s.noRoom(r.Context(), err, ref.Org.ID, u.ID); full != "" {
			msg = full
		}
		return status, msg, true
	}
	return 0, "", false
}

// editHandleErr responde al fallo de un guardado.
func (s *Server) editHandleErr(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, vm vcodigo.EditVM, f editForm, base []byte, err error) {
	var (
		c   *editConflict
		mem *tope.MemoryError
	)
	if errors.As(err, &mem) { // sin sitio en la memoria al proponer: el editor vuelve con lo escrito
		mem.SetHeader(w.Header())
		s.editFailPage(w, r, vm, mem.Status(), textos.CodigoEditarSigueTexto.T(r.Context(), mem.UserMessageIn(r.Context())))
		return
	}
	if errors.As(err, &c) {
		s.editConflictVM(r.Context(), ref, &vm, f, base, *c)
		s.render(w, r, http.StatusConflict, vcodigo.EditorPage(vm))
		return
	}
	if files, ok := jigd.ClobberOf(err); ok {
		vm.Clobber, vm.ZoneConfirmed = files, r.PostFormValue("zona_sola") == "1"
		vm.SecretConfirmed = r.PostFormValue("secreto")
	}
	if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
		s.editFailPage(w, r, vm, status, msg)
		return
	}
	s.logErr(r, err)
	s.jigdFail(w, r, err)
}

// editDone deja constancia del guardado.
func (s *Server) editDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, f editForm, rel string, out editOutcome) {
	detail := map[string]any{"path": rel}
	if f.Orig != "" && f.Orig != rel {
		detail["from"] = f.Orig
	}
	s.webChangeDone(w, r, ref, u, out, webChange{Action: "code." + editOp(f, rel), What: textos.CodigoEditarGuardarQue.T(r.Context(), rel), Detail: detail, Flash: "edit-entro", Back: vcodigo.ParentDir(rel)})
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
func (s *Server) webChangeDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, out editOutcome, c webChange) {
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
		s.setFlash(w, propFlash(out.Already))
		http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(out.Proposal), http.StatusSeeOther)
	case out.Pending:
		if conservado(r) { // no redirige, pero lo escrito ya está entregado
			entered(w, "si")
		}
		pg, err := s.projectPage(ctx, ref, &u, "codigo", textos.CodigoEditarCambioRetenido.T(ctx), vbase.Crumb{Label: textos.CodigoEditarCambioRetenido.T(ctx)})
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, vcodigo.EditPendingPage(vcodigo.EditDoneVM{Page: pg, Approval: out.Approval, What: c.What,
			ApprovalsHref: ref.Base() + "/aprobaciones", CanApprove: s.can(ctx, &u, authz.ProjectApprove, ref),
			TroncoHref: ref.Base() + "/tronco", BackHref: vbase.CodeLinks{Base: ref.Base(), AtTip: true}.Tree(c.Back)}))
	default:
		if len(out.Warnings) > 0 {
			s.avisoSet(w, "aviso", clipFlash(textos.CodigoEditarEntroConAvisos.T(ctx, strings.Join(out.Warnings[:min(len(out.Warnings), 3)], " "))))
		} else {
			s.setFlash(w, flashAlEntrar(c.Flash, out.SinCheck))
		}
		http.Redirect(w, r, vbase.TxHref(ref.Base(), out.Tx), http.StatusSeeOther)
	}
}

// editPost atiende el formulario del editor: volver a editar, ver los cambios o guardar.
func (s *Server) editPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	f := readEditForm(r)
	// Lo que no cabe no se pinta, sea cual sea la acción: ni se arma la página ni se pregunta a jig.
	if len(f.Content) > vcodigo.MaxEditBytes || len(f.Hash) > vcodigo.EditHashMax || len(f.Path)+len(f.Orig)+len(f.Motive)+len(f.Notes) > vcodigo.EditFieldsMax {
		s.fail(w, r, http.StatusRequestEntityTooLarge, textos.CodigoEditarCambioGrande.T(ctx), textos.CodigoEditarTopesDetalle.T(ctx))
		return
	}
	mode := "editar"
	if f.Orig == "" {
		mode = "crear"
	}
	template, problem := r.PostFormValue("plantilla"), ""
	if template != "" {
		problem = applyReadmeTemplateIn(ctx, &f, template, ref.Project.Name)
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
		s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
		return
	}
	switch f.Action {
	case "editar":
		s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
		return
	case "vista":
		if live := s.edicion.previewLimiter(); !live.allow(u.ID.String()) {
			s.editFailPage(w, r, vm, http.StatusTooManyRequests, textos.CodigoEditarSigueTexto.T(ctx, overRate(w, r, live, u.ID.String(), vcodigo.PreviewTries)))
			return
		}
		if !vm.PreviewActive() {
			s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, textos.CodigoEditarVistaEscribeRuta.T(ctx))
			return
		}
		s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
		return
	case "cambios", "guardar", "proponer":
	default:
		s.fail(w, r, http.StatusBadRequest, textos.CodigoEditarAccionRara.T(ctx), textos.CodigoEditarSinAccion.T(ctx))
		return
	}
	saving := f.Action != "cambios"
	direct := vm.Direct && f.Action != "proponer" // entra al tronco; una propuesta guarda el @N de partida y no choca aquí
	save, view := s.edicion.limiters()
	lim, what := view, vcodigo.EditViews
	if saving {
		lim, what = save, vcodigo.EditSaves
	}
	if !lim.allow(u.ID.String()) {
		s.editFailPage(w, r, vm, http.StatusTooManyRequests, textos.CodigoEditarSigueTexto.T(ctx, overRate(w, r, lim, u.ID.String(), what)))
		return
	}
	rel, msg := checkEditFormIn(ctx, f)
	if msg != "" {
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, msg)
		return
	}
	if saving {
		if msg := checkEditMotiveIn(ctx, f, !vm.Direct); msg != "" {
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
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, textos.CodigoEditarNoExisteCambio.T(ctx, f.Base, tip))
		return
	}
	var orig []byte
	if f.Orig != "" {
		if orig, err = s.editBaseContent(ctx, project, f); err != nil {
			s.editHandleErr(w, r, ref, u, vm, f, nil, err)
			return
		}
	}
	origLF := vbase.ToLF(string(orig))
	if f.Orig != "" && rel == f.Orig && f.Content == origLF {
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, textos.CodigoEditarSinCambios.T(ctx, f.Base))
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
		s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
		return
	}
	before := origLF
	if f.Orig != rel { // lo que hoy no es jig.toml no protege nada
		before = ""
	}
	if rel == "jig.toml" && r.PostFormValue("zona_sola") != "1" && addsProtection(before, f.Content) && s.soleApprover(ctx, ref.Project) {
		vm.SoleApprover = true
		s.render(w, r, http.StatusOK, vcodigo.EditorPage(vm))
		return
	}
	// Una clave no se guarda ni se propone sin que quien escribe diga que no lo es: lo que entra en la historia no se borra.
	rule := reglaclaves.For(ctx, s.jd, ref.Project.JigdProject).Confirm(r.PostFormValue("secreto"))
	var old []byte
	if f.Orig != "" {
		old = []byte(origLF)
	}
	if where := escritura.AddedSecret(rule, rel, old, []byte(f.Content), f.Orig != rel); where != "" {
		if no := escritura.Unconfirmable(rule, []string{rel}, []string{where}); no != nil {
			s.editFailPage(w, r, vm, no.Status, no.Msg)
			return
		}
		vm.SecretPath = rel
		s.editFailPage(w, r, vm, http.StatusUnprocessableEntity, textos.CodigoEditarPareceClave.T(ctx, where))
		return
	}
	out, err := s.editSave(ctx, ref, u, f, rel)
	if err != nil {
		s.editHandleErr(w, r, ref, u, vm, f, orig, err)
		return
	}
	s.editDone(w, r, ref, u, f, rel, out)
}
