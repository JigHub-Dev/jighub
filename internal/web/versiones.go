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

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	avisoDeIssues("version-creada", "ok", textos.EntregaCVerAvisoGuardada)
	avisoDeIssues("version-publicada", "ok", textos.EntregaCVerAvisoPublicada)
	avisoDeIssues("version-editada", "ok", textos.EntregaCVerAvisoEditada)
	avisoDeIssues("version-sin-archivos", "aviso", textos.EntregaCVerAvisoSinArchivos)
	avisoDeIssues("version-borrada", "ok", textos.EntregaCVerAvisoBorrada)
	avisoDeIssues("version-archivos", "ok", textos.EntregaCVerAvisoArchivos)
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
	return s.rels.Mtime(ctx, p.ID, tx)
}

// relBuildPublished pide los archivos de la versión recién publicada y da el aviso que toca; el fallo lo anota StartBuild.
func (s *Server) relBuildPublished(ctx context.Context, p store.Project, rel releases.Release) string {
	if err := s.rels.StartBuild(p, rel, s.relMtime(ctx, p, rel.Tx)); err != nil {
		return "version-sin-archivos"
	}
	return "version-publicada"
}

// ---------- lista ----------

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

func (s *Server) relList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "versiones", textos.EntregaCVerVersiones.T(ctx), vbase.Crumb{Label: textos.EntregaCVerVersiones.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.RelListVM{Page: pg, Base: ref.Base() + "/versiones", CanLand: s.can(ctx, u, authz.ProjectLand, ref)}
	vm.Order = "nuevas"
	if r.URL.Query().Get("orden") == "antiguas" {
		vm.Order = "antiguas"
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	page = min(max(page, 1), 100000)
	rels, err := s.rels.Page(ctx, ref.Project.ID, vm.CanLand, vm.Order == "antiguas", (page-1)*relPerPage, relPerPage+1)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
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
	latest, latestErr := s.rels.Latest(ctx, ref.Project.ID)
	if latestErr != nil {
		s.logErr(r, latestErr)
		vm.LatestUnread = true
	}
	ids := make([]uuid.UUID, len(rels))
	for i, rel := range rels {
		ids[i] = rel.ID
	}
	assets, attached, filesErr := s.rels.FilesOf(ctx, ids)
	for _, rel := range rels {
		row := vcodigo.RelRow{R: rel.Release, Changes: rel.Changes, Tasks: rel.Tasks, Href: vm.Base + "/" + rel.Tag, Latest: latest != nil && latest.ID == rel.ID}
		row.Assets, row.Attachments = assets[rel.ID], attached[rel.ID]
		vm.Items = append(vm.Items, row)
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	if filesErr != nil {
		vm.Flash, vm.FlashKind = textos.ErroresRArchivosDeVersiones.T(ctx), "aviso"
	}
	s.render(w, r, http.StatusOK, vcodigo.RelListView(vm))
}

// ---------- formulario ----------

func (s *Server) relFormVM(ctx context.Context, ref vbase.ProjectRef, u *store.User) (vcodigo.RelFormVM, error) {
	pg, err := s.projectPage(ctx, ref, u, "versiones", textos.EntregaCVerNueva.T(ctx), vbase.Crumb{Label: textos.EntregaCVerVersiones.T(ctx), Href: ref.Base() + "/versiones"}, vbase.Crumb{Label: textos.EntregaCVerMigaNueva.T(ctx)})
	if err != nil {
		return vcodigo.RelFormVM{}, err
	}
	vm := vcodigo.RelFormVM{Page: pg, Base: ref.Base() + "/versiones", Tip: pg.Status.Tip, Green: pg.Status.Green, Full: pg.Status.GreenFull}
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

func (s *Server) relNew(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	if name := r.URL.Query().Get("tronco"); vm.TrunkTip(name) > 0 {
		vm.Trunk, vm.Tx = name, strconv.FormatUint(vm.TrunkTip(name), 10)
	}
	if t := r.URL.Query().Get("cambio"); t != "" {
		vm.Tx = strings.TrimPrefix(t, "@")
	}
	tip := vm.Tip
	if vm.Trunk != "" {
		tip = vm.TrunkTip(vm.Trunk)
	}
	if tx, ok := s.txFromForm(vm.Tx, tip); ok { // las notas vienen ya escritas; no se guarda nada
		s.refreshInline(ctx, ref.Project, vm.Tip)
		s.relWrite(r, ref, &vm, tx)
		vm.Alert = "" // si no se pudieron escribir, quedan vacías: el fallo ya quedó apuntado
		s.relSuggest(r, ref, &vm, tx)
	}
	s.render(w, r, http.StatusOK, vcodigo.RelFormView(vm))
}

// relWrite pone en las notas del formulario, que están vacías o traen un borrador sin tocar, el que sale hasta tx. Si no se
// puede escribir, lo que había se queda y vm.Alert dice por qué.
func (s *Server) relWrite(r *http.Request, ref vbase.ProjectRef, vm *vcodigo.RelFormVM, tx uint64) {
	notes, notice, alert := s.relGenerate(r, ref, releases.NotesRequest{Tx: tx, Trunk: vm.Trunk, Tip: vm.Tip, Since: vm.Since}, "")
	if vm.Alert = alert; alert != "" {
		return
	}
	vm.Notes, vm.Notice, vm.AutoNotes, vm.AutoTx = notes, notice, "", ""
	if notes != "" {
		vm.AutoNotes, vm.AutoTx = vbase.TextHash(notes), vcodigo.RelAutoKey(vm.Trunk, tx)
	}
}

func (s *Server) relCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
	untouched := vm.AutoNotes != "" && vbase.TextHash(vm.Notes) == vm.AutoNotes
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
		tip = vm.TrunkTip(vm.Trunk)
		if vm.Tx = strings.TrimPrefix(vm.Tx, vm.Trunk+"@"); switched {
			vm.Tx = ""
		}
	} else if switched {
		vm.Tx = suggested
	}
	tx, ok := s.txFromForm(vm.Tx, tip)
	if !ok {
		vm.Alert = textos.EntregaCVerCambioNoExiste.T(ctx, releases.TxRef(vm.Trunk, tip))
		if vm.Trunk != "" && tip == 0 {
			vm.Alert = textos.EntregaCVerSinTronco.T(ctx, vm.Trunk)
		}
		s.render(w, r, http.StatusUnprocessableEntity, vcodigo.RelFormView(vm))
		return
	}
	if vm.Trunk != "" {
		vm.Tx = strconv.FormatUint(tx, 10)
	}
	s.refreshInline(ctx, ref.Project, vm.Tip)
	// El número propuesto para otro @N se vuelve a calcular; el escrito a mano no se toca.
	vm.AutoTag, vm.AutoTagFor = r.FormValue("etiqueta_auto"), r.FormValue("etiqueta_auto_para")
	oldTag, stale := vm.Tag, vm.StaleTag(tx)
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
		s.render(w, r, status, vcodigo.RelFormView(vm))
		return
	}
	// Cambió el @N y las notas son el borrador de otro: se vuelven a escribir y se enseñan antes de guardar o publicar nada.
	if untouched && vm.AutoTx != vcodigo.RelAutoKey(vm.Trunk, tx) {
		s.relWrite(r, ref, &vm, tx)
		status := http.StatusOK
		if vm.Alert != "" {
			status = http.StatusUnprocessableEntity
		} else {
			vm.Notice = textos.EntregaCVerNotasReescritas.T(ctx)
		}
		s.render(w, r, status, vcodigo.RelFormView(vm))
		return
	}
	if retagged {
		vm.Notice = textos.EntregaCVerNumeroDistinto.T(ctx)
		s.render(w, r, http.StatusOK, vcodigo.RelFormView(vm))
		return
	}
	rel, err := s.rels.Create(ctx, ref.Project, convProject(ref), trunkActor(u), vm.Tip, releases.Input{Tag: vm.Tag, Title: vm.Title, Notes: vm.Notes, Tx: tx, Trunk: vm.Trunk, Prerelease: vm.Pre, Publish: publish})
	if err != nil {
		if releases.IsUserError(err) {
			vm.Alert = textos.EntregaAMensaje(ctx, err)
			s.render(w, r, http.StatusUnprocessableEntity, vcodigo.RelFormView(vm))
			return
		}
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoCreamos.T(r.Context()), err.Error())
		return
	}
	code := "version-creada"
	if publish {
		code = s.relBuildPublished(ctx, ref.Project, rel)
		s.announceOnPublish(w, r, ref, u, rel)
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

// relGenerate añade a lo escrito el borrador generado. Devuelve las notas, lo que hay que contar y, si no se pudo, por qué (las
// notas vuelven como estaban).
func (s *Server) relGenerate(r *http.Request, ref vbase.ProjectRef, in releases.NotesRequest, written string) (notes, notice, alert string) {
	in.Link = s.abs(ref.Base())
	got, err := s.rels.GenerateNotes(r.Context(), ref.Project, in)
	if err != nil {
		if releases.IsUserError(err) {
			return written, "", textos.EntregaAMensaje(r.Context(), err)
		}
		return written, "", ownFault(r.Context(), textos.EntregaCVerNoGeneramos.T(r.Context()), err)
	}
	since := textos.EntregaCVerElPrincipio.T(r.Context())
	if got.PrevTag != "" {
		since = got.PrevTag
	}
	if got.Markdown == "" && got.Excluded > 0 {
		return written, textos.EntregaCVerNadaPorEtiquetas.T(r.Context(), since), ""
	}
	if got.Markdown == "" {
		return written, textos.EntregaCVerNadaNuevo.T(r.Context(), since), ""
	}
	notes, fits := releases.AppendNotes(written, got.Markdown)
	if !fits {
		return written, "", textos.EntregaCVerNoCaben.T(r.Context())
	}
	notice = textos.EntregaCVerNotasGeneradas.T(r.Context(), since)
	if got.Excluded > 0 {
		notice += " " + textos.EntregaCVerQuedaronFuera.T(r.Context(), got.Excluded)
	}
	if got.Truncated {
		notice += " " + textos.EntregaCVerNoCupo.T(r.Context())
	}
	return notes, notice, ""
}

// ---------- una versión ----------

func (s *Server) relPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.relRender(w, r, ref, u, "", http.StatusOK)
}

