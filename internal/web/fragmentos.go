package web

import (
	"archive/zip"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/fragmentos"
	"jighub/internal/geojson"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/notify"
	"jighub/internal/ocultos"
	"jighub/internal/openapi"
	"jighub/internal/stl"
	"jighub/internal/store"
	"jighub/internal/tabular"
	"jighub/internal/web/ui"
)

// Fragmentos sueltos (docs/diseno/fragmentos.md): archivos de texto de una persona, sin proyecto. Quién ve y quién cambia cada
// uno lo decide internal/fragmentos; aquí van las pantallas, la auditoría y los avisos.

const fragmentsPath = "/fragmentos"

// fragmentFormBody es el cuerpo del formulario: hasta 2 MiB de texto, que codificado puede triplicarse.
const fragmentFormBody = 7 << 20

func init() {
	reserved["fragmentos"] = true
	rlsMaint["fragmentos"] = "fragmentos: son de una persona, no de una organización; internal/fragmentos filtra por cuenta"
	auditLabels[audit.SnippetCreated] = "Creó un fragmento"
	auditLabels[audit.SnippetUpdated] = "Cambió un fragmento"
	auditLabels[audit.SnippetDeleted] = "Borró un fragmento"
	auditLabels[audit.SnippetTrashed] = "Mandó un fragmento a la papelera"
	auditLabels[audit.SnippetRestored] = "Sacó un fragmento de la papelera"
	auditLabels[audit.SnippetVersionDeleted] = "Eliminó una versión de un fragmento"
	auditLabels[audit.SnippetCommentDeleted] = "Borró un comentario de un fragmento"
	auditLabels[audit.SnippetHidden] = "Ocultó un fragmento o un comentario suyo"
	auditLabels[audit.SnippetShown] = "Volvió a mostrar un fragmento o un comentario suyo"
	auditLabels[audit.SnippetPrivateRead] = "Leyó un fragmento privado ajeno por una denuncia"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		b := fragmentsPath
		g.HandleFunc("GET "+b, s.needUser(s.fragmentMine))
		g.HandleFunc("GET "+b+"/nuevo", s.needUser(s.fragmentNew))
		g.HandleFunc("POST "+b, s.heavy(fixed(24<<20), s.needUser(s.fragmentCreate)))
		// Sin sesión hacen cola y apartan memoria como las demás lecturas caras: cada una pinta hasta unos MiB de texto ajeno.
		read := func(h http.HandlerFunc) http.HandlerFunc { return s.visitorTurn(s.heavy(fixed(fragmentMemory), h)) }
		g.HandleFunc("GET "+b+"/{key}", read(s.fragmentShow))
		g.HandleFunc("GET "+b+"/{key}/editar", s.needUser(s.fragmentEdit))
		g.HandleFunc("POST "+b+"/{key}/editar", s.heavy(fixed(24<<20), s.needUser(s.fragmentUpdate)))
		g.HandleFunc("POST "+b+"/{key}/borrar", s.needUser(s.fragmentDelete))
		g.HandleFunc("POST "+b+"/{key}/copiar", s.needUser(s.fragmentCopy))
		g.HandleFunc("POST "+b+"/{key}/mostrar", s.needUser(s.fragmentUnhide))
		g.HandleFunc("GET "+b+"/{key}/archivo/{name}", read(s.fragmentFile))
		g.HandleFunc("GET "+b+"/{key}/crudo/{ref}/{name}", s.fragmentRaw)
		g.HandleFunc("GET "+b+"/{key}/descargar/{name}", s.fragmentDownload)
		g.HandleFunc("GET "+b+"/{key}/descargar.zip", s.fragmentZip)
		g.HandleFunc("GET "+b+"/{key}/historia", s.fragmentHistory)
		g.HandleFunc("GET "+b+"/{key}/comparar", read(s.fragmentCompare))
		g.HandleFunc("POST "+b+"/{key}/historia/{rev}/borrar", s.needUser(s.fragmentVersionDelete))
		g.HandleFunc("POST "+b+"/{key}/comentarios", s.needUser(s.fragmentCommentAdd))
		g.HandleFunc("POST "+b+"/{key}/comentarios/{id}/borrar", s.needUser(s.fragmentCommentDelete))
		g.HandleFunc("POST "+b+"/{key}/comentarios/{id}/mostrar", s.needUser(s.fragmentCommentUnhide))
		g.HandleFunc("GET /u/{handle}/fragmentos", s.fragmentProfile)
		g.HandleFunc("GET /moderacion/fragmento/{id}", s.needUser(s.fragmentReported))
	})
}

// frags arma el servicio con los topes de esta instalación.
func (s *Server) frags() *fragmentos.Service {
	f := fragmentos.New(s.pool)
	f.PerHour, f.PerPerson = s.cfg.SnippetsPerHour, s.cfg.SnippetsPerPerson
	if s.space != nil {
		f.Fits = s.space.FitsPerson
	}
	if s.conv != nil {
		f.Purged = s.conv.Purged
	}
	return f
}

