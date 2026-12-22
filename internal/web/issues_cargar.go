package web

// «Importar de otra instalación»: subir el archivo de issues, ver lo que trae, confirmar y decir quién es quién. El trabajo y
// sus reglas están en internal/issueload.

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/issuefile"
	"jighub/internal/issueload"
	"jighub/internal/jobs"
	"jighub/internal/store"
)

const (
	issueLoadPath = "/issues/importar-jighub"
	// issueLoadBodyLimit es el archivo más las cabeceras del formulario.
	issueLoadBodyLimit = int64(256<<20) + 64<<10
)

// isIssueLoadUpload dice si la ruta es la de subir un archivo de issues.
func isIssueLoadUpload(path string) bool { return strings.HasSuffix(path, issueLoadPath) }

// issueFileTools conecta la API de exportar e importar con los mismos servicios, puestos y ritmo de subida que la web.
func (s *Server) issueFileTools() api.IssueFileTools {
	return api.IssueFileTools{Exports: s.IssueExports, Loads: s.IssueLoads, MaxBody: issueLoadBodyLimit,
		Slot: func(user, org uuid.UUID, ip string) (func(), bool) {
			if s.cfg.Mode != config.ModeCloud {
				org = uuid.Nil
			}
			return s.attaching.take(user, org, ip)
		},
		Body: func(w http.ResponseWriter, body io.Reader) io.Reader {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadReadTime + writeBudget))
			return paced(w, body)
		},
	}
}

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}" + issueLoadPath
		p.HandleFunc("GET "+b, s.project(s.issueLoadPage))
		p.HandleFunc("GET "+b+"/estado", s.project(s.issueLoadStatus))
		p.HandleFunc("POST "+b, s.project(s.uploadWriter(authz.ProjectSettings, issueLoadBodyLimit, s.issueLoadUpload)))
		p.HandleFunc("POST "+b+"/run/{id}/confirmar", s.project(s.writer(authz.ProjectSettings, s.issueLoadConfirm)))
		p.HandleFunc("POST "+b+"/run/{id}/descartar", s.project(s.writer(authz.ProjectSettings, s.issueLoadDiscard)))
		p.HandleFunc("POST "+b+"/nombres", s.project(s.writer(authz.ProjectSettings, s.issueLoadPropose)))
		p.HandleFunc("POST "+b+"/nombres/confirmar", s.project(s.writer(authz.ProjectRead, s.issueLoadAccept)))
		p.HandleFunc("POST "+b+"/nombres/quitar", s.project(s.writer(authz.ProjectRead, s.issueLoadUnlink)))
	})
	auditLabels[audit.IssueLoadUploaded] = "Subió un archivo de issues"
	auditLabels[audit.IssueLoadConfirmed] = "Confirmó importar un archivo de issues"
	auditLabels[audit.IssueLoadDone] = "Se importó un archivo de issues"
	auditLabels[audit.IssueLoadFailed] = "No se importó un archivo de issues"
	auditLabels[audit.IssueLoadDiscarded] = "Descartó un archivo de issues"
	auditLabels[audit.IssueLoadLinked] = "Confirmó que un autor importado es su cuenta"
	auditLabels[audit.IssueLoadUnlinked] = "Desenlazó un autor importado"
}

// IssueLoads es el servicio de importación de archivos de este servidor (lo usan las páginas y la cola).
func (s *Server) IssueLoads() *issueload.Service {
	return &issueload.Service{
		Pool: s.pool, Q: s.q, Authz: s.authz, Conv: s.conv, Space: s.space, Audit: s.audit, Dir: s.cfg.DataDir,
		Images: s.cfg.IssueImages,
		Enqueue: func(ctx context.Context, id uuid.UUID, phase string) error {
			if s.jobs == nil {
				return errors.New("sin cola de trabajos")
			}
			return jobs.EnqueueIssueLoad(ctx, s.jobs, id, phase)
		},
	}
}

// IssueLoadVM es la página de importar un archivo.
type IssueLoadVM struct {
	Page  Page
	Base  string // /org/proyecto/issues
	Admin bool
	Empty bool
	Runs  []IssueLoadRow
	Names []IssueLoadName // solo para quien mantiene
	Mine  []issueload.Link
}

// IssueLoadRow es un archivo subido.
type IssueLoadRow struct {
	ID          string
	State       string
	Error       string
	Source      string
	ExportedBy  string
	ExportedAt  time.Time
	Asked       time.Time
	Issues      int
	Comments    int
	Neutralised int
	// Untyped entran sin tipo porque aquí no hay uno con ese nombre; UnknownTypes son esos nombres, tal como los dice el archivo.
	Untyped      int
	UnknownTypes []string
	// Images son las imágenes que entran; ImagesLost, las referencias que se quedan sin ella.
	Images     int
	ImagesLost int
	Own        bool // lo subió quien mira: es quien puede confirmarlo
}

