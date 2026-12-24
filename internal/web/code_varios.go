package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/udiff"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Cambiar varios archivos en un solo cambio desde el navegador (docs/CODIGO.md, «Varios archivos en un cambio»).
//
// Lo no guardado vive en el navegador (web/src/islands/varios.js): aquí no se guarda nada. Cada elemento de la lista es el mismo
// formulario que el del editor de un archivo (editForm) y pasa las mismas comprobaciones; todos entran en un solo `land` (o en una
// sola propuesta) o no entra ninguno.

const (
	variosMax       = 50      // archivos en un cambio
	variosBytes     = 2 << 20 // texto de todos juntos; y lo que se devuelve de las versiones actuales al chocar
	variosOrigBytes = 8 << 20 // versiones originales que se comparan para enseñar los cambios
)

// variosCambio es un archivo de la lista, como lo manda el navegador. Orig vacío: es nuevo. Orig distinto de Path: se mueve.
type variosCambio struct {
	Orig    string `json:"orig"`
	Path    string `json:"ruta"`
	Base    uint64 `json:"base"`
	Hash    string `json:"hash"`
	EOL     string `json:"eol"`
	Exec    bool   `json:"exec"`
	Content string `json:"texto"`
	Delete  bool   `json:"borrar"`
}

func (c variosCambio) form() editForm {
	f := editForm{Base: c.Base, Hash: c.Hash, Orig: strings.TrimSpace(c.Orig), Path: strings.TrimSpace(c.Path), EOL: c.EOL, Exec: c.Exec, Content: vbase.ToLF(c.Content)}
	if f.EOL != "crlf" {
		f.EOL = "lf"
	}
	if c.Delete {
		f.Path, f.Content = f.Orig, ""
	}
	return f
}

type variosItem struct {
	f   editForm
	rel string
	del bool
}

type variosLinea struct {
	Class string `json:"c"`
	Text  string `json:"t"`
}

type variosVista struct {
	Path    string        `json:"ruta"`
	From    string        `json:"desde,omitempty"`
	Op      string        `json:"op"` // crear | editar | mover | borrar
	Same    bool          `json:"igual,omitempty"`
	Added   int           `json:"mas"`
	Removed int           `json:"menos"`
	Hidden  int           `json:"ocultas,omitempty"`
	Lines   []variosLinea `json:"lineas,omitempty"`
}

// variosChoque es un archivo que ya no está como se abrió.
type variosChoque struct {
	Orig      string  `json:"orig"`
	Tip       uint64  `json:"base"`
	Gone      bool    `json:"ya_no,omitempty"`
	Untouched bool    `json:"sin_tocar,omitempty"` // no se había cambiado: el navegador pone la versión de ahora
	Hash      string  `json:"hash,omitempty"`
	EOL       string  `json:"eol,omitempty"`
	Exec      bool    `json:"exec,omitempty"`
	Current   *string `json:"actual,omitempty"`
	Merged    *string `json:"combinado,omitempty"`
}

type variosRespuesta struct {
	Error    string         `json:"error,omitempty"`
	Href     string         `json:"href,omitempty"`
	Files    []variosVista  `json:"archivos,omitempty"`
	Clashes  []variosChoque `json:"choques,omitempty"`
	Zones    []string       `json:"zonas,omitempty"`
	Unsure   string         `json:"zonas_dudosas,omitempty"`
	SoleZone bool           `json:"zona_sola,omitempty"`  // falta confirmar la protección de una zona con una sola persona que aprueba
	Replace  []string       `json:"reemplazar,omitempty"` // falta confirmar que se reemplaza casi todo lo que había en estas rutas
	Secrets  []string       `json:"claves,omitempty"`     // rutas que parecen traer una clave: falta confirmar que no lo son
}