func fragmentHref(key string) string { return fragmentsPath + "/" + key }

func (s *Server) viewer(r *http.Request) (*store.User, fragmentos.Who) {
	u, ok := s.currentUser(r)
	if !ok {
		return nil, fragmentos.Who{}
	}
	return &u, fragmentos.Of(&u)
}

// fragmentFail responde a un error del servicio en una página de lectura.
func (s *Server) fragmentFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, fragmentos.ErrNotFound):
		s.notFound(w, r)
	case errors.Is(err, fragmentos.ErrForbidden), errors.Is(err, fragmentos.ErrNoAccount):
		s.fail(w, r, http.StatusForbidden, "Eso no lo puedes hacer", capitalize(err.Error())+".")
	default:
		slog.ErrorContext(r.Context(), "fragmentos", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos completar la operación", "Es un fallo nuestro; inténtalo de nuevo.")
	}
}

// fragmentErr convierte un error del servicio en lo que finish sabe contar.
func fragmentErr(err error) error {
	var invalid fragmentos.Invalid
	var limit *fragmentos.Limit
	switch {
	case err == nil || errors.As(err, &limit) && limit.Wait > 0:
		return err
	case errors.As(err, &invalid), limit != nil, errors.Is(err, fragmentos.ErrNotFound), errors.Is(err, fragmentos.ErrForbidden),
		errors.Is(err, fragmentos.ErrStale), errors.Is(err, fragmentos.ErrBlocked), errors.Is(err, fragmentos.ErrLastVersion),
		errors.Is(err, fragmentos.ErrAgentPublic), errors.Is(err, fragmentos.ErrAboveCap), errors.Is(err, fragmentos.ErrAgentWiden), errors.Is(err, fragmentos.ErrNoAccount):
		return errString(capitalize(err.Error()))
	}
	return err
}

