package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func init() {
	for k, v := range map[string][2]string{
		"version-creada":    {"ok", "Versión guardada."},
		"version-publicada": {"ok", "Versión publicada: su marcador fijo ya apunta a ese cambio y los archivos se están preparando."},
		"version-editada":   {"ok", "Versión actualizada."},
		"version-borrada":   {"ok", "Borrador borrado."},
		"version-archivos":  {"ok", "Preparando los archivos de la versión."},
	} {
		flashTexts[k] = v
	}
}

func (s *Server) registerVersiones(p *http.ServeMux) {
	const v = "/{org}/{proj}/versiones"
	p.HandleFunc("GET "+v, s.project(s.relList))
	p.HandleFunc("GET "+v+"/nueva", s.project(s.relNew))
	p.HandleFunc("POST "+v, s.project(s.writer(authz.ProjectLand, s.relCreate)))
	p.HandleFunc("GET "+v+"/comparar", s.project(s.relCompare))
	p.HandleFunc("GET "+v+"/{tag}", s.project(s.relPage))
	p.HandleFunc("POST "+v+"/{tag}/editar", s.project(s.writer(authz.ProjectLand, s.relEdit)))
	p.HandleFunc("POST "+v+"/{tag}/publicar", s.project(s.writer(authz.ProjectLand, s.relPublish)))
	p.HandleFunc("POST "+v+"/{tag}/programar", s.project(s.writer(authz.ProjectLand, s.relSchedule))) // versiones_programar.go
	p.HandleFunc("POST "+v+"/{tag}/borrar", s.project(s.writer(authz.ProjectLand, s.relDelete)))
	p.HandleFunc("POST "+v+"/{tag}/retirar", s.project(s.writer(authz.ProjectLand, s.relWithdraw))) // versiones_retirar.go
	p.HandleFunc("POST "+v+"/{tag}/archivos", s.project(s.writer(authz.ProjectLand, s.relBuild)))
	p.HandleFunc("GET "+v+"/{tag}/descargar/{name}", sinCopia(s.projectBearer(s.relDownload)))
	s.registerAdjuntos(p)
	s.registerVersionDiscusion(p)
}

// relMtime es la fecha fija de los archivos de una versión: cuando entró su @N (así el empaquetado es reproducible).
func (s *Server) relMtime(ctx context.Context, p store.Project, tx uint64) time.Time {
	if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); err == nil && rec.LandedAt.Valid {
		return rec.LandedAt.Time.UTC().Truncate(time.Second)
	}
	return time.Unix(0, 0).UTC()
}

// ---------- lista ----------

// RelRow es una versión en la lista.
type RelRow struct {
	R           releases.Release
	Assets      []releases.Asset
	Attachments []releases.Attachment
	Latest      bool // la última versión (publicada y no preliminar)
	// Changes y Tasks: cuántos cambios y tareas resume (R no trae el resumen).
	Changes, Tasks int
	Href           string
	Notes          string // HTML corto de las notas escritas
}

// RelListVM es la lista de versiones.
type RelListVM struct {
	Page
	Base    string
	Items   []RelRow
	CanLand bool
	Order   string // "nuevas" (por defecto) | "antiguas"
	// Prev y Next llevan a las páginas vecinas; vacíos, no hay.
	Prev, Next string
}

const relPerPage = 20

// relPageHref es la página page de la lista en ese orden.
func relPageHref(base, order string, page int) string {
	q := url.Values{}
	if order == "antiguas" {
		q.Set("orden", order)
	}
	if page > 1 {
		q.Set("pagina", strconv.Itoa(page))
	}
	if len(q) == 0 {
		return base
	}
	return base + "?" + q.Encode()
}

func (s *Server) relList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "versiones", "Versiones", Crumb{Label: "Versiones"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := RelListVM{Page: pg, Base: ref.Base() + "/versiones", CanLand: s.can(ctx, u, authz.ProjectLand, ref)}
	vm.Order = "nuevas"
	if r.URL.Query().Get("orden") == "antiguas" {
		vm.Order = "antiguas"
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	page = min(max(page, 1), 100000)
	rels, err := s.rels.Page(ctx, ref.Project.ID, vm.CanLand, vm.Order == "antiguas", (page-1)*relPerPage, relPerPage+1)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las versiones", err.Error())
		return
	}
	if len(rels) == 0 && page > 1 {
		http.Redirect(w, r, relPageHref(vm.Base, vm.Order, 1), http.StatusFound)
		return
	}
	if page > 1 {
		vm.Prev = relPageHref(vm.Base, vm.Order, page-1)
	}
	if len(rels) > relPerPage {
		rels, vm.Next = rels[:relPerPage], relPageHref(vm.Base, vm.Order, page+1)
	}
	latest, _ := s.rels.Latest(ctx, ref.Project.ID)
	for _, rel := range rels {
		row := RelRow{R: rel.Release, Changes: rel.Changes, Tasks: rel.Tasks, Href: vm.Base + "/" + rel.Tag, Latest: latest != nil && latest.ID == rel.ID}
		row.Assets, _ = s.rels.Assets(ctx, rel.ID)
		row.Attachments, _ = s.rels.Attachments(ctx, rel.ID)
		vm.Items = append(vm.Items, row)
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, relListView(vm))
}