func (s *Server) registerVarios(p *http.ServeMux) {
	const b = "/{org}/{proj}/varios"
	p.HandleFunc("GET "+b, s.project(s.openingProject(s.variosOpen)))
	p.HandleFunc("GET "+b+"/archivo/{path...}", s.project(s.openingProject(s.variosArchivo)))
	p.HandleFunc("POST "+b, s.project(s.openingProject(s.editWriter(s.variosPost))))
}

func variosHref(base, rel string) string {
	if rel == "" {
		return base + "/varios"
	}
	return base + "/varios?archivo=" + url.QueryEscape(rel)
}

func (s *Server) variosOpen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	vm, err := s.editPage(r.Context(), ref, u, "", "Varios archivos")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.VariosPage(vcodigo.VariosVM{Page: vm.Page, RefBase: ref.Base(), Handle: u.Handle, Open: r.URL.Query().Get("archivo"), Tip: vm.Tip, Direct: vm.Direct}))
}

// variosArchivo entrega un archivo de la punta para añadirlo a la lista.
func (s *Server) variosArchivo(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	fail := func(status int, msg string) { s.writeJSON(w, status, map[string]string{"error": msg}) }
	switch {
	case u == nil:
		fail(http.StatusUnauthorized, "Tu sesión se cerró. Entra de nuevo: lo que escribiste sigue en este navegador.")
		return
	case !s.can(ctx, u, authz.ProjectPropose, ref):
		fail(http.StatusForbidden, "No tienes permiso para proponer cambios aquí.")
		return
	case ref.Project.ArchivedAt.Valid:
		fail(http.StatusForbidden, "Un proyecto archivado es de solo lectura.")
		return
	}
	rel, err := vcodigo.CheckEditPath(r.PathValue("path"))
	if err != nil {
		fail(http.StatusUnprocessableEntity, err.Error())
		return
	}
	tip, err := s.editTip(ctx, ref.Project)
	var snap vcodigo.EditSnap
	if err == nil {
		snap, err = s.editSnapshot(ctx, ref.Project.JigdProject, tip, rel)
	}
	if err != nil {
		s.logErr(r, err)
		fail(http.StatusServiceUnavailable, jigd.Plain(err))
		return
	}
	switch {
	case !snap.Exists:
		fail(http.StatusNotFound, "«"+rel+"» no existe en la punta.")
	case snap.Kind != "file":
		fail(http.StatusUnprocessableEntity, "«"+rel+"» no es un archivo.")
	default:
		out := map[string]any{"ruta": rel, "base": tip, "hash": snap.Stamp, "exec": snap.Exec}
		switch {
		case snap.TooBig:
			out["motivo"] = vcodigo.MsgEditTooBig
		case !snap.Text():
			out["motivo"] = vcodigo.EditableText(snap.Content)
		default:
			out["eol"], _ = eolOf(snap.Content)
			out["texto"] = vbase.ToLF(string(snap.Content))
		}
		s.writeJSON(w, http.StatusOK, out)
	}
}

// variosCheck valida lo que no depende de jig.
func variosCheck(list []variosCambio, tip uint64) ([]variosItem, string) {
	if len(list) == 0 {
		return nil, "Añade al menos un archivo al cambio."
	}
	if len(list) > variosMax {
		return nil, fmt.Sprintf("Un cambio desde el navegador admite hasta %d archivos.", variosMax)
	}
	total := 0
	for _, c := range list {
		total += len(c.Content)
	}
	if total > variosBytes {
		return nil, fmt.Sprintf("Los archivos pasan de %s en total. Repártelos en varios cambios.", vbase.HumanSize(variosBytes))
	}
	items := make([]variosItem, 0, len(list))
	seen := map[string]bool{}
	var written []string
	for _, c := range list {
		f := c.form()
		it := variosItem{f: f, del: c.Delete}
		if c.Delete {
			rel, err := vcodigo.CheckEditPath(f.Orig)
			if err != nil || rel != f.Orig || f.Hash == "" || !validHash(f.Hash) || f.Base == 0 {
				return nil, "«" + f.Orig + "»: no se sabe qué versión se borra. Quítalo de la lista y añádelo otra vez."
			}
			it.rel = rel
		} else {
			rel, msg := checkEditForm(f)
			if msg != "" {
				return nil, "«" + f.Path + "»: " + msg
			}
			it.rel = rel
			written = append(written, rel)
		}
		if f.Base > tip {
			return nil, fmt.Sprintf("«%s» se abrió en @%d, que no existe: el tronco va en @%d.", it.rel, f.Base, tip)
		}
		paths := []string{it.rel}
		if f.Orig != "" && f.Orig != it.rel {
			paths = append(paths, f.Orig)
		}
		for _, p := range paths {
			if seen[p] {
				return nil, "«" + p + "» sale dos veces en el cambio."
			}
			seen[p] = true
		}
		items = append(items, it)
	}
	if bad := uploadClashes(written); len(bad) > 0 {
		return nil, "«" + bad[0].Path + "»: " + bad[0].Why
	}
	return items, ""
}