// auditFragment anota lo hecho. El recurso es el identificador interno, nunca la dirección: la de un secreto es su llave.
func (s *Server) auditFragment(r *http.Request, u store.User, action string, id uuid.UUID, detail map[string]any) {
	s.audit.Log(r.Context(), audit.Event{Action: action, ResourceKind: "snippet", ResourceID: id.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
}

// fragmentHeaders: solo un público se indexa, y nada de un fragmento lo guarda una caché compartida.
func fragmentHeaders(w http.ResponseWriter, f fragmentos.Fragment) {
	if f.Visibility != fragmentos.Public || f.Hidden {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	w.Header().Set("Cache-Control", "private, no-cache")
}

func (s *Server) fragmentPage(w http.ResponseWriter, r *http.Request, u *store.User, f fragmentos.Fragment, sub string) Page {
	crumbs := []Crumb{{Label: "Fragmentos", Href: fragmentsPath}, {Label: f.Title(), Href: fragmentHref(f.Key)}}
	title := f.Title()
	if sub != "" {
		crumbs = append(crumbs, Crumb{Label: sub})
		title = sub + " de " + title
	}
	p := s.liteUser(w, r, u, "fragmentos", title, crumbs...)
	fragmentHeaders(w, f)
	if sub == "" && f.Visibility == fragmentos.Public && !f.Hidden && !f.OwnerOff {
		desc := f.Description
		if desc == "" {
			desc = "Fragmento de @" + f.OwnerHandle + " en jighub."
		}
		p.Meta = s.metaSite(u, f.Title(), desc, fragmentHref(f.Key), false)
	}
	return p
}

// ---------- listas ----------

// FragmentRow es un fragmento en una lista.
type FragmentRow struct {
	Href, Title, Description, Visibility, Owner string
	Files                                       int
	Updated                                     time.Time
	Hidden                                      bool
}

// FragmentListVM es «Tus fragmentos» o los públicos de un perfil.
type FragmentListVM struct {
	Page
	Owner      string // vacío: son los tuyos
	Rows       []FragmentRow
	Prev, Next string
}

const fragmentsPerPage = 30

func fragmentRows(list []fragmentos.Fragment) []FragmentRow {
	out := make([]FragmentRow, 0, len(list))
	for _, f := range list {
		out = append(out, FragmentRow{Href: fragmentHref(f.Key), Title: f.Title(), Description: f.Description, Visibility: f.Visibility,
			Owner: f.OwnerHandle, Files: len(f.Files), Updated: f.UpdatedAt, Hidden: f.Hidden})
	}
	return out
}

func pageOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	return max(1, min(n, 10000))
}

func paginateFragments(vm *FragmentListVM, base string, page int, list []fragmentos.Fragment) {
	if len(list) > fragmentsPerPage {
		list = list[:fragmentsPerPage]
		vm.Next = base + "?pagina=" + strconv.Itoa(page+1)
	}
	if page > 1 {
		vm.Prev = base + "?pagina=" + strconv.Itoa(page-1)
	}
	vm.Rows = fragmentRows(list)
}

func (s *Server) fragmentMine(w http.ResponseWriter, r *http.Request, u store.User) {
	page := pageOf(r)
	list, err := s.frags().Mine(r.Context(), fragmentos.Of(&u), fragmentos.Page{Limit: fragmentsPerPage + 1, Offset: (page - 1) * fragmentsPerPage})
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	vm := FragmentListVM{}
	paginateFragments(&vm, fragmentsPath, page, list)
	vm.Page = s.pageFor(w, r, u, "Tus fragmentos", "fragmentos", Crumb{Label: "Fragmentos"})
	s.render(w, r, http.StatusOK, fragmentListPage(vm))
}

func (s *Server) fragmentProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	up, _ := s.viewer(r)
	who, err := s.userByHandle(ctx, r.PathValue("handle"))
	if err != nil || who.Kind == "agent" || who.DisabledAt.Valid || !s.canSeeProfile(ctx, up, who) {
		s.notFound(w, r)
		return
	}
	page := pageOf(r)
	list, err := s.frags().PublicOf(ctx, who.ID, fragmentos.Page{Limit: fragmentsPerPage + 1, Offset: (page - 1) * fragmentsPerPage})
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	vm := FragmentListVM{Owner: who.Handle}
	base := "/u/" + who.Handle + "/fragmentos"
	paginateFragments(&vm, base, page, list)
	vm.Page = s.liteUser(w, r, up, "fragmentos", "Fragmentos de "+who.Handle, Crumb{Label: who.Handle, Href: "/u/" + who.Handle}, Crumb{Label: "Fragmentos"})
	vm.Meta = s.metaSite(up, "Fragmentos de "+who.Handle, "Los fragmentos públicos de @"+who.Handle+".", listCanonical(base, r.URL.Query()), len(vm.Rows) == 0)
	s.render(w, r, http.StatusOK, fragmentListPage(vm))
}

// ---------- el formulario ----------

// FragmentFormVM es crear o editar. Lo escrito se conserva si algo falla.
type FragmentFormVM struct {
	Page
	Edit        bool
	Action      string
	Back        string
	Description string
	Visibility  string
	Rev         int
	Files       []fragmentos.File
	CanAdd      bool
	Agent       bool
	Errors      []ui.FormError
}

func (s *Server) fragmentForm(w http.ResponseWriter, r *http.Request, u store.User, vm FragmentFormVM, status int) {
	title := "Nuevo fragmento"
	if vm.Edit {
		title = "Editar fragmento"
	}
	if len(vm.Files) == 0 {
		vm.Files = []fragmentos.File{{}}
	}
	vm.CanAdd, vm.Agent = len(vm.Files) < fragmentos.MaxFiles, u.Kind == "agent"
	vm.Page = s.pageFor(w, r, u, title, "fragmentos", Crumb{Label: "Fragmentos", Href: fragmentsPath}, Crumb{Label: title})
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, r, status, fragmentFormPage(vm))
}

func (s *Server) fragmentNew(w http.ResponseWriter, r *http.Request, u store.User) {
	s.fragmentForm(w, r, u, FragmentFormVM{Action: fragmentsPath, Back: fragmentsPath, Visibility: fragmentos.Secret}, http.StatusOK)
}

// readFragmentForm lee el formulario. Un bloque con nombre y contenido vacíos se descarta.
func (s *Server) readFragmentForm(w http.ResponseWriter, r *http.Request) (vm FragmentFormVM, more, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, fragmentFormBody)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusRequestEntityTooLarge, "El formulario es demasiado grande", "Un fragmento admite hasta 2 MiB de texto. Parte el contenido en varios.")
		return vm, false, false
	}
	vm.Description, vm.Visibility = formVal(r, "descripcion"), r.PostFormValue("visibilidad")
	vm.Rev, _ = strconv.Atoi(r.PostFormValue("rev"))
	names, contents := r.PostForm["nombre"], r.PostForm["contenido"]
	for i := range min(len(names), len(contents), fragmentos.MaxFiles+1) {
		if strings.TrimSpace(names[i]) == "" && contents[i] == "" {
			continue
		}
		vm.Files = append(vm.Files, fragmentos.File{Name: names[i], Content: strings.ReplaceAll(contents[i], "\r\n", "\n")})
	}
	return vm, r.PostFormValue("accion") == "mas", true
}

func (vm FragmentFormVM) input() fragmentos.Input {
	return fragmentos.Input{Description: vm.Description, Visibility: vm.Visibility, Files: vm.Files}
}