// ---------- formulario ----------

// RelFormVM es el formulario de una versión nueva.
type RelFormVM struct {
	Page
	Base              string
	Tag, Title, Notes string
	Tx                string
	Pre               bool
	// Trunk es el tronco del que sale (vacío: principal) y Trunks los de versiones, los cerrados al final.
	Trunk            string
	Trunks           []jigd.TrunkInfo
	Alert            string
	Tip, Green, Full uint64
	PrevTag          string
	Tags             []string // las publicadas, más nuevas primero
	Since            string   // desde cuál generar las notas; vacío: la anterior
	Notice           string   // lo que dijo «Generar notas»
	// AutoNotes es la huella (textHash) del borrador que puso jighub en las notas, y AutoTx el @N hasta el que llega. Vacíos:
	// las notas son de quien escribe.
	AutoNotes, AutoTx string
	// AutoTag es el número que propuso jighub para la etiqueta, AutoTagFor hasta dónde contó y Next por qué (solo cuando se
	// acaba de calcular).
	AutoTag, AutoTagFor string
	Next                releases.NextVersion
	// CanAnnounce ofrece abrir la discusión al publicar y Announce es la casilla marcada (versiones_discusion.go).
	CanAnnounce, Announce bool
}

func (s *Server) relFormVM(ctx context.Context, ref ProjectRef, u *store.User) (RelFormVM, error) {
	pg, err := s.projectPage(ctx, ref, u, "versiones", "Nueva versión", Crumb{Label: "Versiones", Href: ref.Base() + "/versiones"}, Crumb{Label: "Nueva"})
	if err != nil {
		return RelFormVM{}, err
	}
	vm := RelFormVM{Page: pg, Base: ref.Base() + "/versiones", Tip: pg.Status.Tip, Green: pg.Status.Green, Full: pg.Status.GreenFull}
	vm.CanAnnounce = s.canAnnounce(ctx, u, ref)
	vm.Trunks = s.relTrunks(ctx, ref.Project)
	vm.Tx = strconv.FormatUint(vm.Tip, 10)
	switch {
	case vm.Full > 0:
		vm.Tx = strconv.FormatUint(vm.Full, 10)
	case vm.Green > 0:
		vm.Tx = strconv.FormatUint(vm.Green, 10)
	}
	if rels, err := s.rels.Heads(ctx, ref.Project.ID, false); err == nil {
		for _, r := range rels {
			vm.Tags = append(vm.Tags, r.Tag)
		}
		if len(rels) > 0 {
			vm.PrevTag = rels[0].Tag
		}
	}
	return vm, nil
}

// trunkTip es la punta de un tronco de versión de los que ofrece el formulario (0 si no está).
func (vm RelFormVM) trunkTip(name string) uint64 {
	for _, t := range vm.Trunks {
		if t.Name == name {
			return t.Tip
		}
	}
	return 0
}