// IssueLoadName es un nombre del origen con lo que se sabe de él.
type IssueLoadName struct {
	Name  string
	Total int
	Links []issueload.Link
}

func waitingState(state string) bool {
	return state == "uploaded" || state == "checked" || state == "confirmed"
}

// Pending dice si hay algo en marcha: la página se vuelve a pedir mientras tanto.
func (vm IssueLoadVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "uploaded" || x.State == "confirmed" {
			return true
		}
	}
	return false
}

// CanUpload dice si se enseña el formulario de subida.
func (vm IssueLoadVM) CanUpload() bool {
	for _, x := range vm.Runs {
		if waitingState(x.State) {
			return false
		}
	}
	return vm.Admin && vm.Empty
}

func (s *Server) loadRows(ctx context.Context, p store.Project, u store.User) ([]IssueLoadRow, error) {
	rows, err := s.q.ListFileImports(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]IssueLoadRow, len(rows))
	for i, x := range rows {
		out[i] = IssueLoadRow{ID: x.ID.String(), State: issueload.ShownState(x, time.Now()), Error: x.Error, Source: x.Source, ExportedBy: x.ExportedBy,
			ExportedAt: x.ExportedAt.Time, Asked: x.CreatedAt.Time, Issues: int(x.Issues), Comments: int(x.Comments),
			Neutralised: int(x.Neutralised), Untyped: int(x.Untyped), UnknownTypes: x.UnknownTypes,
			Images: int(x.Images), ImagesLost: int(x.ImagesLost), Own: x.RequestedBy == u.ID}
	}
	return out, nil
}

// loadAdmin dice si u es una persona que mantiene el proyecto.
func (s *Server) loadAdmin(r *http.Request, ref ProjectRef, u store.User) bool {
	return u.Kind != "agent" && s.authz.Can(r.Context(), authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(ref.Project))
}

func (s *Server) issueLoadPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	svc := s.IssueLoads()
	links, err := svc.Links(ctx, ref.Project)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la importación", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	vm := IssueLoadVM{Base: ref.Base() + "/issues", Admin: s.loadAdmin(r, ref, *u)}
	for _, l := range links {
		if l.UserID == u.ID && u.Kind != "agent" {
			vm.Mine = append(vm.Mine, l)
		}
	}
	// Quien no mantiene el proyecto solo tiene aquí lo que le proponen a su cuenta.
	if !vm.Admin && len(vm.Mine) == 0 {
		s.deny(w, r, ref)
		return
	}
	if vm.Admin && !s.confirmedFor(w, r, *u, ref.Base()+issueLoadPath) {
		return
	}
	noStore(w)
	pg, err := s.issuePage0(ctx, ref, u, "Importar de otra instalación", Crumb{Label: "Importar de otra instalación"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm.Page = pg
	if vm.Admin {
		if vm.Empty, err = svc.Empty(ctx, ref.Project); err == nil {
			vm.Runs, err = s.loadRows(ctx, ref.Project, *u)
		}
		names, nerr := svc.Names(ctx, ref.Project)
		if err == nil {
			err = nerr
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la importación", "Es un fallo nuestro; mira el registro del servidor.")
			return
		}
		for _, n := range names {
			x := IssueLoadName{Name: n.Name, Total: int(n.Total)}
			for _, l := range links {
				if l.Name == n.Name {
					x.Links = append(x.Links, l)
				}
			}
			vm.Names = append(vm.Names, x)
		}
	}
	s.render(w, r, http.StatusOK, issueLoadView(vm))
}

func (s *Server) issueLoadStatus(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil || !s.loadAdmin(r, ref, *u) {
		s.notFound(w, r)
		return
	}
	noStore(w)
	runs, err := s.loadRows(r.Context(), ref.Project, *u)
	if err != nil {
		http.Error(w, "No pudimos leer la importación.", http.StatusInternalServerError)
		return
	}
	s.render(w, r, http.StatusOK, issueLoadList(IssueLoadVM{Base: ref.Base() + "/issues", Admin: true, Runs: runs}))
}

// loadSaid deja el aviso de lo que pasó y vuelve a la página.
func (s *Server) loadSaid(w http.ResponseWriter, r *http.Request, ref ProjectRef, err error, ok string) {
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		s.avisoSet(w, "ok", ok)
	case errors.As(err, &tooBig):
		s.avisoSet(w, "peligro", "El archivo es demasiado grande.")
	case errors.Is(err, issueload.ErrNotAllowed), errors.Is(err, issueload.ErrNotEmpty), errors.Is(err, issueload.ErrBusy),
		errors.Is(err, issueload.ErrNotFound), errors.Is(err, issueload.ErrNotReady), errors.Is(err, issueload.ErrNoPerson),
		errors.Is(err, issueload.ErrNoName), errors.Is(err, issueload.ErrTaken), errors.Is(err, issuefile.ErrInvalid),
		errors.Is(err, authz.ErrDiskFull):
		s.avisoSet(w, "aviso", err.Error())
	default:
		s.logErr(r, err)
		s.avisoSet(w, "peligro", messageFor(r.Context(), err, "No se pudo completar."))
	}
	http.Redirect(w, r, ref.Base()+issueLoadPath, http.StatusSeeOther)
}