// fragmentFormFail vuelve a pintar el formulario con lo escrito.
func (s *Server) fragmentFormFail(w http.ResponseWriter, r *http.Request, u store.User, vm FragmentFormVM, err error) {
	var limit *fragmentos.Limit
	status := http.StatusUnprocessableEntity
	if errors.As(err, &limit) && limit.Wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(limit.Wait.Seconds())+1))
		status = http.StatusTooManyRequests
	}
	msg := fragmentErr(err)
	var es errString
	if !errors.As(msg, &es) && limit == nil && !isUserFacing(msg) {
		s.fragmentFail(w, r, err)
		return
	}
	vm.Errors = []ui.FormError{{FieldID: "f-contenido-0", Message: capitalize(msg.Error())}}
	s.fragmentForm(w, r, u, vm, status)
}

func (s *Server) fragmentCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, more, ok := s.readFragmentForm(w, r)
	if !ok {
		return
	}
	vm.Action, vm.Back = fragmentsPath, fragmentsPath
	if more {
		vm.Files = append(vm.Files, fragmentos.File{})
		s.fragmentForm(w, r, u, vm, http.StatusOK)
		return
	}
	f, err := s.frags().Create(r.Context(), fragmentos.Of(&u), vm.input())
	if err != nil {
		s.fragmentFormFail(w, r, u, vm, err)
		return
	}
	s.auditFragment(r, u, audit.SnippetCreated, f.ID, map[string]any{"visibilidad": f.Visibility})
	s.finish(w, r, fragmentHref(f.Key), nil, "Fragmento guardado.")
}

func (s *Server) fragmentEditable(w http.ResponseWriter, r *http.Request, u store.User) (fragmentos.Fragment, bool) {
	who := fragmentos.Of(&u)
	f, err := s.frags().Get(r.Context(), who, r.PathValue("key"))
	if err == nil && !fragmentos.CanEdit(f, who) {
		err = fragmentos.ErrForbidden
	}
	if err != nil {
		s.fragmentFail(w, r, err)
		return f, false
	}
	return f, true
}

func (s *Server) fragmentEdit(w http.ResponseWriter, r *http.Request, u store.User) {
	f, ok := s.fragmentEditable(w, r, u)
	if !ok {
		return
	}
	s.fragmentForm(w, r, u, FragmentFormVM{Edit: true, Action: fragmentHref(f.Key) + "/editar", Back: fragmentHref(f.Key),
		Description: f.Description, Visibility: f.Visibility, Rev: f.Rev, Files: f.Files}, http.StatusOK)
}

func (s *Server) fragmentUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	f, ok := s.fragmentEditable(w, r, u)
	if !ok {
		return
	}
	vm, more, ok := s.readFragmentForm(w, r)
	if !ok {
		return
	}
	vm.Edit, vm.Action, vm.Back = true, fragmentHref(f.Key)+"/editar", fragmentHref(f.Key)
	if more {
		vm.Files = append(vm.Files, fragmentos.File{})
		s.fragmentForm(w, r, u, vm, http.StatusOK)
		return
	}
	got, err := s.frags().Update(r.Context(), fragmentos.Of(&u), f.Key, vm.Rev, vm.input())
	if err != nil {
		s.fragmentFormFail(w, r, u, vm, err)
		return
	}
	s.auditFragment(r, u, audit.SnippetUpdated, got.ID, map[string]any{"version": got.Rev, "antes": f.Visibility, "visibilidad": got.Visibility})
	s.finish(w, r, fragmentHref(got.Key), nil, "Cambios guardados.")
}

func (s *Server) fragmentDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	f, err := s.frags().Delete(r.Context(), fragmentos.Of(&u), r.PathValue("key"))
	if err != nil {
		s.finish(w, r, fragmentsPath, fragmentErr(err), "")
		return
	}
	s.auditFragment(r, u, audit.SnippetDeleted, f.ID, nil)
	s.finish(w, r, fragmentsPath, nil, "Fragmento borrado.")
}

func (s *Server) fragmentCopy(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	f, err := s.frags().Copy(r.Context(), fragmentos.Of(&u), r.PathValue("key"))
	if err != nil {
		s.finish(w, r, fragmentHref(url.PathEscape(r.PathValue("key"))), fragmentErr(err), "")
		return
	}
	s.auditFragment(r, u, audit.SnippetCreated, f.ID, map[string]any{"copia": true, "visibilidad": f.Visibility})
	s.finish(w, r, fragmentHref(f.Key), nil, "Copia guardada en tus fragmentos.")
}

