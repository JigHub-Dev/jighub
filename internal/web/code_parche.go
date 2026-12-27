package web

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Aplicar un parche subido o pegado (docs/CODIGO.md, «Aplicar un parche»): primero se enseña qué cambiaría y después entra al
// tronco o queda como propuesta, por donde entra todo lo que se escribe (saveRequest). El parche es contenido ajeno: se
// resuelve en el servidor (escritura.FromPatch) y lo que se enseña va siempre como texto.

const (
	patchFormMax   = 8 << 20 // el parche va en base64 de la vista previa a la confirmación
	patchShownMax  = 6000    // líneas de diff que se pintan en total
	patchFormField = "parche64"
)

func init() {
	vbase.AuditText("code.patch", textos.CodigoEditarAudParche)
}

func (s *Server) registerParche(p *http.ServeMux) {
	const b = "/{org}/{proj}/parche"
	p.HandleFunc("GET "+b, s.project(s.openingProject(s.patchOpen)))
	p.HandleFunc("POST "+b, s.project(s.openingProject(s.writerBody(authz.ProjectPropose, patchFormMax, true, s.patchPost))))
}

func (s *Server) patchView(r *http.Request, ref vbase.ProjectRef, u *store.User) (vcodigo.PatchVM, error) {
	vm, err := s.editPage(r.Context(), ref, u, "", textos.CodigoEditarUnParche.T(r.Context()))
	if err != nil {
		return vcodigo.PatchVM{}, err
	}
	return vcodigo.PatchVM{Page: vm.Page, Action: ref.Base() + "/parche", RefBase: ref.Base(), Direct: vm.Direct}, nil
}

// patchHrefs son, para quien puede proponer, la dirección de la que la isla del diff de @tx saca el parche de un archivo o de
// un tramo: en principal, para deshacerlo; en otro tronco, para traerlo a principal.
func (s *Server) patchHrefs(r *http.Request, ref vbase.ProjectRef, u *store.User, tx uint64) (undo, bring string) {
	if u == nil || tx <= 1 || ref.Project.ArchivedAt.Valid || !s.can(r.Context(), u, authz.ProjectPropose, ref) {
		return "", ""
	}
	trunk := s.otroTronco(r, ref.Project)
	if trunk == "" {
		trunk = ref.Trunk
	}
	change := "@" + strconv.FormatUint(tx, 10)
	if trunk == "" || trunk == jigd.Principal {
		return ref.Base() + "/parche?cambio=" + vcodigo.EscQuery(change), ""
	}
	return "", ref.Base() + "/parche?cambio=" + vcodigo.EscQuery(trunk+change)
}

// patchOpen enseña el formulario. Con ?cambio=&archivo= (&linea=, &lado=antes) llega con el parche ya armado y su vista
// previa: el de deshacer ese archivo o tramo de principal o, si el cambio es de otro tronco, el de traerlo.
func (s *Server) patchOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	vm, err := s.patchView(r, ref, u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if r.URL.Query().Get("cambio") != "" {
		s.patchFromChange(w, r, ref, *u, vm)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.PatchPage(vm))
}

func (s *Server) patchFromChange(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, vm vcodigo.PatchVM) {
	q := r.URL.Query()
	trunk, tx, tip, ok := parseTxRef(q.Get("cambio"), "")
	rel, err := cleanPath(q.Get("archivo"))
	if !ok || tip || err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	line, _ := strconv.Atoi(q.Get("linea"))
	from, _, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	from, release, err := tope.Heavy.Reserve(from, compareMemory) // el diff entero, como al descargarlo
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	d, err := s.jd.DiffAll(from, ref.Project.JigdProject, tx)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	files, err := udiff.Select(d.Files, rel, line, q.Get("lado") == "antes", trunk == "")
	if err == nil && len(files) == 0 {
		err = idioma.NuevoError(textos.CodigoEditarNoTocaArchivo)
	}
	if err != nil {
		vm.Alert = textos.CodigoEditarNoArmoParche.T(r.Context(), idioma.Mensaje(r.Context(), err))
		s.render(w, r, http.StatusUnprocessableEntity, vcodigo.PatchPage(vm))
		return
	}
	patch := string(udiff.GitPatch(files))
	vm.Packed = base64.StdEncoding.EncodeToString([]byte(patch))
	change := "@" + strconv.FormatUint(tx, 10)
	name := rel
	if len(name) > 150 {
		name = path.Base(rel)
	}
	if vm.Motive = textos.CodigoEditarDeshacerEn.T(r.Context(), name, change); trunk != "" {
		vm.Motive = textos.CodigoEditarTraerDe.T(r.Context(), trunk, change, name)
	}
	svc := escritura.Service{JD: s.jd, Q: s.q, Space: s.space, Props: s.props}
	pd, err := svc.FromPatch(r.Context(), ref.Project, patch, 0, nil)
	if err != nil {
		s.patchFail(w, r, ref, u, vm, err)
		return
	}
	s.patchPreview(r, ref, &vm, pd)
	s.render(w, r, http.StatusOK, vcodigo.PatchPage(vm))
}