// variosRevisar compara la lista con la punta. Devuelve lo que de verdad cambia algo y, en reply, lo que se enseña y los choques.
// stopped dice que hay un choque sobre algo que la persona cambió: no se puede guardar.
func (s *Server) variosRevisar(ctx context.Context, project string, tip uint64, items []variosItem) (send []variosItem, reply variosRespuesta, stopped bool, err error) {
	origRoom, curRoom, lineRoom := variosOrigBytes, variosBytes, maxDiffLines
	for _, it := range items {
		f := it.f
		var orig []byte
		comparable := true
		switch {
		case it.del:
			var snap vcodigo.EditSnap
			if snap, err = s.editSnapshot(ctx, project, f.Base, f.Orig); err != nil {
				return
			}
			if !snap.Exists || snap.Kind != "file" || snap.Stamp != f.Hash {
				err = editFail(http.StatusUnprocessableEntity, "«%s» no corresponde a @%d. Quítalo de la lista y añádelo otra vez.", f.Orig, f.Base)
				return
			}
			if comparable = snap.Text() && len(snap.Content) <= origRoom; comparable {
				orig = snap.Content
			}
		case f.Orig != "":
			if orig, err = s.editBaseContent(ctx, project, f); err != nil {
				return
			}
		}
		origRoom = max(origRoom-len(orig), 0)
		origLF := vbase.ToLF(string(orig))
		v := variosVista{Path: it.rel, Op: editOp(f, it.rel)}
		switch {
		case it.del:
			v.Op = "borrar"
		case v.Op == "rename":
			v.Op, v.From = "mover", f.Orig
		case v.Op == "create":
			v.Op = "crear"
		default:
			v.Op = "editar"
		}
		v.Same = !it.del && f.Orig == it.rel && f.Content == origLF
		if !v.Same && comparable {
			lines, added, removed, hidden := diffOf(ctx, origLF, f.Content)
			n := min(len(lines), lineRoom)
			lineRoom -= n
			v.Added, v.Removed, v.Hidden = added, removed, hidden+len(lines)-n
			for _, l := range lines[:n] {
				v.Lines = append(v.Lines, variosLinea{Class: l.Class(), Text: l.Sign() + l.Text})
			}
		}
		reply.Files = append(reply.Files, v)

		clash := false
		if f.Orig != "" {
			var cur vcodigo.EditSnap
			if cur, err = s.editSnapshot(ctx, project, tip, f.Orig); err != nil {
				return
			}
			if clash = !cur.Exists || cur.Kind != "file" || cur.Stamp != f.Hash; clash {
				c := variosChoque{Orig: f.Orig, Tip: tip, Gone: !cur.Exists || cur.Kind != "file", Untouched: v.Same}
				if !c.Gone {
					c.Hash, c.Exec = cur.Stamp, cur.Exec
					if cur.Text() && len(cur.Content) <= curRoom {
						curLF := vbase.ToLF(string(cur.Content))
						curRoom -= len(curLF)
						c.EOL, _ = eolOf(cur.Content)
						c.Current = &curLF
						if !it.del && !v.Same && curLF != f.Content {
							d := udiff.Make(ctx, origLF, f.Content)
							if d.Compared() && d.Text != "" {
								if merged, aerr := udiff.Apply(curLF, d.Text); aerr == nil && len(merged) <= curRoom {
									curRoom -= len(merged)
									c.Merged = &merged
								}
							}
						}
					}
				}
				reply.Clashes = append(reply.Clashes, c)
				stopped = stopped || !v.Same
			}
		}
		if v.Same {
			continue
		}
		if !clash && !it.del && f.Orig != it.rel {
			var why string
			if why, err = s.destinoLibre(ctx, project, tip, f.Orig, it.rel); err != nil {
				return
			}
			if why != "" {
				err = editFail(http.StatusConflict, "%s", why)
				return
			}
		}
		send = append(send, it)
	}
	return
}