func (s *Server) fragmentUnhide(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	if !u.IsInstanceAdmin {
		s.notFound(w, r)
		return
	}
	svc := s.frags()
	f, err := svc.Get(r.Context(), fragmentos.Of(&u), r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	changed, err := svc.Show(r.Context(), f.ID)
	if changed {
		s.auditFragment(r, u, audit.SnippetShown, f.ID, nil)
	}
	s.finish(w, r, fragmentHref(f.Key), err, "El fragmento vuelve a verse.")
}

// ---------- ver ----------

// FragmentFileVM es un archivo pintado.
type FragmentFileVM struct {
	Index    int
	Name     string
	Href     string // su página
	Raw      string
	Download string
	Size     int64
	Lang     string
	Lines    []string // HTML seguro, uno por línea
	Cols     int
	Rendered string  // markdown ya saneado
	Visor    *FileVM // tabla, cuaderno, JSON o mapa: los visores de código
	Switch   bool    // tiene vista y código
	Source   bool
}

// fragmentFileVM pinta un archivo. Con source va como código aunque tenga vista.
func (s *Server) fragmentFileVM(ctx context.Context, f fragmentos.Fragment, i int, source bool, page int, angle string, query tableQuery) FragmentFileVM {
	x := f.Files[i]
	base := fragmentHref(f.Key)
	// Los visores arman sus enlaces con codeLinks. El crudo lleva un «@1» fijo que la ruta no mira.
	links := codeLinks{Base: base, Tx: 1, AtTip: true}
	vm := FragmentFileVM{Index: i, Name: x.Name, Href: links.File(x.Name), Raw: links.Raw(x.Name),
		Download: base + "/descargar/" + url.PathEscape(x.Name), Size: int64(len(x.Content)), Source: source}
	data := []byte(x.Content)
	visor := &FileVM{L: links, Path: x.Name, Name: x.Name, Size: vm.Size}
	if i > 0 { // cada visor de la página necesita su id
		visor.V.ID = "vista-codigo-" + strconv.Itoa(i)
	}
	ext := strings.ToLower(path.Ext(x.Name))
	if md.IsFile(x.Name) {
		ext = ".md"
	}
	switch {
	case openapi.Name(x.Name):
		if doc, err := openapi.Parse(data); err == nil {
			ext = "" // ya decidido
			vm.Switch = true
			if !source {
				visor.Kind = KindAPI
				visor.V.API = doc
				visor.Ocultos = ocultos.Find(data)
				vm.Visor = visor
				return vm
			}
		}
	case marcado.Converter(x.Name) != nil:
		vm.Switch = true
		if !source {
			if html, err := md.RenderReadme(marcado.Converter(x.Name)(data), md.HTMLOptions{Ctx: ctx}); err == nil {
				vm.Rendered = html
				return vm
			}
		}
	}
	switch ext {
	case ".mmd", ".mermaid":
		if len(data) <= maxDiagramBytes {
			vm.Switch = true
			if !source {
				if html, err := md.RenderReadme(diagramMarkdown(data), md.HTMLOptions{Ctx: ctx}); err == nil {
					vm.Rendered = html
					return vm
				}
			}
		}
	case ".stl":
		if m, err := stl.Parse(data); err == nil {
			vm.Switch = true
			if !source {
				view := angle
				if !slices.Contains(stl.Views, view) {
					view = stl.Views[0]
				}
				visor.Kind = KindSTL
				visor.V.STL = &STLVM{View: view, Views: stl.Views, Drawing: m.Draw(view), Size: stlSize(m.Size), Discarded: m.Discarded}
				vm.Visor = visor
				return vm
			}
		}
	case ".md":
		vm.Switch = true
		if !source {
			if html, err := md.Render(ctx, data); err == nil {
				vm.Rendered = html
				return vm
			}
		}
	case ".csv", ".tsv":
		var sep rune
		if ext == ".tsv" {
			sep = '\t'
		}
		if t, err := tabular.Parse(data, sep); err == nil {
			vm.Switch = true
			if !source {
				visor.Kind = KindTable
				visor.V.Sortable, visor.V.Query = true, query
				visor.V.Table = tablePage(visor, &tableData{T: t}, page)
				vm.Visor = visor
				return vm
			}
		}
	case ".ipynb":
		if parsed, err := notebook.Parse(data); err == nil {
			vm.Switch = true
			if !source {
				visor.Kind = KindNotebook
				visor.V.NB = buildNotebook(ctx, parsed, md.Options{})
				vm.Visor = visor
				return vm
			}
		}
	case ".json":
		if j, err := buildJSON(ctx, x.Name, data); err == nil {
			vm.Switch = true
			if !source {
				visor.Kind = KindJSON
				visor.V.JSON = j
				vm.Visor = visor
				return vm
			}
		}
	case ".geojson", ".topojson":
		if m, err := geojson.Parse(data); err == nil {
			vm.Switch = true
			if !source {
				visor.Kind = KindGeo
				visor.V.Geo = m
				vm.Visor = visor
				return vm
			}
		}
	}
	hl := s.highlighted(ctx, contentHash(data), x.Name, data)
	vm.Lines, vm.Lang, vm.Cols = ocultos.MarkLines(hl.Lines), hl.Lang, maxCols(data)
	return vm
}

// FragmentCommentVM es un comentario pintado.
type FragmentCommentVM struct {
	ID, Author, HTML  string
	Agent             bool
	At                time.Time
	Hidden, CanDelete bool
	CanUnhide         bool
	Report            string
}

// FragmentVM es la página de un fragmento.
type FragmentVM struct {
	Page
	F                                       fragmentos.Fragment
	Files                                   []FragmentFileVM
	Comments                                []FragmentCommentVM
	Single                                  bool // se mira un solo archivo
	CommentPage                             int  // qué página de comentarios se mira, desde 1
	MoreComments                            bool
	CanEdit, CanCopy, CanComment, CanUnhide bool
	OriginHref, OriginOwner                 string
	Report                                  string
}

func (s *Server) fragmentShow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	up, who := s.viewer(r)
	svc := s.frags()
	f, err := svc.Get(ctx, who, r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	vm := FragmentVM{F: f, CanEdit: fragmentos.CanEdit(f, who), CanCopy: up != nil && who.Person != uuid.Nil && who.Person != f.Owner && !f.Hidden && !f.OwnerOff,
		CanComment: up != nil && !f.Hidden && !f.OwnerOff && (f.Visibility != fragmentos.Private || who.Person == f.Owner), CanUnhide: who.Admin && f.Hidden, OriginOwner: f.ForkedOwner, Report: reportHref(fragmentHref(f.Key))}
	if from, ok := svc.Origin(ctx, who, f); ok {
		vm.OriginHref = fragmentHref(from.Key)
	}
	for i := range f.Files {
		vm.Files = append(vm.Files, s.fragmentFileVM(ctx, f, i, false, 1, "", tableQuery{}))
	}
	vm.CommentPage, _ = strconv.Atoi(r.URL.Query().Get("pc"))
	vm.CommentPage = min(max(vm.CommentPage, 1), fragmentos.MaxComments)
	comments, more, err := svc.Comments(ctx, who, f, "", (vm.CommentPage-1)*fragmentos.CommentsPerPage, fragmentos.CommentsPerPage)
	vm.MoreComments = more
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	for _, c := range comments {
		html, err := md.Render(ctx, []byte(c.Body))
		if err != nil {
			html = ""
		}
		vm.Comments = append(vm.Comments, FragmentCommentVM{ID: c.ID.String(), Author: c.AuthorName, Agent: c.Agent, HTML: html, At: c.CreatedAt,
			Hidden: c.Hidden, CanUnhide: c.Hidden && who.Admin, CanDelete: fragmentos.CanDeleteComment(f, c, who), Report: reportHref(fragmentHref(f.Key) + "#c-" + c.ID.String())})
	}
	vm.Page = s.fragmentPage(w, r, up, f, "")
	s.render(w, r, http.StatusOK, fragmentViewPage(vm))
}

// fragmentOneFile lee el fragmento y el archivo de la dirección.
func (s *Server) fragmentOneFile(w http.ResponseWriter, r *http.Request) (*store.User, fragmentos.Fragment, int, bool) {
	up, who := s.viewer(r)
	f, err := s.frags().Get(r.Context(), who, r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return up, f, 0, false
	}
	i := slices.IndexFunc(f.Files, func(x fragmentos.File) bool { return x.Name == r.PathValue("name") })
	if i < 0 {
		s.notFound(w, r)
		return up, f, 0, false
	}
	return up, f, i, true
}

func (s *Server) fragmentFile(w http.ResponseWriter, r *http.Request) {
	up, f, i, ok := s.fragmentOneFile(w, r)
	if !ok {
		return
	}
	vm := FragmentVM{F: f, Single: true, Files: []FragmentFileVM{s.fragmentFileVM(r.Context(), f, i, r.URL.Query().Get("fuente") == "1", pageOf(r), r.URL.Query().Get("angulo"), tableQueryOf(r.URL.Query()))}}
	vm.Page = s.fragmentPage(w, r, up, f, f.Files[i].Name)
	s.render(w, r, http.StatusOK, fragmentViewPage(vm))
}

// plainFile pone las cabeceras de un contenido ajeno que el navegador no debe interpretar.
func plainFile(w http.ResponseWriter, f fragmentos.Fragment, disposition string) {
	h := w.Header()
	fragmentHeaders(w, f)
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", disposition)
}

func (s *Server) fragmentRaw(w http.ResponseWriter, r *http.Request) {
	_, f, i, ok := s.fragmentOneFile(w, r)
	if !ok {
		return
	}
	plainFile(w, f, "inline")
	_, _ = w.Write([]byte(f.Files[i].Content))
}

func (s *Server) fragmentDownload(w http.ResponseWriter, r *http.Request) {
	_, f, i, ok := s.fragmentOneFile(w, r)
	if !ok {
		return
	}
	plainFile(w, f, descargaDisposition(f.Files[i].Name))
	_, _ = w.Write([]byte(f.Files[i].Content))
}

func (s *Server) fragmentZip(w http.ResponseWriter, r *http.Request) {
	_, who := s.viewer(r)
	f, err := s.frags().Get(r.Context(), who, r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	fragmentHeaders(w, f)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", descargaDisposition("fragmento.zip"))
	z := zip.NewWriter(w)
	for _, x := range f.Files {
		out, err := z.CreateHeader(&zip.FileHeader{Name: x.Name, Method: zip.Deflate, Modified: f.UpdatedAt})
		if err != nil {
			return
		}
		if _, err := out.Write([]byte(x.Content)); err != nil {
			return
		}
	}
	_ = z.Close()
}

// ---------- historia ----------

// FragmentHistoryVM es la lista de versiones.
type FragmentHistoryVM struct {
	Page
	F         fragmentos.Fragment
	Versions  []fragmentos.Version
	CanDelete bool
}

func (s *Server) fragmentHistory(w http.ResponseWriter, r *http.Request) {
	up, who := s.viewer(r)
	svc := s.frags()
	f, err := svc.Get(r.Context(), who, r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	versions, err := svc.Versions(r.Context(), f)
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	vm := FragmentHistoryVM{F: f, Versions: versions, CanDelete: fragmentos.CanEdit(f, who) && !who.Agent}
	vm.Page = s.fragmentPage(w, r, up, f, "Historia")
	s.render(w, r, http.StatusOK, fragmentHistoryPage(vm))
}

// FragmentDiff es un archivo comparado entre dos versiones.
type FragmentDiff struct {
	Name, State    string // nuevo | eliminado | cambiado | igual
	Lines          []DiffLine
	Added, Removed int
	Hidden         int
}

// FragmentCompareVM compara dos versiones.
type FragmentCompareVM struct {
	Page
	F        fragmentos.Fragment
	From, To int
	Versions []fragmentos.Version
	Files    []FragmentDiff
}

func (s *Server) fragmentCompare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	up, who := s.viewer(r)
	svc := s.frags()
	f, err := svc.Get(ctx, who, r.PathValue("key"))
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	versions, err := svc.Versions(ctx, f)
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	vm := FragmentCompareVM{F: f, Versions: versions}
	vm.To, _ = strconv.Atoi(r.URL.Query().Get("a"))
	if vm.To == 0 {
		vm.To = f.ContentRev
	}
	vm.From, _ = strconv.Atoi(r.URL.Query().Get("de"))
	if vm.From == 0 { // la anterior que quede
		for _, v := range versions {
			if v.Rev < vm.To {
				vm.From = v.Rev
				break
			}
		}
	}
	to, err := svc.VersionAt(ctx, f, vm.To)
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	var from fragmentos.Version
	if vm.From != 0 {
		if from, err = svc.VersionAt(ctx, f, vm.From); err != nil {
			s.fragmentFail(w, r, err)
			return
		}
	}
	old := map[string]string{}
	for _, x := range from.Files {
		old[x.Name] = x.Content
	}
	diff := func(name, state, a, b string) {
		lines, added, removed, hidden := diffOf(ctx, a, b)
		vm.Files = append(vm.Files, FragmentDiff{Name: name, State: state, Lines: lines, Added: added, Removed: removed, Hidden: hidden})
	}
	for _, x := range to.Files {
		before, had := old[x.Name]
		delete(old, x.Name)
		switch {
		case !had:
			diff(x.Name, "nuevo", "", x.Content)
		case before == x.Content:
			vm.Files = append(vm.Files, FragmentDiff{Name: x.Name, State: "igual"})
		default:
			diff(x.Name, "cambiado", before, x.Content)
		}
	}
	for _, x := range from.Files {
		if _, gone := old[x.Name]; gone {
			diff(x.Name, "eliminado", x.Content, "")
		}
	}
	vm.Page = s.fragmentPage(w, r, up, f, "Comparar")
	s.render(w, r, http.StatusOK, fragmentComparePage(vm))
}

func (s *Server) fragmentVersionDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	rev, _ := strconv.Atoi(r.PathValue("rev"))
	to := fragmentHref(url.PathEscape(r.PathValue("key"))) + "/historia"
	f, err := s.frags().DeleteVersion(r.Context(), fragmentos.Of(&u), r.PathValue("key"), rev)
	if err == nil {
		s.auditFragment(r, u, audit.SnippetVersionDeleted, f.ID, map[string]any{"version": rev})
	}
	s.finish(w, r, to, fragmentErr(err), "Versión eliminada.")
}

// ---------- comentarios ----------

func (s *Server) fragmentCommentAdd(w http.ResponseWriter, r *http.Request, u store.User) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	ctx := r.Context()
	svc := s.frags()
	who := fragmentos.Of(&u)
	f, c, err := svc.AddComment(ctx, who, r.PathValue("key"), r.PostFormValue("body"))
	if err != nil {
		s.finish(w, r, fragmentHref(url.PathEscape(r.PathValue("key"))), fragmentErr(err), "")
		return
	}
	s.fragmentCommented(ctx, f, c)
	s.finish(w, r, s.commentHref(ctx, f, c.ID), nil, "")
}