// formPatch es el parche que mandó el formulario: el ya recibido, el del archivo o el pegado.
func formPatch(r *http.Request) (string, string) {
	if v := r.PostFormValue(patchFormField); v != "" {
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return "", textos.CodigoEditarNoLeiParche.T(r.Context())
		}
		return string(b), ""
	}
	typed := r.PostFormValue("parche")
	var file []byte
	if f, _, err := r.FormFile("archivo"); err == nil {
		defer f.Close()
		if file, err = io.ReadAll(io.LimitReader(f, escritura.MaxPatch+1)); err != nil {
			return "", textos.CodigoEditarNoLeiArchivo.T(r.Context())
		}
	}
	switch {
	case len(file) > 0 && strings.TrimSpace(typed) != "":
		return "", textos.CodigoEditarUnoDeDos.T(r.Context())
	case len(file) > 0:
		return string(file), ""
	case strings.TrimSpace(typed) != "": // el navegador manda CRLF; y al pegar se suele perder el último salto
		return strings.TrimSuffix(vbase.ToLF(typed), "\n") + "\n", ""
	}
	return "", textos.CodigoEditarPegaOElige.T(r.Context())
}

func (s *Server) patchPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.editGate(w, r, ref, &u) {
		return
	}
	ctx := r.Context()
	accion := r.PostFormValue("accion")
	applying := accion == "aplicar" || accion == "proponer"
	save, view := s.edicion.limiters()
	lim, what := view, vcodigo.EditViews
	if applying {
		lim, what = save, vcodigo.EditSaves
	}
	if !lim.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, textos.CodigoEditarMuchosEnvios.T(ctx), overRate(w, r, lim, u.ID.String(), what))
		return
	}
	vm, err := s.patchView(r, ref, &u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Motive, vm.Notes = strings.TrimSpace(r.PostFormValue("motivo")), vbase.ToLF(r.PostFormValue("notas"))
	vm.Allowed = r.PostForm["secreto"]
	patch, msg := formPatch(r)
	if msg != "" {
		vm.Alert, vm.Text = msg, r.PostFormValue("parche")
		s.render(w, r, http.StatusUnprocessableEntity, vcodigo.PatchPage(vm))
		return
	}
	vm.Packed = base64.StdEncoding.EncodeToString([]byte(patch))

	var base uint64
	if applying {
		base, _ = strconv.ParseUint(r.PostFormValue("base"), 10, 64) // el de la vista previa: lo cambiado después es un choque
	}
	svc := escritura.Service{JD: s.jd, Q: s.q, Space: s.space, Props: s.props}
	pd, err := svc.FromPatch(ctx, ref.Project, patch, base, vm.Allowed)
	if err != nil {
		s.patchFail(w, r, ref, u, vm, err)
		return
	}
	if !applying {
		s.patchPreview(r, ref, &vm, pd)
		s.render(w, r, http.StatusOK, vcodigo.PatchPage(vm))
		return
	}

	direct := s.canDirect(ctx, &u, ref) && accion != "proponer"
	limits, err := s.restoreLimits(ctx, direct)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	req := pd.Request(patch, vm.Motive, strings.TrimSpace(vm.Notes))
	req.Task, req.Origin = textos.CodigoEditarTareaParche.T(r.Context()), textos.CodigoEditarNotaParche.T(r.Context())
	res, err := s.saveRequest(ctx, ref, u, req, limits, direct)
	if err != nil {
		if errors.As(err, new(*escritura.Refusal)) { // lo escrito se conserva con su vista previa
			s.patchPreview(r, ref, &vm, pd)
		}
		s.patchFail(w, r, ref, u, vm, err)
		return
	}
	s.webChangeDone(w, r, ref, u, editOutcome{Tx: res.Tx, Pending: res.Pending, Approval: res.Approval, Proposal: res.Proposal, Already: res.AlreadyOpen, SinCheck: res.CheckSkipped},
		webChange{Action: "code.patch", What: req.Motive, Detail: map[string]any{"files": len(req.Changes)}, Flash: "edit-entro"})
}