func (s *Server) relRender(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, alert string, status int, edit ...*vcodigo.RelDraft) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	canLand := s.can(ctx, u, authz.ProjectLand, ref)
	if err != nil || (rel.Draft && !canLand) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "versiones", rel.Title, vbase.Crumb{Label: textos.EntregaCVerVersiones.T(ctx), Href: ref.Base() + "/versiones"}, vbase.Crumb{Label: rel.Tag})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Meta = s.metaRelease(ref, u, rel) // al compartir el enlace (seo_compartir.go)
	vm := vcodigo.RelVM{Page: pg, Base: ref.Base() + "/versiones", R: rel, CanLand: canLand, Alert: alert}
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
	links := vbase.CodeLinks{Base: ref.Base(), Tx: rel.Tx}
	if !rel.OnPrincipal() {
		links.Trunk = rel.Trunk
	}
	vm.Autolinks = s.conv.Autolinks(ctx, ref.Project.ID)
	if html, err := md.RenderReadme([]byte(rel.NotesMD), md.HTMLOptions{Ctx: r.Context(), FileBase: links.FileBase(rel.Tx), RawBase: links.RawBase(rel.Tx), Autolinks: vm.Autolinks}); err == nil || errors.Is(err, md.ErrBusy) {
		vm.NotesHTML = html
	}
	var errAssets, errAttach error
	vm.Assets, errAssets = s.rels.Assets(ctx, rel.ID)
	vm.Attach, errAttach = s.rels.Attachments(ctx, rel.ID)
	if err := errors.Join(errAssets, errAttach); err != nil {
		s.logErr(r, err)
		vm.FilesUnread = true
	}
	switch latest, err := s.rels.Latest(ctx, ref.Project.ID); {
	case err != nil:
		s.logErr(r, err)
		vm.LatestUnread = true
	case latest != nil:
		vm.Latest = latest.ID == rel.ID
	}
	if vm.Latest {
		vm.LastBase = strings.TrimRight(s.cfg.BaseURL, "/") + ref.Base() + "/versiones/ultima/descargar/"
	}
	vm.Procede = s.titleSummary(ctx, ref.Project.ID, rel.Summary)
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
		vm.CodeHref = ref.Base() + "/ir?ref=" + vbase.Qs(rel.Ref())
	}
	if rel.PrevTag != "" {
		vm.DiffHref = vm.Base + "/comparar?de=" + vbase.Qs(rel.PrevTag) + "&a=" + vbase.Qs(rel.Tag)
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
	vm.Others = vcodigo.SummaryOthers(rel.Summary)
	vm.Social = s.relSocial(r, ref, u, pg, rel)
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	if kind, text := s.avisoTake(w, r); text != "" { // «se publicó, pero la discusión no se abrió»
		vm.Flash, vm.FlashKind = text, kind
	}
	if status >= http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		setNotice(w, r, alert)
	}
	s.render(w, r, status, vcodigo.RelPageView(vm))
}