// relTrunks son los troncos de versión, los abiertos primero y por nombre: de uno cerrado también se publica (su último arreglo).
// Sin contestación de jig no se ofrece ninguno.
func (s *Server) relTrunks(ctx context.Context, p store.Project) []jigd.TrunkInfo {
	all, err := s.trunks.Infos(ctx, p)
	if err != nil {
		return nil
	}
	var out []jigd.TrunkInfo
	for name, t := range all {
		if name != trunks.Principal && trunks.ProposalOf(name) == 0 {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b jigd.TrunkInfo) int {
		if a.IsClosed() != b.IsClosed() {
			if a.IsClosed() {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func (s *Server) relNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.can(ctx, u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	vm, err := s.relFormVM(ctx, ref, u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if name := r.URL.Query().Get("tronco"); vm.trunkTip(name) > 0 {
		vm.Trunk, vm.Tx = name, strconv.FormatUint(vm.trunkTip(name), 10)
	}
	if t := r.URL.Query().Get("cambio"); t != "" {
		vm.Tx = strings.TrimPrefix(t, "@")
	}
	tip := vm.Tip
	if vm.Trunk != "" {
		tip = vm.trunkTip(vm.Trunk)
	}
	if tx, ok := s.txFromForm(vm.Tx, tip); ok { // las notas vienen ya escritas; no se guarda nada
		s.refreshInline(ctx, ref.Project, vm.Tip)
		s.relWrite(r, ref, &vm, tx)
		vm.Alert = "" // si no se pudieron escribir, quedan vacías: el fallo ya quedó apuntado
		s.relSuggest(r, ref, &vm, tx)
	}
	s.render(w, r, http.StatusOK, relFormView(vm))
}

// relWrite pone en las notas del formulario, que están vacías o traen un borrador sin tocar, el que sale hasta tx. Si no se
// puede escribir, lo que había se queda y vm.Alert dice por qué.
func (s *Server) relWrite(r *http.Request, ref ProjectRef, vm *RelFormVM, tx uint64) {
	notes, notice, alert := s.relGenerate(r, ref, releases.NotesRequest{Tx: tx, Trunk: vm.Trunk, Tip: vm.Tip, Since: vm.Since}, "")
	if vm.Alert = alert; alert != "" {
		return
	}
	vm.Notes, vm.Notice, vm.AutoNotes, vm.AutoTx = notes, notice, "", ""
	if notes != "" {
		vm.AutoNotes, vm.AutoTx = textHash(notes), relAutoKey(vm.Trunk, tx)
	}
}

func (s *Server) relCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	vm, err := s.relFormVM(ctx, ref, &u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	suggested := vm.Tx // el @N de principal que se ofrece de entrada
	vm.Tag, vm.Title, vm.Notes = strings.TrimSpace(strings.TrimPrefix(r.FormValue("etiqueta"), "@")), strings.TrimSpace(r.FormValue("titulo")), r.FormValue("notas")
	vm.Tx, vm.Pre = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.FormValue("cambio")), "@")), r.FormValue("preliminar") == "1"
	publish := r.FormValue("accion") == "publicar"
	vm.Announce = r.FormValue("discusion") == "1"
	vm.Since = r.FormValue("desde")
	vm.AutoNotes, vm.AutoTx = r.FormValue("notas_auto"), r.FormValue("cambio_auto")
	untouched := vm.AutoNotes != "" && textHash(vm.Notes) == vm.AutoNotes
	if !untouched {
		vm.AutoNotes, vm.AutoTx = "", ""
	}
	if vm.Trunk = r.FormValue("tronco"); vm.Trunk == trunks.Principal {
		vm.Trunk = ""
	}
	// Quien cambia de tronco y deja el número como estaba no habla de ese número: va la punta del que elige.
	switched := r.Form.Has("tronco_dado") && r.FormValue("tronco_dado") != vm.Trunk && r.FormValue("cambio") == r.FormValue("cambio_dado")
	tip := vm.Tip
	if vm.Trunk != "" {
		tip = vm.trunkTip(vm.Trunk)
		if vm.Tx = strings.TrimPrefix(vm.Tx, vm.Trunk+"@"); switched {
			vm.Tx = ""
		}
	} else if switched {
		vm.Tx = suggested
	}
	tx, ok := s.txFromForm(vm.Tx, tip)
	if !ok {
		vm.Alert = "El cambio de la versión debe ser un @N que exista (el último es " + releases.TxRef(vm.Trunk, tip) + ")."
		if vm.Trunk != "" && tip == 0 {
			vm.Alert = "No hay un tronco de versión «" + vm.Trunk + "»."
		}
		s.render(w, r, http.StatusUnprocessableEntity, relFormView(vm))
		return
	}
	if vm.Trunk != "" {
		vm.Tx = strconv.FormatUint(tx, 10)
	}
	s.refreshInline(ctx, ref.Project, vm.Tip)
	// El número propuesto para otro @N se vuelve a calcular; el escrito a mano no se toca.
	vm.AutoTag, vm.AutoTagFor = r.FormValue("etiqueta_auto"), r.FormValue("etiqueta_auto_para")
	oldTag, stale := vm.Tag, vm.staleTag(tx)
	if stale || (r.FormValue("accion") == "generar" && vm.Tag == "") {
		s.relSuggest(r, ref, &vm, tx)
	}
	retagged := stale && vm.Tag != oldTag
	if r.FormValue("accion") == "generar" {
		status := http.StatusOK
		if untouched { // un borrador sin tocar se sustituye: añadir detrás lo repetiría
			s.relWrite(r, ref, &vm, tx)
		} else {
			vm.Notes, vm.Notice, vm.Alert = s.relGenerate(r, ref, releases.NotesRequest{Tx: tx, Trunk: vm.Trunk, Tip: vm.Tip, Since: vm.Since}, vm.Notes)
		}
		if vm.Alert != "" {
			status = http.StatusUnprocessableEntity
		}
		s.render(w, r, status, relFormView(vm))
		return
	}
	// Cambió el @N y las notas son el borrador de otro: se vuelven a escribir y se enseñan antes de guardar o publicar nada.
	if untouched && vm.AutoTx != relAutoKey(vm.Trunk, tx) {
		s.relWrite(r, ref, &vm, tx)
		status := http.StatusOK
		if vm.Alert != "" {
			status = http.StatusUnprocessableEntity
		} else {
			vm.Notice = "Cambiaste el @N y las notas se volvieron a escribir. Revísalas y vuelve a pulsar: todavía no se ha guardado nada."
		}
		s.render(w, r, status, relFormView(vm))
		return
	}
	if retagged {
		vm.Notice = "Cambiaste el @N y el número propuesto es otro. Revísalo y vuelve a pulsar: todavía no se ha guardado nada."
		s.render(w, r, http.StatusOK, relFormView(vm))
		return
	}
	rel, err := s.rels.Create(ctx, ref.Project, convProject(ref), trunkActor(u), vm.Tip, releases.Input{Tag: vm.Tag, Title: vm.Title, Notes: vm.Notes, Tx: tx, Trunk: vm.Trunk, Prerelease: vm.Pre, Publish: publish})
	if err != nil {
		if releases.IsUserError(err) {
			vm.Alert = err.Error()
			s.render(w, r, http.StatusUnprocessableEntity, relFormView(vm))
			return
		}
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos crear la versión", err.Error())
		return
	}
	code := "version-creada"
	if publish {
		code = "version-publicada"
		_ = s.rels.StartBuild(ref.Project, rel, s.relMtime(ctx, ref.Project, rel.Tx))
		s.announceOnPublish(w, r, ref, u, rel)
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

// relGenerate añade a lo escrito el borrador generado. Devuelve las notas, lo que hay que contar y, si no se pudo, por qué (las
// notas vuelven como estaban).
func (s *Server) relGenerate(r *http.Request, ref ProjectRef, in releases.NotesRequest, written string) (notes, notice, alert string) {
	in.Link = s.abs(ref.Base())
	got, err := s.rels.GenerateNotes(r.Context(), ref.Project, in)
	if err != nil {
		if releases.IsUserError(err) {
			return written, "", err.Error()
		}
		return written, "", ownFault(r.Context(), "No pudimos generar las notas. Prueba otra vez en un momento.", err)
	}
	since := "el principio"
	if got.PrevTag != "" {
		since = got.PrevTag
	}
	if got.Markdown == "" && got.Excluded > 0 {
		return written, "No hay nada que añadir: lo que entró desde " + since + " lleva etiquetas que lo dejan fuera de las notas.", ""
	}
	if got.Markdown == "" {
		return written, "No hay nada que añadir: no entró ningún cambio desde " + since + ".", ""
	}
	notes, fits := releases.AppendNotes(written, got.Markdown)
	if !fits {
		return written, "", "Lo escrito y lo generado no caben juntos (hasta 100 000 caracteres). Acorta las notas y vuelve a generar."
	}
	notice = "Notas generadas desde " + since + ". Revísalas: todavía no se ha guardado nada."
	if got.Excluded == 1 {
		notice += " Un cambio quedó fuera por sus etiquetas."
	} else if got.Excluded > 1 {
		notice += " Quedaron fuera " + strconv.Itoa(got.Excluded) + " cambios por sus etiquetas."
	}
	if got.Truncated {
		notice += " No cupo todo: los demás cambios están en el tronco."
	}
	return notes, notice, ""
}

// ---------- una versión ----------

// RelVM es la página de una versión.
type RelVM struct {
	Page
	Base      string
	R         releases.Release
	NotesHTML string
	// Autolinks son las referencias automáticas del proyecto, para el título.
	Autolinks []md.Autolink
	Assets    []releases.Asset
	Attach    []releases.Attachment
	Latest    bool
	LastBase  string // en la última versión, la dirección fija de sus archivos (versiones/ultima/descargar/)
	CanLand   bool
	CanChange bool   // título, notas y adjuntos
	Locked    string // el patrón que protege el nombre de una versión publicada, si a quien mira le impide cambiarla
	Alert     string
	Building  bool
	Marker    *trunks.Marker
	CodeHref  string
	DiffHref  string // comparar con la versión anterior (página de Versiones)
	Total     int
	Others    int       // cambios sin listar por el tope
	Edit      *relDraft // lo escrito en las notas que no se guardó
	Older     []string  // versiones publicadas anteriores, desde las que generar las notas
	Social    RelSocial // reacciones y discusión (versiones_discusion.go)
	// Ready es la lista de antes de publicar, solo para quien puede hacerlo (versiones_antes.go).
	Ready releases.Readiness
}

func (s *Server) relPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.relRender(w, r, ref, u, "", http.StatusOK)
}

// relDraft es lo de «Editar las notas»: lo que hay en los campos y lo que se le enseñó a la persona al abrirlos.
type relDraft struct {
	Title, Notes string
	Pre          bool
	// Latest es la casilla de «la última»; SeenLatest, "1" o "0" (vacío: no se enseñó).
	Latest     bool
	SeenLatest string
	// SeenTitle y SeenNotes son huellas (textHash) y SeenPre es "1" o "0"; vacíos, manda quien guarda.
	SeenTitle, SeenNotes, SeenPre string
	Since, Notice                 string // «Generar notas»: desde cuál y lo que dijo
}

// changes son los campos que la persona cambió (nil: se queda lo guardado, también si otra lo cambió entretanto). clash nombra
// el que además cambió otra persona: ahí no se guarda nada.
func (d relDraft) changes(cur releases.Release) (title, notes *string, pre *bool, clash string) {
	if write, c := fieldChange(d.Title, d.SeenTitle, cur.Title); c {
		clash = "el título"
	} else if write {
		title = &d.Title
	}
	if write, c := fieldChange(d.Notes, d.SeenNotes, cur.NotesMD); c {
		clash = "las notas"
	} else if write {
		notes = &d.Notes
	}
	if d.SeenPre == "" || d.Pre != (d.SeenPre == "1") {
		pre = &d.Pre
	}
	return title, notes, pre, clash
}

// editFields son los valores del formulario de las notas: lo escrito, si vuelve de un rechazo, o lo guardado.
func (vm RelVM) editFields() relDraft {
	if vm.Edit != nil {
		return *vm.Edit
	}
	seenPre := "0"
	if vm.R.Prerelease {
		seenPre = "1"
	}
	seenLatest := "0"
	if vm.R.MarkedLatest {
		seenLatest = "1"
	}
	return relDraft{Title: vm.R.Title, Notes: vm.R.NotesMD, Pre: vm.R.Prerelease, Latest: vm.R.MarkedLatest, SeenLatest: seenLatest,
		SeenTitle: textHash(vm.R.Title), SeenNotes: textHash(vm.R.NotesMD), SeenPre: seenPre}
}

func (s *Server) relRender(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, alert string, status int, edit ...*relDraft) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	canLand := s.can(ctx, u, authz.ProjectLand, ref)
	if err != nil || (rel.Draft && !canLand) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "versiones", rel.Title, Crumb{Label: "Versiones", Href: ref.Base() + "/versiones"}, Crumb{Label: rel.Tag})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Meta = s.metaRelease(ref, u, rel) // al compartir el enlace (seo_compartir.go)
	vm := RelVM{Page: pg, Base: ref.Base() + "/versiones", R: rel, CanLand: canLand, Alert: alert}
	if len(edit) > 0 {
		vm.Edit = edit[0]
	}
	if canLand {
		vm.CanChange = true
		if !rel.Draft {
			pattern, err := s.trunks.LockedBy(ctx, ref.Project, trunkActor(*u), rel.Tag)
			if err != nil {
				s.logErr(r, err)
			}
			vm.Locked, vm.CanChange = pattern, err == nil && pattern == ""
		}
	}
	links := codeLinks{Base: ref.Base(), Tx: rel.Tx}
	if !rel.OnPrincipal() {
		links.Trunk = rel.Trunk
	}
	vm.Autolinks = s.conv.Autolinks(ctx, ref.Project.ID)
	if html, err := md.RenderReadme([]byte(rel.NotesMD), md.HTMLOptions{Ctx: r.Context(), FileBase: links.fileBase(rel.Tx), RawBase: links.rawBase(rel.Tx), Autolinks: vm.Autolinks}); err == nil || errors.Is(err, md.ErrBusy) {
		vm.NotesHTML = html
	}
	vm.Assets, _ = s.rels.Assets(ctx, rel.ID)
	vm.Attach, _ = s.rels.Attachments(ctx, rel.ID)
	if latest, _ := s.rels.Latest(ctx, ref.Project.ID); latest != nil {
		vm.Latest = latest.ID == rel.ID
	}
	if vm.Latest {
		vm.LastBase = strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base() + "/versiones/ultima/descargar/"
	}
	s.titleSummary(ctx, ref.Project.ID, rel.Summary)
	if canLand {
		if heads, err := s.rels.Heads(ctx, ref.Project.ID, false); err == nil {
			for _, h := range heads {
				if relOlder(h, rel) {
					vm.Older = append(vm.Older, h.Tag)
				}
			}
		}
	}
	if pg.Status != nil { // reanudar la construcción lee el árbol
		s.rels.Resume(ref.Project, rel, vm.Assets, s.relMtime(ctx, ref.Project, rel.Tx))
	}
	vm.Building = s.rels.Building(rel.ID)
	vm.CodeHref = ref.Base() + "/ir?ref=@" + strconv.FormatUint(rel.Tx, 10)
	if !rel.OnPrincipal() {
		vm.CodeHref = ref.Base() + "/ir?ref=" + qs(rel.Ref())
	}
	if rel.PrevTag != "" {
		vm.DiffHref = vm.Base + "/comparar?de=" + qs(rel.PrevTag) + "&a=" + qs(rel.Tag)
	}
	if pg.Status != nil {
		if ms, err := s.trunks.Markers(jigd.WithTrunk(ctx, rel.Trunk), ref.Project, s.principalState(ctx, ref, *pg.Status)); err == nil {
			for i := range ms {
				if strings.EqualFold(ms[i].Name, rel.Tag) {
					vm.Marker = &ms[i]
				}
			}
		}
	}
	if canLand && rel.Withdrawn.IsZero() {
		vm.Ready = s.relReadiness(r, ref, pg.Status, rel)
	}
	vm.Total = rel.Summary.Total
	vm.Others = summaryOthers(rel.Summary)
	vm.Social = s.relSocial(r, ref, u, pg, rel)
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	if kind, text := s.avisoTake(w, r); text != "" { // «se publicó, pero la discusión no se abrió»
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, status, relPageView(vm))
}

func (s *Server) relEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tag := r.PathValue("tag")
	typed := relDraft{Title: r.FormValue("titulo"), Notes: r.FormValue("notas"), Pre: r.FormValue("preliminar") == "1",
		Latest: r.FormValue("ultima") == "1", SeenLatest: r.FormValue("ultima_antes"),
		SeenTitle: r.FormValue("titulo_antes"), SeenNotes: r.FormValue("notas_antes"), SeenPre: r.FormValue("preliminar_antes")}
	cur, err := s.rels.Get(r.Context(), ref.Project.ID, tag)
	if err == nil && r.FormValue("accion") == "generar" {
		var tip uint64
		if lr, err := s.loadStatus(r.Context(), ref.Project); err == nil {
			tip = lr.Tip
			s.refreshInline(r.Context(), ref.Project, tip)
		}
		var alert string
		typed.Since = r.FormValue("desde")
		// La punta es como mínimo el @N de la versión: ya existe, aunque jig no conteste ahora.
		typed.Notes, typed.Notice, alert = s.relGenerate(r, ref, releases.NotesRequest{Tx: cur.Tx, Trunk: cur.Trunk, Tip: max(tip, cur.Tx), Since: typed.Since}, typed.Notes)
		status := http.StatusOK
		if alert != "" {
			status = http.StatusUnprocessableEntity
		}
		s.relRender(w, r, ref, &u, alert, status, &typed)
		return
	}
	if err == nil {
		title, notes, pre, clash := typed.changes(cur)
		if clash != "" {
			why := "Alguien cambió " + clash + " mientras editabas. Copia lo que escribiste, recarga la página para ver la versión nueva y vuelve a guardar."
			if htmxWrite(r) {
				s.fail(w, r, http.StatusConflict, "No se guardó", why)
				return
			}
			s.relRender(w, r, ref, &u, keptText(why), http.StatusConflict, &typed)
			return
		}
		_, err = s.rels.Update(r.Context(), ref.Project, trunkActor(u), tag, title, notes, pre)
		if err == nil && typed.SeenLatest != "" && typed.Latest != (typed.SeenLatest == "1") {
			_, err = s.rels.SetLatest(r.Context(), ref.Project, trunkActor(u), tag, typed.Latest)
		}
	}
	if err != nil {
		if errors.Is(err, releases.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		if htmxWrite(r) { // repintar traería lo guardado encima de lo escrito
			code := http.StatusInternalServerError
			switch {
			case releases.IsForbidden(err):
				code = http.StatusForbidden
			case releases.IsUserError(err):
				code = http.StatusUnprocessableEntity
			}
			s.fail(w, r, code, "No se guardó", err.Error())
			return
		}
		why := ""
		if releases.IsUserError(err) {
			why = err.Error()
		} else {
			why = ownFault(r.Context(), formNotSaved, err)
		}
		status := http.StatusUnprocessableEntity
		if releases.IsForbidden(err) {
			status = http.StatusForbidden
		}
		s.relRender(w, r, ref, &u, keptText(why), status, &typed)
		return
	}
	s.setFlash(w, "version-editada")
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}

func (s *Server) relPublish(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tag := r.PathValue("tag")
	if lr, err := s.loadStatus(ctx, ref.Project); err == nil {
		s.refreshInline(ctx, ref.Project, lr.Tip)
	}
	rel, err := s.rels.Publish(ctx, ref.Project, convProject(ref), trunkActor(u), tag)
	if err != nil {
		if releases.IsUserError(err) {
			s.relRender(w, r, ref, &u, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		s.notFound(w, r)
		return
	}
	_ = s.rels.StartBuild(ref.Project, rel, s.relMtime(ctx, ref.Project, rel.Tx))
	s.announceOnPublish(w, r, ref, u, rel)
	s.closeMilestoneOnPublish(w, r, ref, u, rel)
	s.setFlash(w, "version-publicada")
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}

func (s *Server) relDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if err := s.rels.DeleteDraft(r.Context(), ref.Project, trunkActor(u), r.PathValue("tag")); err != nil {
		if releases.IsUserError(err) {
			s.relRender(w, r, ref, &u, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		s.notFound(w, r)
		return
	}
	s.setFlash(w, "version-borrada")
	http.Redirect(w, r, ref.Base()+"/versiones", http.StatusSeeOther)
}

func (s *Server) relBuild(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if err := s.rels.Rebuild(ctx, ref.Project, rel, s.relMtime(ctx, ref.Project, rel.Tx)); err != nil {
		if releases.IsUserError(err) {
			s.relRender(w, r, ref, &u, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		s.logErr(r, err)
		s.relRender(w, r, ref, &u, "jig no pudo hacerlo. "+jigd.Plain(err), http.StatusBadGateway)
		return
	}
	s.setFlash(w, "version-archivos")
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

func (s *Server) relDownload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil || (rel.Draft && !s.can(ctx, u, authz.ProjectLand, ref)) {
		s.notFound(w, r)
		return
	}
	name := r.PathValue("name")
	sumOnly := false
	if strings.HasSuffix(name, ".sha256") {
		name, sumOnly = strings.TrimSuffix(name, ".sha256"), true
	}
	if name == relSumsName && !sumOnly && s.relSums(w, r, ref.Project, rel) { // versiones_sumas.go
		return
	}
	f, a, err := s.rels.OpenAsset(ctx, ref.Project, rel, name)
	if err != nil {
		if errors.Is(err, releases.ErrNotFound) {
			s.attachmentDownload(w, r, ref.Project, rel, name, sumOnly) // no es de los generados: puede ser un adjunto
			return
		}
		s.fail(w, r, http.StatusConflict, "Ese archivo no está disponible", err.Error())
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	relCache(h, ref.Project, rel.Draft)
	if sumOnly {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Disposition", `attachment; filename="`+a.Name+`.sha256"`)
		_, _ = w.Write([]byte(a.SHA256 + "  " + a.Name + "\n"))
		return
	}
	ct := "application/gzip"
	if a.Format == "zip" {
		ct = "application/zip"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", `attachment; filename="`+a.Name+`"`)
	h.Set("ETag", `"`+a.SHA256+`"`)
	h.Set("X-Checksum-SHA256", a.SHA256)
	if countsAsDownload(r) && r.Header.Get("If-None-Match") != h.Get("ETag") {
		s.rels.CountDownload(ctx, rel.ID, a.Name)
	}
	http.ServeContent(w, r, a.Name, a.BuiltAt, f)
}

// summaryOthers cuenta los cambios que el resumen no lista por el tope.
func summaryOthers(sum releases.Summary) int {
	if !sum.Truncated {
		return 0
	}
	listed := 0
	for _, g := range sum.Tasks {
		listed += len(g.Items)
	}
	return sum.Total - listed
}

// ---------- comparar dos versiones ----------

// RelCompareVM es la página de «comparar dos versiones».
type RelCompareVM struct {
	Page
	Base     string
	Choices  []releases.Release // más nuevas primero
	De, A    string             // etiquetas elegidas
	From, To *releases.Release  // de la más vieja a la más nueva, si hay comparación
	Swapped  bool
	Sum      releases.Summary
	Alert    string
	DiffHref string
}

func (s *Server) relCompare(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "versiones", "Comparar versiones", Crumb{Label: "Versiones", Href: ref.Base() + "/versiones"}, Crumb{Label: "Comparar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	canLand := s.can(ctx, u, authz.ProjectLand, ref)
	vm := RelCompareVM{Page: pg, Base: ref.Base() + "/versiones"}
	if vm.Choices, err = s.rels.Heads(ctx, ref.Project.ID, canLand); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las versiones", err.Error())
		return
	}
	vm.De, vm.A = strings.TrimSpace(strings.TrimPrefix(r.URL.Query().Get("de"), "@")), strings.TrimSpace(strings.TrimPrefix(r.URL.Query().Get("a"), "@"))
	if vm.De == "" && vm.A == "" && len(vm.Choices) > 0 {
		// Sin elegir nada: la última versión contra la anterior.
		pick := vm.Choices[0]
		for _, c := range vm.Choices {
			if !c.Draft && !c.Prerelease {
				pick = c
				break
			}
		}
		vm.A, vm.De = pick.Tag, pick.PrevTag
	}
	status := http.StatusOK
	if vm.De != "" && vm.A != "" {
		status = s.relCompareRun(ctx, ref, &vm, canLand)
	} else if vm.De != "" || vm.A != "" {
		vm.Alert = "Elige las dos versiones que quieres comparar."
	}
	s.render(w, r, status, relCompareView(vm))
}

func (s *Server) relCompareRun(ctx context.Context, ref ProjectRef, vm *RelCompareVM, canLand bool) int {
	a, errA := s.rels.Get(ctx, ref.Project.ID, vm.De)
	b, errB := s.rels.Get(ctx, ref.Project.ID, vm.A)
	if errA != nil || errB != nil || ((a.Draft || b.Draft) && !canLand) {
		vm.Alert = "No encuentro una de las dos versiones."
		return http.StatusUnprocessableEntity
	}
	if relAfter(a, b) {
		a, b, vm.Swapped = b, a, true
	}
	sameTrunk := releases.TrunkName(a.Trunk) == releases.TrunkName(b.Trunk)
	if sameTrunk && a.Tx == b.Tx {
		vm.Alert = "«" + a.Tag + "» y «" + b.Tag + "» apuntan al mismo cambio, " + a.Ref() + ": no hay nada que comparar."
		return http.StatusUnprocessableEntity
	}
	sum, err := s.rels.SummaryBetween(ctx, ref.Project, convProject(ref), a, b)
	if err != nil {
		if releases.IsUserError(err) {
			vm.Alert = err.Error()
			return http.StatusUnprocessableEntity
		}
		vm.Alert = ownFault(ctx, "No pudimos armar el resumen. Vuelve a comparar en un momento.", err)
		return http.StatusBadGateway
	}
	vm.From, vm.To, vm.Sum = &a, &b, sum
	s.titleSummary(ctx, ref.Project.ID, sum)
	trunkOf := func(r releases.Release) string {
		if r.OnPrincipal() {
			return ""
		}
		return r.Trunk
	}
	if sameTrunk {
		vm.DiffHref = ref.Base() + "/comparar/" + rangeSeg(trunkOf(a), a.Tx, b.Tx)
	} else {
		vm.DiffHref = ref.Base() + "/comparar/" + crossSeg(crossPoint{trunkOf(a), a.Tx}, crossPoint{trunkOf(b), b.Tx})
	}
	return http.StatusOK
}

// ---------- portada ----------

// HomeExtra es lo que la portada de un proyecto añade: la última versión y, a sus miembros, los entornos.
type HomeExtra struct {
	Envs   []HomeEnv
	Latest *releases.Release
	Files  []releases.Asset // los archivos listos de la última versión
	Base   string
}

func (s *Server) homeExtra(ctx context.Context, ref ProjectRef, u *store.User, st Status) *HomeExtra {
	h := &HomeExtra{Base: ref.Base(), Envs: s.homeEnvs(ctx, ref, u, st)}
	if rel, err := s.rels.Latest(ctx, ref.Project.ID); err == nil && rel != nil { // sin versiones, Latest devuelve (nil, nil)
		h.Latest = rel
		if as, err := s.rels.Assets(ctx, rel.ID); err == nil {
			for _, a := range as {
				if a.State == "ready" {
					h.Files = append(h.Files, a)
				}
			}
		}
	}
	if h.Latest == nil && len(h.Envs) == 0 {
		return nil
	}
	return h
}
