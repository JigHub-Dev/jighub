package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Importar issues desde un archivo CSV (docs/diseno/importar-issues-csv.md): subir, elegir columnas, ver la vista previa e
// importar. El permiso es el de importar de GitHub y GitLab (project.settings), la importación corre en el mismo gestor y se
// sigue en la misma página de avance. El archivo queda en memoria, solo para quien lo subió, mientras elige.

const (
	issueCSVPath      = "/issues/importar/csv"
	issueCSVBodyLimit = issueimport.CSVMaxBytes + 64<<10
	csvMemoryWait     = 20 * time.Second
)

// isIssueCSVUpload dice si la ruta es la de subir un CSV de issues.
func isIssueCSVUpload(path string) bool { return strings.HasSuffix(path, issueCSVPath) }

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		b := "/{org}/{proj}" + issueCSVPath
		p.HandleFunc("GET "+b, s.project(s.issueCSVForm))
		p.HandleFunc("POST "+b, s.project(s.uploadWriter(authz.ProjectSettings, issueCSVBodyLimit, s.issueCSVUpload)))
		p.HandleFunc("GET "+b+"/{id}", s.project(s.issueCSVPreview))
		p.HandleFunc("POST "+b+"/{id}/importar", s.project(s.writer(authz.ProjectSettings, s.issueCSVStart)))
	})
}

// IssueCSVFormVM es el dato del formulario de subida.
type IssueCSVFormVM struct {
	Page
	Base string // /org/proyecto/issues
}

// IssueCSVPreviewVM es el dato de la elección de columnas y la vista previa.
type IssueCSVPreviewVM struct {
	Page
	Base    string
	ID      string
	File    *issueimport.CSVFile
	Map     issueimport.CSVMapping
	Preview issueimport.CSVPreview
	Problem string // por qué no hay vista previa
	// Types dice qué pasará con cada tipo del archivo en la organización del proyecto.
	Types []CSVTypeFate
	// People son los asignados del archivo, para emparejarlos; Refused, por qué no arrancó lo que se pidió.
	People  []CSVPersonPick
	Refused string
}

// CSVPersonPick es un asignado del archivo y lo que sale escrito en su campo: el handle del miembro que se llama igual, o lo
// que ya había tecleado quien importa.
type CSVPersonPick struct {
	issueimport.CSVPerson
	Handle string
}

// CSVTypeFate es un tipo del archivo: con qué tipo de aquí entra (vacío: no existe y esas filas entran sin tipo).
type CSVTypeFate struct {
	issueimport.CSVType
	Here string
}

func (s *Server) issueCSVForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	pg, err := s.issuePage0(r.Context(), ref, u, "Importar un CSV", Crumb{Label: "Importar", Href: ref.Base() + "/issues/importar"}, Crumb{Label: "CSV"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, issueCSVForm(IssueCSVFormVM{Page: pg, Base: ref.Base() + "/issues"}))
}

// csvMemory aparta lo que cuesta partir un archivo.
func csvMemory(ctx context.Context) (func(), error) {
	wait, cancel := context.WithTimeout(ctx, csvMemoryWait)
	defer cancel()
	free, err := tope.Heavy.Lend(wait, issueimport.CSVMemory)
	if err != nil {
		return nil, errString("El servidor está ocupado con otros trabajos grandes. Espera unos segundos y prueba otra vez.")
	}
	return free, nil
}

// readCSVPart saca el archivo del formulario, sin pasar por el disco.
func readCSVPart(body io.Reader, boundary string) (name string, data []byte, err error) {
	mr := multipart.NewReader(body, boundary)
	for range 8 {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, err
		}
		if part.FormName() != "archivo" || part.FileName() == "" {
			if _, err := io.Copy(io.Discard, part); err != nil {
				return "", nil, err
			}
			continue
		}
		data, err = io.ReadAll(io.LimitReader(part, issueimport.CSVMaxBytes+1))
		return part.FileName(), data, err
	}
	return "", nil, errString("El formulario no trae un archivo.")
}

func (s *Server) issueCSVUpload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	noStore(w)
	if s.refuseFull(w, r, &u) {
		return
	}
	ctx := r.Context()
	form := ref.Base() + issueCSVPath
	body, _ := ctx.Value(uploadBodyKey{}).(io.Reader)
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if body == nil || err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.finish(w, r, form, errString("El formulario no trae un archivo."), "")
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
		s.finish(w, r, form, errString("Hay otras subidas en marcha: espera a que termine alguna."), "")
		return
	}
	defer free()
	id, err := s.keepCSV(ctx, body, params["boundary"], ref, u)
	_, _ = io.Copy(io.Discard, body)              // que el navegador reciba la respuesta y no un corte de conexión
	r = r.WithContext(context.WithoutCancel(ctx)) // un plazo de lectura vencido cancela la petición
	var tooBig *http.MaxBytesError
	var known errString
	switch {
	case err == nil:
		http.Redirect(w, r, form+"/"+id, http.StatusSeeOther)
	case errors.As(err, &tooBig):
		s.finish(w, r, form, errString("El archivo pasa de "+strconv.Itoa(issueimport.CSVMaxBytes>>20)+" MiB. Pártelo en varios: lo ya importado no se duplica."), "")
	case errors.As(err, &known), errors.Is(err, issueimport.ErrCSV):
		s.finish(w, r, form, errString(err.Error()), "")
	default:
		s.logErr(r, err)
		s.finish(w, r, form, errString("No se pudo leer el archivo. Vuelve a subirlo."), "")
	}
}