func (s *Server) relEdit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	tag := r.PathValue("tag")
	typed := vcodigo.RelDraft{Title: r.FormValue("titulo"), Notes: r.FormValue("notas"), Pre: r.FormValue("preliminar") == "1",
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
		title, notes, pre, clash := typed.Changes(cur)
		if clash != "" {
			what := textos.EntregaCVerElTitulo
			if clash == textos.EntregaCVerLasNotas.En(idioma.ES) {
				what = textos.EntregaCVerLasNotas
			}
			why := textos.EntregaCVerAlguienCambio.T(r.Context(), what.T(r.Context()))
			if htmxWrite(r) {
				s.fail(w, r, http.StatusConflict, textos.EntregaCVerNoSeGuardo.T(r.Context()), why)
				return
			}
			s.relRender(w, r, ref, &u, keptTextIn(r.Context(), why), http.StatusConflict, &typed)
			return
		}
		mark := typed.SeenLatest != "" && typed.Latest != (typed.SeenLatest == "1")
		if mark { // si la marca no va a entrar, tampoco se guarda lo demás
			err = s.rels.CheckLatest(r.Context(), ref.Project, tag, typed.Latest, pre)
		}
		if err == nil {
			_, err = s.rels.Update(r.Context(), ref.Project, trunkActor(u), tag, title, notes, pre)
		}
		if err == nil && mark {
			_, err = s.rels.SetLatest(r.Context(), ref.Project, trunkActor(u), tag, typed.Latest)
			if err != nil && (title != nil || notes != nil || pre != nil) { // lo demás ya está escrito: no se dice que no se guardó
				why := textos.EntregaAMensaje(r.Context(), err)
				if !releases.IsUserError(err) {
					why = ownFault(r.Context(), textos.EntregaCVerFalloNuestro.T(r.Context()), err)
				}
				s.avisoSet(w, "aviso", textos.EntregaCVerSinLaMarca.T(r.Context(), why))
				http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
				return
			}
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
			s.fail(w, r, code, textos.EntregaCVerNoSeGuardo.T(r.Context()), textos.EntregaAMensaje(r.Context(), err))
			return
		}
		why := ""
		if releases.IsUserError(err) {
			why = textos.EntregaAMensaje(r.Context(), err)
		} else {
			why = ownFault(r.Context(), formNotSaved, err)
		}
		status := http.StatusUnprocessableEntity
		if releases.IsForbidden(err) {
			status = http.StatusForbidden
		}
		s.relRender(w, r, ref, &u, keptTextIn(r.Context(), why), status, &typed)
		return
	}
	s.setFlash(w, "version-editada")
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}