func variosLandFiles(items []variosItem) []jigd.LandFile {
	var files []jigd.LandFile
	for _, it := range items {
		if it.del || (it.f.Orig != "" && it.f.Orig != it.rel) {
			files = append(files, jigd.LandFile{Path: it.f.Orig, Delete: true})
		}
		if !it.del {
			files = append(files, jigd.LandFile{Path: it.rel, Content: []byte(withEOL(it.f.Content, it.f.EOL)), Exec: it.f.Exec})
		}
	}
	return files
}

// variosSave entra los archivos en un solo cambio, o en una sola propuesta para quien no escribe en el tronco. tip es la punta
// contra la que se acaba de comprobar que nada cambió.
func (s *Server) variosSave(ctx context.Context, p store.Project, u store.User, items []variosItem, tip uint64, direct bool, motive, notes string, replace []string) (editOutcome, error) {
	files := variosLandFiles(items)
	if !direct {
		in := make([]proposals.FileInput, len(files))
		for i, x := range files {
			in[i] = proposals.FileInput{Path: x.Path, Content: x.Content, Delete: x.Delete, Executable: x.Exec}
		}
		pr, err := s.props.Create(ctx, p, u, proposals.Input{Title: motive, Body: notes, BaseTx: tip, Files: in})
		if err != nil {
			return editOutcome{}, err
		}
		return editOutcome{Proposal: pr.Number, Already: pr.AlreadyOpen}, nil
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	agent, human := s.webIdentity(ctx, u)
	ctx, cancel := jigd.Uncut(ctx)
	defer cancel()
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: p.JigdProject, Base: tip, IfUnchangedSince: tip, Files: files,
		Task: "Cambiar " + vbase.Plural(len(items), "archivo", "archivos") + " desde la web", Agent: agent, Human: human, Motive: motive, Notes: editNotes(editForm{Notes: notes}), Replace: replace, ClobberGuard: true})
	switch {
	case err != nil:
		return editOutcome{}, err
	case landed.NothingToLand:
		return editOutcome{}, editFail(http.StatusUnprocessableEntity, "No hay nada que entrar: el tronco ya tiene exactamente esos archivos.")
	case landed.IsPending():
		return editOutcome{Pending: true, Approval: landed.Approval}, nil
	}
	s.registrarAutoria(ctx, p.ID, landed.Tx, u.ID, u.ID)
	return editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped}, nil
}