// patchPreview pone en la página cómo quedaría cada archivo.
func (s *Server) patchPreview(r *http.Request, ref vbase.ProjectRef, vm *vcodigo.PatchVM, pd escritura.Patched) {
	vm.Previewed, vm.Base, vm.Files = true, pd.Base, nil
	left := patchShownMax
	for _, f := range pd.Files {
		row := vcodigo.PatchFile{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed}
		if left > 0 {
			row.Diff, row.Hidden = diffLines(f.Diff)
			if len(row.Diff) > left {
				row.Diff, row.Hidden = row.Diff[:left], row.Hidden+len(row.Diff)-left
			}
			left -= len(row.Diff)
		} else {
			row.Omitted = f.Diff != ""
		}
		vm.Files = append(vm.Files, row)
	}
	zones := s.askZones(r.Context(), ref.Project, pd.Paths(), zoneAskTime)
	vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure("este cambio")
}

// patchFail vuelve a pintar el formulario con el porqué; lo que se mandó sigue en él.
func (s *Server) patchFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, vm vcodigo.PatchVM, err error) {
	var (
		no   *escritura.Refusal
		full *quota.Exceeded
		ue   *proposals.Error
	)
	status := 0
	switch {
	case errors.As(err, &no):
		status, vm.Alert = no.Status, no.MsgIn(r.Context())
		for _, p := range no.ProblemsIn(r.Context()) {
			vm.Problems = append(vm.Problems, p.Path+": "+p.Why)
		}
		for _, c := range no.Conflicts {
			vm.Problems = append(vm.Problems, c.Path+": "+c.WhyIn(r.Context()))
		}
		if no.Code == "possible_secret" {
			vm.Secrets = no.Paths
		}
		if len(no.Conflicts) > 0 { // la vista previa ya no vale
			vm.Previewed, vm.Files, vm.Base = false, nil, 0
		}
	case errors.As(err, &full):
		status, vm.Alert = http.StatusRequestEntityTooLarge, textos.CodigoEditarNadaEscrito.T(r.Context(), idioma.Mensaje(r.Context(), full))
	case errors.As(err, &ue):
		status, vm.Alert = limitStatus(w, r, ue, http.StatusUnprocessableEntity), ue.Msg
	default:
		st, msg, ok := s.writeProblem(w, r, ref, u, err)
		if !ok {
			s.logErr(r, err)
			st, msg = http.StatusBadGateway, jigd.PlainIn(r.Context(), err)
		}
		status, vm.Alert = st, msg
	}
	if typed := r.PostFormValue("parche"); typed != "" && !vm.Previewed { // lo pegado vuelve al cuadro, para corregirlo
		vm.Text, vm.Packed = typed, ""
	}
	// Con htmx, un 4xx que no sea 422 no pinta la página (web/src/js/htmx.js) y no se verían el porqué ni los choques.
	if r.Header.Get("HX-Request") != "" {
		if status < http.StatusInternalServerError {
			status = http.StatusUnprocessableEntity
			w.Header().Del(noticeHeader) // con aviso, envio.js tampoco la pintaría
		} else {
			setNotice(w, r, vm.Alert)
		}
	}
	s.render(w, r, status, vcodigo.PatchPage(vm))
}