// relActionFail contesta a una acción sobre una versión que no salió: el motivo si es para quien pide, «no encontrado» solo si
// la versión no existe y, si no, que el fallo es nuestro.
func (s *Server) relActionFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, head string, err error) {
	switch {
	case releases.IsUserError(err):
		s.relRender(w, r, ref, &u, textos.EntregaAMensaje(r.Context(), err), http.StatusUnprocessableEntity)
	case errors.Is(err, releases.ErrNotFound):
		s.notFound(w, r)
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, head, err.Error())
	}
}

func (s *Server) relPublish(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	tag := r.PathValue("tag")
	if lr, err := s.loadStatus(ctx, ref.Project); err == nil {
		s.refreshInline(ctx, ref.Project, lr.Tip)
	}
	rel, err := s.rels.Publish(ctx, ref.Project, convProject(ref), trunkActor(u), tag)
	if err != nil {
		s.relActionFail(w, r, ref, u, textos.EntregaCVerNoPublicamos.T(r.Context()), err)
		return
	}
	code := s.relBuildPublished(ctx, ref.Project, rel)
	s.announceOnPublish(w, r, ref, u, rel)
	s.closeMilestoneOnPublish(w, r, ref, u, rel)
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}

func (s *Server) relDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if err := s.rels.DeleteDraft(r.Context(), ref.Project, trunkActor(u), r.PathValue("tag")); err != nil {
		s.relActionFail(w, r, ref, u, textos.EntregaCVerNoBorramos.T(r.Context()), err)
		return
	}
	s.setFlash(w, "version-borrada")
	http.Redirect(w, r, ref.Base()+"/versiones", http.StatusSeeOther)
}