// keepCSV lee el archivo, lo comprueba y lo deja a la espera.
func (s *Server) keepCSV(ctx context.Context, body io.Reader, boundary string, ref ProjectRef, u store.User) (string, error) {
	name, data, err := readCSVPart(body, boundary)
	if err != nil {
		return "", err
	}
	release, err := csvMemory(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	file, err := issueimport.ReadCSV(name, data)
	if err != nil {
		return "", err
	}
	return s.importManager().KeepCSV(file, ref.Project.ID, u.ID), nil
}

// csvMapping lee las columnas elegidas de un formulario o de la dirección.
func csvMapping(v url.Values) issueimport.CSVMapping {
	col := func(k string) int {
		n, err := strconv.Atoi(v.Get(k))
		if err != nil || n < 0 || n >= issueimport.CSVMaxColumns {
			return -1
		}
		return n
	}
	m := issueimport.CSVMapping{Title: col("t"), Body: col("b"), Status: col("s"), Milestone: col("h"), Date: col("f"), Author: col("a"), ID: col("i"), Type: col("y")}
	cols := func(k string) (out []int) {
		seen := map[int]bool{}
		for _, x := range v[k] {
			if n, err := strconv.Atoi(x); err == nil && n >= 0 && n < issueimport.CSVMaxColumns && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
		return out
	}
	m.Labels, m.Closed, m.Assignees, m.Comments = cols("l"), cols("z"), cols("g"), cols("c")
	m.Estimates, m.Dues = cols("e"), cols("u")
	m.Parents, m.Blockers, m.Blocks = cols("p"), cols("q"), cols("k")
	return m
}

// csvPeople lee lo emparejado a mano: pn<i> es el asignado tal como viene en el archivo y pv<i>, lo tecleado.
func csvPeople(v url.Values) map[string]string {
	out := map[string]string{}
	for n := range issueimport.CSVMaxPeople {
		if name := v.Get("pn" + strconv.Itoa(n)); name != "" {
			out[name] = issueimport.Clip(strings.TrimSpace(v.Get("pv"+strconv.Itoa(n))), 200)
		}
	}
	return out
}

func csvQuery(m issueimport.CSVMapping) string {
	v := url.Values{"v": {"1"}}
	for k, n := range map[string]int{"t": m.Title, "b": m.Body, "s": m.Status, "h": m.Milestone, "f": m.Date, "a": m.Author, "i": m.ID, "y": m.Type} {
		v.Set(k, strconv.Itoa(n))
	}
	for k, list := range map[string][]int{"l": m.Labels, "z": m.Closed, "g": m.Assignees, "c": m.Comments, "e": m.Estimates, "u": m.Dues, "p": m.Parents, "q": m.Blockers, "k": m.Blocks} {
		for _, n := range list {
			v.Add(k, strconv.Itoa(n))
		}
	}
	return v.Encode()
}

// csvUploaded devuelve el archivo que subió u en este proyecto, o manda a subirlo otra vez.
func (s *Server) csvUploaded(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) (*issueimport.CSVFile, bool) {
	file, ok := s.importManager().CSVUpload(r.PathValue("id"), ref.Project.ID, u.ID)
	if !ok {
		s.finish(w, r, ref.Base()+issueCSVPath, errString("Ese archivo ya no está: vuelve a subirlo."), "")
	}
	return file, ok
}

func (s *Server) issueCSVPreview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.importGate(w, r, ref, u) {
		return
	}
	file, ok := s.csvUploaded(w, r, ref, *u)
	if !ok {
		return
	}
	mapping := file.Propose()
	if q := r.URL.Query(); q.Get("v") == "1" {
		mapping = csvMapping(q)
	}
	s.renderCSVPreview(w, r, ref, u, file, mapping, nil, "")
}

// renderCSVPreview pinta las columnas elegidas, los asignados y lo que pasaría. typed es lo ya tecleado al emparejar y
// refused, por qué no arrancó.
func (s *Server) renderCSVPreview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, file *issueimport.CSVFile, mapping issueimport.CSVMapping, typed map[string]string, refused string) {
	pg, err := s.issuePage0(r.Context(), ref, u, "Elegir columnas", Crumb{Label: "Importar", Href: ref.Base() + "/issues/importar"}, Crumb{Label: "CSV", Href: ref.Base() + issueCSVPath})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := IssueCSVPreviewVM{Page: pg, Base: ref.Base() + "/issues", ID: file.ID, File: file, Map: mapping, Refused: refused}
	release, err := csvMemory(r.Context())
	if err == nil {
		vm.Preview, err = file.Preview(vm.Map, s.importManager().Now())
		release()
	}
	if err != nil {
		vm.Problem = err.Error()
	}
	if len(vm.Preview.Types) > 0 {
		have, err := s.issues.Types(r.Context(), ref.Project.OrgID)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		for _, t := range vm.Preview.Types {
			fate := CSVTypeFate{CSVType: t}
			if here, ok := issues.MatchType(have, t.Name); ok {
				fate.Here = here.Name
			}
			vm.Types = append(vm.Types, fate)
		}
	}
	for _, person := range vm.Preview.People {
		pick := CSVPersonPick{CSVPerson: person}
		if v, ok := typed[person.Name]; ok {
			pick.Handle = v
		} else {
			handle, ok, err := s.issues.MemberHandle(r.Context(), convProject(ref), person.Name)
			if err != nil {
				s.jigdFail(w, r, err)
				return
			}
			if ok {
				pick.Handle = handle
			}
		}
		vm.People = append(vm.People, pick)
	}
	status := http.StatusOK
	if refused != "" {
		status = http.StatusUnprocessableEntity
	}
	s.render(w, r, status, issueCSVPreview(vm))
}