func (s *Server) issueLoadUpload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	if u.Kind == "agent" {
		s.deny(w, r, ref)
		return
	}
	body, _ := ctx.Value(uploadBodyKey{}).(io.Reader)
	if !s.confirmedFor(w, r, u, ref.Base()+issueLoadPath) {
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if body == nil || err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.loadSaid(w, r, ref, issuefile.Invalid("el formulario no trae un archivo"), "")
		return
	}
	body = paced(w, body) // ritmo mínimo y plazo que se renueva, como las demás subidas
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadReadTime + writeBudget))
	var org uuid.UUID
	if s.cfg.Mode == config.ModeCloud {
		org = ref.Org.ID
	}
	free, ok := s.attaching.take(u.ID, org, clientIP(r))
	if !ok {
		_, _ = io.Copy(io.Discard, body)
		s.loadSaid(w, r.WithContext(context.WithoutCancel(ctx)), ref,
			issuefile.Invalid("hay otras subidas en marcha; espera a que termine alguna"), "")
		return
	}
	defer free()
	extra := &extraBudget{r: body, left: attachExtraBytes}
	mr := multipart.NewReader(extra, params["boundary"])
	err = issuefile.Invalid("el formulario no trae un archivo")
	for others := 0; others <= attachExtraParts; others++ {
		part, perr := mr.NextPart()
		if perr != nil {
			if !errors.Is(perr, io.EOF) {
				err = perr
			}
			break
		}
		if part.FormName() != "archivo" || part.FileName() == "" {
			if _, cerr := io.Copy(io.Discard, part); cerr != nil {
				err = cerr
				break
			}
			continue
		}
		extra.inFile, extra.left = true, extra.left+multipartBuffer
		_, err = s.IssueLoads().Receive(ctx, ref.Project, u, part, clientIP(r))
		extra.inFile = false
		break
	}
	free()
	_, _ = io.Copy(io.Discard, body) // que el navegador reciba la respuesta y no un corte de conexión
	s.loadSaid(w, r.WithContext(context.WithoutCancel(ctx)), ref, err, "Archivo recibido. Se está comprobando.")
}

func (s *Server) issueLoadConfirm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.confirmedFor(w, r, u, ref.Base()+issueLoadPath) || s.refuseFull(w, r, &u) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.IssueLoads().Confirm(r.Context(), ref.Project, u, id, clientIP(r))
	s.loadSaid(w, r, ref, err, "Importando. Puedes cerrar esta página y volver luego.")
}

func (s *Server) issueLoadDiscard(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.IssueLoads().Discard(r.Context(), ref.Project, u, id, clientIP(r))
	s.loadSaid(w, r, ref, err, "Archivo descartado.")
}

func (s *Server) issueLoadPropose(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.IssueLoads().Propose(r.Context(), ref.Project, u, r.PostFormValue("name"), r.PostFormValue("handle"))
	s.loadSaid(w, r, ref, err, "Propuesto. Falta que esa persona lo confirme en esta página; no se le manda aviso.")
}

func (s *Server) issueLoadAccept(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	err := s.IssueLoads().Accept(r.Context(), ref.Project, u, r.PostFormValue("name"), clientIP(r))
	s.loadSaid(w, r, ref, err, "Enlazado. Junto a ese nombre se ve ahora tu usuario.")
}

func (s *Server) issueLoadUnlink(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PostFormValue("user"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	name := r.PostFormValue("name")
	err = s.IssueLoads().Unlink(r.Context(), ref.Project, u, name, id, clientIP(r))
	// Quien no mantiene el proyecto y ya no tiene nada propuesto no puede volver a la página.
	if err == nil && id == u.ID && !s.loadAdmin(r, ref, u) {
		s.avisoSet(w, "ok", "Quitado.")
		http.Redirect(w, r, ref.Base()+"/issues", http.StatusSeeOther)
		return
	}
	s.loadSaid(w, r, ref, err, "Quitado.")
}