// variosPost revisa la lista (accion=revisar), la guarda (accion=guardar) o la propone aunque se pueda entrar al tronco
// (accion=proponer). Siempre contesta JSON.
func (s *Server) variosPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	fail := func(status int, msg string) { s.writeJSON(w, status, variosRespuesta{Error: msg}) }
	handle := func(err error) {
		if status, msg, ok := s.writeProblem(w, r, ref, u, err); ok {
			fail(status, msg)
			return
		}
		s.logErr(r, err)
		fail(http.StatusBadGateway, jigd.Plain(err))
	}
	accion := r.PostFormValue("accion")
	saving := accion == "guardar" || accion == "proponer"
	save, view := s.edicion.limiters()
	lim, what := view, vcodigo.EditViews
	if saving {
		lim, what = save, vcodigo.EditSaves
	}
	if !lim.allow(u.ID.String()) {
		fail(http.StatusTooManyRequests, overRate(w, r, lim, u.ID.String(), what)+" Lo que escribiste sigue aquí.")
		return
	}
	var list []variosCambio
	if json.Unmarshal([]byte(r.PostFormValue("cambios")), &list) != nil {
		fail(http.StatusBadRequest, "No se pudo leer la lista de cambios.")
		return
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		handle(err)
		return
	}
	items, msg := variosCheck(list, tip)
	if msg != "" {
		fail(http.StatusUnprocessableEntity, msg)
		return
	}
	can := s.canDirect(ctx, &u, ref)
	direct := can && accion != "proponer"
	motive, notes := strings.TrimSpace(r.PostFormValue("motivo")), strings.TrimSpace(vbase.ToLF(r.PostFormValue("notas")))
	if saving {
		if msg := checkEditMotive(editForm{Motive: motive, Notes: notes}, !can); msg != "" {
			fail(http.StatusUnprocessableEntity, msg)
			return
		}
	}
	send, reply, stopped, err := s.variosRevisar(ctx, ref.Project.JigdProject, tip, items)
	if err != nil {
		handle(err)
		return
	}
	if !saving {
		var paths []string
		for _, it := range send {
			paths = append(paths, it.rel)
			if it.f.Orig != "" && it.f.Orig != it.rel {
				paths = append(paths, it.f.Orig)
			}
		}
		if len(paths) > 0 {
			zones := s.askZones(ctx, ref.Project, paths, zoneAskTime)
			if n := zones.Union(); n != nil {
				reply.Zones = n.Zones
			}
			reply.Unsure = zones.Unsure("este cambio")
		}
		s.writeJSON(w, http.StatusOK, reply)
		return
	}
	if stopped {
		reply.Error = "El tronco cambió archivos de tu lista mientras los editabas. No se guardó nada: decide qué hacer con cada uno."
		s.writeJSON(w, http.StatusConflict, reply)
		return
	}
	if len(send) == 0 {
		fail(http.StatusUnprocessableEntity, "No cambiaste nada.")
		return
	}
	paths, seen, err := s.variosClaves(ctx, ref.Project.JigdProject, send, r.PostFormValue("claves"))
	var refused *escritura.Refusal
	if errors.As(err, &refused) {
		fail(refused.Status, refused.Msg)
		return
	}
	if err != nil {
		handle(err)
		return
	}
	if len(paths) > 0 {
		s.writeJSON(w, http.StatusConflict, variosRespuesta{Secrets: paths,
			Error: "Todavía no se guardó: parece que hay claves en " + strings.Join(seen[:min(len(seen), 5)], "; ") + ". Si son de verdad, quítalas y cámbialas en su proveedor."})
		return
	}
	for _, it := range send {
		before := "" // lo que hoy no es jig.toml no protege nada
		if it.rel == "jig.toml" && it.f.Orig == it.rel {
			b, err := s.editBaseContent(ctx, ref.Project.JigdProject, it.f)
			if err != nil {
				handle(err)
				return
			}
			before = vbase.ToLF(string(b))
		}
		if it.rel == "jig.toml" && !it.del && r.PostFormValue("zona_sola") != "1" && addsProtection(before, it.f.Content) && s.soleApprover(ctx, ref.Project) {
			s.writeJSON(w, http.StatusConflict, variosRespuesta{SoleZone: true,
				Error: "Todavía no se guardó. En este proyecto solo puede aprobar una persona: si proteges esta zona, lo que esa persona o sus agentes escriban en ella no lo podrá aprobar nadie. Para protegerla igual, vuelve a pulsar guardar."})
			return
		}
	}
	replace := r.PostForm["reemplazar"]
	out, err := s.variosSave(ctx, ref.Project, u, send, tip, direct, motive, notes, replace)
	if files, ok := jigd.ClobberOf(err); ok {
		named := make([]string, len(files))
		for i, f := range files {
			named[i] = f.Path
			replace = append(replace, f.Path)
		}
		s.writeJSON(w, http.StatusConflict, variosRespuesta{Replace: replace, SoleZone: r.PostFormValue("zona_sola") == "1",
			Error: "Todavía no se guardó: se quita casi todo lo que había en " + strings.Join(named, ", ") + ". Para reemplazarlo, vuelve a pulsar guardar."})
		return
	}
	if err != nil {
		var je *jigd.Error
		if errors.As(err, &je) && je.Code == "Conflict" {
			fail(http.StatusConflict, "Alguien cambió uno de estos archivos justo ahora. No se guardó nada: pulsa «Ver cambios» para ver cuál.")
			return
		}
		handle(err)
		return
	}
	s.variosDone(w, r, ref, u, send, out)
}