func (s *Server) issueCSVStart(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	noStore(w)
	if s.refuseFull(w, r, &u) || !s.formOrFail(w, r) {
		return
	}
	file, ok := s.csvUploaded(w, r, ref, u)
	if !ok {
		return
	}
	mapping := csvMapping(r.PostForm)
	back := ref.Base() + issueCSVPath + "/" + file.ID + "?" + csvQuery(mapping)
	// Un nombre mal escrito no arranca nada: lo ya importado no se vuelve a tocar, así que no habría segunda oportunidad.
	mapping.People = csvPeople(r.PostForm)
	var wrong []string
	for _, typed := range mapping.People {
		for _, h := range issueimport.SplitHandles(typed) {
			_, ok, err := s.issues.MemberHandle(r.Context(), convProject(ref), h)
			if err != nil {
				s.jigdFail(w, r, err)
				return
			}
			if !ok && !slices.Contains(wrong, h) {
				wrong = append(wrong, h)
			}
		}
	}
	if len(wrong) > 0 {
		slices.Sort(wrong)
		s.renderCSVPreview(w, r, ref, &u, file, mapping, mapping.People,
			"No se importó nada. No son miembros que puedan leer este proyecto: «"+strings.Join(wrong[:min(len(wrong), 10)], "», «")+"». Corrígelos o deja el campo vacío.")
		return
	}
	if s.mig != nil { // con una migración viva no arranca; el turno se retiene hasta que la importación queda anotada
		release, err := s.mig.Claim(r.Context(), u.ID)
		if accounts.KindOf(err) != 0 {
			s.finish(w, r, back, errString(err.Error()), "")
			return
		} else if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		defer release()
	}
	m := s.importManager()
	free, err := csvMemory(r.Context())
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	source, err := file.Source(mapping, m.Now)
	free()
	if err != nil {
		s.finish(w, r, back, errString(err.Error()), "")
		return
	}
	run, err := m.Start(r.Context(), convProject(ref), issueimport.StartInput{
		Check: s.importCheck(u.ID, ref.Project.ID), Source: source, IncludeClosed: true, By: u.Handle, ByID: u.ID, From: tope.OriginKey(clientIP(r)),
	})
	switch {
	case errors.Is(err, issueimport.ErrBusy):
		s.avisoSet(w, "aviso", err.Error())
		http.Redirect(w, r, ref.Base()+"/issues/importar/run/"+run.ID, http.StatusSeeOther)
		return
	case errors.Is(err, issueimport.ErrPerson), errors.Is(err, issueimport.ErrTooMany):
		s.finish(w, r, back, errString(err.Error()), "")
		return
	case err != nil:
		s.logErr(r, err)
		s.finish(w, r, back, errString("No pude empezar la importación. Vuelve a intentarlo."), "")
		return
	}
	m.DropCSV(file.ID)
	s.audit.Log(r.Context(), audit.Event{
		OrgID: &ref.Project.OrgID, Action: auditIssuesImportStart, ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
		Detail: map[string]any{"origen": run.Kind, "repo": run.Repo},
	}.By(authz.ActorOf(u)))
	http.Redirect(w, r, ref.Base()+"/issues/importar/run/"+run.ID, http.StatusSeeOther)
}