// commentHref es la dirección de un comentario, en la página donde sale.
func (s *Server) commentHref(ctx context.Context, f fragmentos.Fragment, id uuid.UUID) string {
	href := fragmentHref(f.Key)
	if n, err := s.frags().CommentPage(ctx, f, id); err != nil {
		slog.WarnContext(ctx, "fragmentos: no se supo en qué página sale un comentario", "error", err)
	} else if n > 1 {
		href += "?pc=" + strconv.Itoa(n)
	}
	return href + "#c-" + id.String()
}

// fragmentCommented avisa a la dueña y a quienes ya comentaron y todavía pueden ver el fragmento.
func (s *Server) fragmentCommented(ctx context.Context, f fragmentos.Fragment, c fragmentos.Comment) {
	if s.vivo.hub == nil {
		return
	}
	targets := []uuid.UUID{f.Owner}
	if list, err := s.frags().CommentAuthors(ctx, f); err == nil {
		for _, author := range list {
			if slices.Contains(targets, author) {
				continue
			}
			if a, err := s.q.GetUser(ctx, author); err == nil && a.Kind != "agent" && fragmentos.Visible(f, fragmentos.Of(&a)) {
				targets = append(targets, a.ID)
			}
		}
	}
	except := []uuid.UUID{}
	if c.AuthorID != nil {
		except = append(except, *c.AuthorID)
	}
	if _, err := s.vivo.hub.Publish(ctx, notify.Event{Kind: notify.KindSnippetComment, Targets: targets, Except: except, Actor: c.AuthorName,
		Subject: "fragmento " + f.ID.String(), Title: c.AuthorName + " comentó en " + f.Title(), Body: md.Excerpt(c.Body, 160),
		Href: s.commentHref(ctx, f, c.ID), Key: "fragmento:" + c.ID.String(), Coalesce: true}); err != nil {
		slog.ErrorContext(ctx, "fragmentos: no se pudo avisar de un comentario", "error", err)
	}
}