func (s *Server) relBuild(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	rel, err := s.rels.Get(ctx, ref.Project.ID, r.PathValue("tag"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if err := s.rels.Rebuild(ctx, ref.Project, rel, s.relMtime(ctx, ref.Project, rel.Tx)); err != nil {
		if releases.IsUserError(err) {
			s.relRender(w, r, ref, &u, textos.EntregaAMensaje(r.Context(), err), http.StatusUnprocessableEntity)
			return
		}
		s.logErr(r, err)
		s.relRender(w, r, ref, &u, textos.EntregaCVerJigNoPudo.T(r.Context())+jigd.PlainIn(r.Context(), err), http.StatusBadGateway)
		return
	}
	s.setFlash(w, "version-archivos")
	http.Redirect(w, r, ref.Base()+"/versiones/"+rel.Tag, http.StatusSeeOther)
}

func (s *Server) relDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	if name == vcodigo.RelSumsName && !sumOnly && s.relSums(w, r, ref.Project, rel) { // versiones_sumas.go
		return
	}
	f, a, err := s.rels.OpenAsset(ctx, ref.Project, rel, name)
	if err != nil {
		if errors.Is(err, releases.ErrNotFound) {
			s.attachmentDownload(w, r, ref.Project, rel, name, sumOnly) // no es de los generados: puede ser un adjunto
			return
		}
		if a.State == "pending" { // se rehace ya: quien lo pide no espera a su turno (versiones_rehacer.go)
			s.rels.Resume(ref.Project, rel, []releases.Asset{a}, s.relMtime(ctx, ref.Project, rel.Tx))
			w.Header().Set("Retry-After", "60")
		}
		s.fail(w, r, http.StatusConflict, textos.EntregaCVerArchivoNoDisponible.T(r.Context()), textos.EntregaAMensaje(r.Context(), err))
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

// ---------- comparar dos versiones ----------

func (s *Server) relCompare(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "versiones", textos.EntregaCVerComparar.T(ctx), vbase.Crumb{Label: textos.EntregaCVerVersiones.T(ctx), Href: ref.Base() + "/versiones"}, vbase.Crumb{Label: textos.EntregaCVerMigaComparar.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	canLand := s.can(ctx, u, authz.ProjectLand, ref)
	vm := vcodigo.RelCompareVM{Page: pg, Base: ref.Base() + "/versiones"}
	if vm.Choices, err = s.rels.Heads(ctx, ref.Project.ID, canLand); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoLeimos.T(r.Context()), err.Error())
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
		vm.Alert = textos.EntregaCVerEligeDos.T(ctx)
	}
	s.render(w, r, status, vcodigo.RelCompareView(vm))
}

func (s *Server) relCompareRun(ctx context.Context, ref vbase.ProjectRef, vm *vcodigo.RelCompareVM, canLand bool) int {
	a, errA := s.rels.Get(ctx, ref.Project.ID, vm.De)
	b, errB := s.rels.Get(ctx, ref.Project.ID, vm.A)
	if errA != nil || errB != nil || ((a.Draft || b.Draft) && !canLand) {
		vm.Alert = textos.EntregaCVerNoEncuentro.T(ctx)
		return http.StatusUnprocessableEntity
	}
	if relAfter(a, b) {
		a, b, vm.Swapped = b, a, true
	}
	sameTrunk := releases.TrunkName(a.Trunk) == releases.TrunkName(b.Trunk)
	if sameTrunk && a.Tx == b.Tx {
		vm.Alert = textos.EntregaCVerMismoCambio.T(ctx, a.Tag, b.Tag, a.Ref())
		return http.StatusUnprocessableEntity
	}
	sum, err := s.rels.SummaryBetween(ctx, ref.Project, convProject(ref), a, b)
	if err != nil {
		if releases.IsUserError(err) {
			vm.Alert = textos.EntregaAMensaje(ctx, err)
			return http.StatusUnprocessableEntity
		}
		vm.Alert = ownFault(ctx, textos.EntregaCVerNoArmamos.T(ctx), err)
		return http.StatusBadGateway
	}
	vm.From, vm.To, vm.Sum = &a, &b, sum
	vm.Procede = s.titleSummary(ctx, ref.Project.ID, sum)
	trunkOf := func(r releases.Release) string {
		if r.OnPrincipal() {
			return ""
		}
		return r.Trunk
	}
	if sameTrunk {
		vm.DiffHref = ref.Base() + "/comparar/" + vbase.RangeSeg(trunkOf(a), a.Tx, b.Tx)
	} else {
		vm.DiffHref = ref.Base() + "/comparar/" + crossSeg(crossPoint{trunkOf(a), a.Tx}, crossPoint{trunkOf(b), b.Tx})
	}
	return http.StatusOK
}

// ---------- portada ----------

func (s *Server) homeExtra(ctx context.Context, ref vbase.ProjectRef, u *store.User, st vbase.Status) *vbase.HomeExtra {
	h := &vbase.HomeExtra{Base: ref.Base()}
	_ = db.Juntas(ctx, func(ctx context.Context) error {
		h.Envs = s.homeEnvs(ctx, ref, u, st)
		return nil
	}, func(ctx context.Context) error {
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
		return nil
	})
	if h.Latest == nil && len(h.Envs) == 0 {
		return nil
	}
	return h
}