// variosClaves son los archivos de la lista que traen de nuevo algo que parece una clave y no están en confirmed (las rutas,
// como JSON), con dónde está cada cosa, nunca el valor.
func (s *Server) variosClaves(ctx context.Context, project string, items []variosItem, confirmed string) (paths, seen []string, err error) {
	var ok []string
	_ = json.Unmarshal([]byte(confirmed), &ok) // sin lista, nada está confirmado
	rule := reglaclaves.For(ctx, s.jd, project).Confirm(ok...)
	for _, it := range items {
		if it.del {
			continue
		}
		now := []byte(it.f.Content)
		if escritura.AddedSecret(rule, it.rel, nil, now, it.f.Orig != it.rel) == "" {
			continue
		}
		var old []byte
		if it.f.Orig != "" {
			b, err := s.editBaseContent(ctx, project, it.f)
			if err != nil {
				return nil, nil, err
			}
			old = []byte(vbase.ToLF(string(b)))
		}
		if where := escritura.AddedSecret(rule, it.rel, old, now, it.f.Orig != it.rel); where != "" {
			paths, seen = append(paths, it.rel), append(seen, where)
		}
	}
	if no := escritura.Unconfirmable(rule, paths, seen); no != nil {
		return nil, nil, no
	}
	return paths, seen, nil
}

// variosDone deja constancia y dice a dónde ir: al cambio, a la propuesta o a la aprobación que espera.
func (s *Server) variosDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, items []variosItem, out editOutcome) {
	named := make([]string, 0, 20)
	for _, it := range items[:min(len(items), 20)] {
		named = append(named, it.rel)
	}
	detail := map[string]any{"files": len(items), "paths": named, "via": "land"}
	var href string
	switch {
	case out.Proposal != 0:
		detail["via"], detail["proposal"] = "proposal", out.Proposal
		href = ref.Base() + "/propuestas/" + strconv.Itoa(out.Proposal)
		s.setFlash(w, propFlash(out.Already))
	case out.Pending:
		detail["pending"], detail["approval"] = true, out.Approval
		href = ref.Base() + "/aprobaciones"
		s.avisoSet(w, "aviso", "Una zona protegida retuvo el cambio: espera una aprobación ("+out.Approval+"). El tronco sigue como estaba.")
	default:
		detail["tx"] = out.Tx
		href = vbase.TxHref(ref.Base(), out.Tx)
		s.setFlash(w, flashAlEntrar("edit-entro", out.SinCheck))
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "code.multi", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	// La punta acaba de moverse: sin olvidar el estado guardado, la página del cambio nuevo diría que «todavía no existe».
	s.cache.drop("status:"+jigKey(ref.Project), "refresh:"+jigKey(ref.Project))
	s.writeJSON(w, http.StatusOK, variosRespuesta{Href: href})
}