func (s *Server) fragmentCommentDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	to := fragmentHref(url.PathEscape(r.PathValue("key")))
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	f, c, err := s.frags().DeleteComment(r.Context(), fragmentos.Of(&u), r.PathValue("key"), id)
	if err == nil && (c.AuthorID == nil || *c.AuthorID != u.ID) { // borrar lo de otra persona es moderar
		s.auditFragment(r, u, audit.SnippetCommentDeleted, f.ID, map[string]any{"comentario": id.String()})
	}
	s.finish(w, r, to, fragmentErr(err), "Comentario borrado.")
}

// ---------- moderación ----------

// fragmentCommentUnhide vuelve a enseñar un comentario oculto.
func (s *Server) fragmentCommentUnhide(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !u.IsInstanceAdmin {
		s.notFound(w, r)
		return
	}
	svc := s.frags()
	f, err := svc.Get(r.Context(), fragmentos.Of(&u), r.PathValue("key"))
	if err == nil {
		var c fragmentos.Comment
		if c, err = svc.CommentByID(r.Context(), id); err == nil && c.Snippet != f.ID {
			err = fragmentos.ErrNotFound
		}
	}
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	changed, err := svc.ShowComment(r.Context(), id)
	if changed {
		s.auditFragment(r, u, audit.SnippetShown, f.ID, map[string]any{"comentario": id.String()})
	}
	s.finish(w, r, s.commentHref(r.Context(), f, id), err, "El comentario vuelve a verse.")
}

// reportedHref es lo que guarda una denuncia en vez de la dirección, que en un secreto es su llave.
func reportedHref(id uuid.UUID) string { return "/moderacion/fragmento/" + id.String() }

// fragmentReported lleva a quien administra al fragmento de una denuncia.
func (s *Server) fragmentReported(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !u.IsInstanceAdmin {
		s.notFound(w, r)
		return
	}
	f, err := s.frags().ByID(r.Context(), id)
	if err != nil {
		s.fragmentFail(w, r, err)
		return
	}
	noStore(w)
	http.Redirect(w, r, fragmentHref(f.Key), http.StatusSeeOther)
}

// hideFragment oculta lo reportado: un fragmento o uno de sus comentarios.
func (s *Server) hideFragment(ctx context.Context, kind, target string, by uuid.UUID, reason string, record hideRecord) error {
	id, err := uuid.Parse(target)
	if err != nil {
		return errString("No encontramos ese fragmento.")
	}
	svc := s.frags()
	var changed bool
	if kind == "snippet" {
		changed, err = svc.Hide(ctx, id, by, reason)
	} else {
		changed, err = svc.HideComment(ctx, id)
	}
	if changed {
		record(audit.SnippetHidden, kind, id.String(), map[string]any{"motivo": reason})
	}
	return err
}
