package web

// El protocolo de PyPI bajo /registry/pypi/{org}/: la subida «legacy» en multipart (twine, `uv publish`) en la raíz y el
// índice «simple» (PEP 503, y su JSON de PEP 691) en simple/, que es lo que leen pip y uv.

import (
	"context"
	"crypto/md5" // #nosec G501 -- solo se comprueba la suma que mande el cliente; la integridad va en SHA-256
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/blake2b"

	"jighub/internal/authz"
	"jighub/internal/nombres"
	"jighub/internal/packages"
	"jighub/internal/store"
)

const (
	pypiFieldMax  = 1 << 20 // un campo de texto: la descripción es el README
	pypiFieldsMax = 2 << 20 // todos juntos
	pypiParts     = 2000

	pypiJSON = "application/vnd.pypi.simple.v1+json"
	pypiHTML = "application/vnd.pypi.simple.v1+html"

	pypiTrashed = "En la papelera del proyecto." // idioma: no (va al cliente de paquetes)

	needPyPIToken = "Para publicar hace falta un token con package.publish como contraseña, con el usuario __token__ " + // idioma: no (va al cliente de paquetes)
		"(UV_PUBLISH_TOKEN con uv; TWINE_USERNAME y TWINE_PASSWORD con twine)." // idioma: no (va al cliente de paquetes)
)

func pypiBodyLimit(string) int64 { return packages.MaxPyPIFile + pypiFieldsMax + 64<<10 }

// pypiRoute es /registry/pypi/{org}/…
func (s *Server) pypiRoute(w http.ResponseWriter, c regCall, rest string) {
	r := c.r
	segs := strings.Split(rest, "/")
	org, tail := segs[0], segs[1:]
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	upload := len(tail) == 0 || len(tail) == 1 && tail[0] == ""
	switch {
	case upload && r.Method == http.MethodPost:
		s.pypiPublish(w, c, org)
	case !read:
		regError(w, &packages.Error{Status: http.StatusMethodNotAllowed, Code: "method_not_allowed",
			Msg: "Se publica con POST a " + packages.PyPIPath + "organización/ (twine upload, uv publish); el resto solo se lee."}) // idioma: no (va al cliente de paquetes)
	case upload:
		regError(w, packages.ErrNotFound)
	// Las redirecciones son solo de forma: no dicen nada de lo que hay.
	case tail[0] == "simple" && len(tail) == 1:
		pypiRedirect(w, "simple/")
	case tail[0] == "simple" && len(tail) == 2 && tail[1] == "":
		s.pypiProjects(w, c, org)
	case tail[0] == "simple" && (len(tail) == 2 || len(tail) == 3 && tail[2] == ""):
		name, ok := packages.PyPIName(tail[1])
		switch {
		case !ok:
			regError(w, packages.ErrNotFound)
		case len(tail) == 2:
			pypiRedirect(w, name+"/")
		case name != tail[1]:
			pypiRedirect(w, "../"+name+"/")
		default:
			s.pypiFiles(w, c, org, name)
		}
	case tail[0] == "files" && len(tail) == 3:
		s.pypiDownload(w, c, org, tail[1], tail[2])
	default:
		regError(w, packages.ErrNotFound)
	}
}

func pypiRedirect(w http.ResponseWriter, to string) {
	// A mano: http.Redirect la volvería absoluta.
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusMovedPermanently)
}

// pypiNotSeen es notSeen con las palabras de pip y uv: lo mismo exista o no.
func pypiNotSeen(actor authz.Actor, err error) error {
	if actor.IsAnonymous() && errors.Is(err, packages.ErrNotFound) {
		return &packages.Error{Status: http.StatusNotFound, Code: "not_found", Msg: "No existe ese paquete, o es privado y falta el token " + // idioma: no (va al cliente de paquetes)
			"(en pip y uv, --index-url https://__token__:${JIGHUB_TOKEN}@servidor" + packages.PyPIPath + "organización/simple/)."} // idioma: no (va al cliente de paquetes)
	}
	return err
}

// ---------- el índice ----------

// pypiAccept elige la forma del índice según Accept. Sin nada que entienda, HTML.
func pypiAccept(header string) string {
	best, bestQ := "text/html", 0.0
	for _, item := range strings.Split(header, ",") {
		kind, params, err := mime.ParseMediaType(strings.TrimSpace(item))
		if err != nil {
			continue
		}
		q := 1.0
		if v, err := strconv.ParseFloat(params["q"], 64); err == nil {
			q = v
		}
		switch kind {
		case pypiJSON, "application/vnd.pypi.simple.latest+json":
			kind = pypiJSON
		case pypiHTML, "application/vnd.pypi.simple.latest+html":
			kind = pypiHTML
		case "text/html", "*/*":
			kind = "text/html"
		default:
			continue
		}
		if q > bestQ {
			best, bestQ = kind, q
		}
	}
	return best
}

func pypiSend(w http.ResponseWriter, kind string, body []byte) {
	h := w.Header()
	if kind == "text/html" {
		kind += "; charset=utf-8"
	}
	h.Set("Content-Type", kind)
	h.Set("Vary", "Accept")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

func pypiPage(title, links string) []byte {
	return []byte("<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"><meta name=\"pypi:repository-version\" content=\"1.1\"><title>" +
		title + "</title></head><body>\n" + links + "</body></html>\n")
}

var pypiMeta = map[string]string{"api-version": "1.1"}

// pypiProjects es la raíz del índice: los paquetes de la organización que quien pide puede leer.
func (s *Server) pypiProjects(w http.ResponseWriter, c regCall, orgSlug string) {
	ctx := c.r.Context()
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		regError(w, pypiNotSeen(c.actor, packages.ErrNotFound))
		return
	}
	list, err := s.pkgs.List(ctx, org.ID, uuid.Nil)
	if err != nil {
		regError(w, err)
		return
	}
	names, readable := []string{}, map[uuid.UUID]bool{}
	for _, x := range list {
		if x.Format != packages.PyPI {
			continue
		}
		ok, seen := readable[x.ProjectID]
		if !seen {
			p, err := s.q.GetProjectByID(ctx, x.ProjectID)
			if err == nil && p.JigdDoubtMs == nil && s.authz.Can(ctx, c.actor, authz.PackageRead, authz.ProjectRes(p)) {
				closed, err := s.pkgs.Suspended(ctx, p)
				if err != nil {
					regError(w, err)
					return
				}
				ok = !closed
			}
			readable[x.ProjectID] = ok
		}
		if ok {
			names = append(names, x.Name)
		}
	}
	// Sin nada que enseñar, a quien no es de la organización se le responde como si no existiera.
	if len(names) == 0 {
		if role, err := s.authz.OrgRole(ctx, c.actor, org.ID); err != nil || role == authz.RoleNone {
			regError(w, pypiNotSeen(c.actor, packages.ErrNotFound))
			return
		}
	}
	kind := pypiAccept(c.r.Header.Get("Accept"))
	if kind == pypiJSON {
		projects := []map[string]string{}
		for _, n := range names {
			projects = append(projects, map[string]string{"name": n})
		}
		body, err := json.Marshal(map[string]any{"meta": pypiMeta, "projects": projects})
		if err != nil {
			regError(w, err)
			return
		}
		pypiSend(w, kind, body)
		return
	}
	var links strings.Builder
	for _, n := range names {
		links.WriteString(`<a href="` + n + `/">` + n + "</a><br>\n")
	}
	pypiSend(w, kind, pypiPage("Simple index", links.String()))
}

type pypiLink struct {
	Filename       string            `json:"filename"`
	URL            string            `json:"url"`
	Hashes         map[string]string `json:"hashes"`
	RequiresPython string            `json:"requires-python,omitempty"`
	Size           int64             `json:"size"`
	Uploaded       string            `json:"upload-time"`
	Yanked         string            `json:"yanked,omitempty"`
}

// pypiFiles es la página de un paquete. Uno que se ve y ya no tiene archivos contesta una página vacía, no 404: con 404, uv
// pasaría al índice siguiente y podría instalar otro paquete del mismo nombre.
func (s *Server) pypiFiles(w http.ResponseWriter, c regCall, org, name string) {
	ctx := c.r.Context()
	found, vs, err := s.pypiVisible(ctx, c.actor, org, name)
	if err != nil {
		regError(w, pypiNotSeen(c.actor, err))
		return
	}
	requires, err := s.pkgs.PyPIRequires(ctx, found.pkg.ID)
	if err != nil {
		regError(w, err)
		return
	}
	versions, files := []string{}, []pypiLink{}
	slices.Reverse(vs) // la más vieja primero
	for _, v := range vs {
		if !v.Retracted.IsZero() {
			continue
		}
		versions = append(versions, v.Version)
		for _, f := range v.Files {
			l := pypiLink{Filename: f.Name, URL: "../../files/" + name + "/" + f.Name, Hashes: map[string]string{"sha256": f.SHA256},
				RequiresPython: requires[v.Version], Size: f.Size, Uploaded: s.pkgs.FileTime(v, f).UTC().Format("2006-01-02T15:04:05.000000Z")}
			if !v.Trashed.IsZero() { // PEP 592: no se elige de nuevas; quien fija el número la sigue instalando
				l.Yanked = pypiTrashed
			}
			files = append(files, l)
		}
	}
	kind := pypiAccept(c.r.Header.Get("Accept"))
	if kind == pypiJSON {
		body, err := json.Marshal(map[string]any{"meta": pypiMeta, "name": name, "versions": versions, "files": files})
		if err != nil {
			regError(w, err)
			return
		}
		pypiSend(w, kind, body)
		return
	}
	var links strings.Builder
	for _, f := range files {
		links.WriteString(`<a href="` + html.EscapeString(f.URL) + "#sha256=" + f.Hashes["sha256"] + `"`)
		if f.RequiresPython != "" {
			links.WriteString(` data-requires-python="` + html.EscapeString(f.RequiresPython) + `"`)
		}
		if f.Yanked != "" {
			links.WriteString(` data-yanked="` + html.EscapeString(f.Yanked) + `"`)
		}
		links.WriteString(">" + html.EscapeString(f.Filename) + "</a><br>\n")
	}
	pypiSend(w, kind, pypiPage("Links for "+name, links.String()))
}

func (s *Server) pypiVisible(ctx context.Context, actor authz.Actor, org, name string) (pkgFound, []packages.Version, error) {
	found, err := s.visiblePackage(ctx, actor, org, packages.PyPI, name)
	if err != nil {
		return found, nil, err
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	return found, vs, err
}

func (s *Server) pypiDownload(w http.ResponseWriter, c regCall, org, name, file string) {
	_, vs, err := s.pypiVisible(c.r.Context(), c.actor, org, name)
	if err != nil {
		regError(w, pypiNotSeen(c.actor, err))
		return
	}
	for _, v := range vs {
		for i := range v.Files {
			if v.Retracted.IsZero() && v.Files[i].Name == file {
				v.File = &v.Files[i]
				s.serveFile(w, c.r, v)
				return
			}
		}
	}
	regError(w, packages.ErrNotFound)
}

// ---------- publicar ----------

// pypiForm es lo que llega en una subida: los campos de texto y el archivo, ya en disco.
type pypiForm struct {
	fields         map[string][]string
	file           *packages.Staged
	filename       string
	md5, blake2256 []byte
}

func (f *pypiForm) get(name string) string {
	if v := f.fields[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func pypiInvalid(msg string) error {
	return &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid", Msg: msg}
}

// read recorre el multipart sin cargar el archivo en memoria; los campos pueden venir antes o después de él.
func (f *pypiForm) read(mr *multipart.Reader, stage func(io.Reader) (*packages.Staged, error)) error {
	total := 0
	for parts := 0; ; parts++ {
		part, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			var big *http.MaxBytesError
			if errors.As(err, &big) {
				return err
			}
			return pypiInvalid("La subida llegó cortada o no es multipart/form-data válido.") // idioma: no (va al cliente de paquetes)
		}
		if parts >= pypiParts {
			return pypiInvalid("La subida trae demasiados campos.") // idioma: no (va al cliente de paquetes)
		}
		switch name := part.FormName(); name {
		case "content":
			if f.file != nil {
				return pypiInvalid("Cada subida lleva un solo archivo.") // idioma: no (va al cliente de paquetes)
			}
			f.filename = part.FileName()
			h1 := md5.New() // #nosec G401
			h2, err := blake2b.New256(nil)
			if err != nil {
				return err
			}
			if f.file, err = stage(io.TeeReader(part, io.MultiWriter(h1, h2))); err != nil {
				return err
			}
			f.md5, f.blake2256 = h1.Sum(nil), h2.Sum(nil)
		case "gpg_signature": // pypi.org tampoco las guarda ya
			if _, err := io.Copy(io.Discard, part); err != nil {
				return err
			}
		default:
			b, err := io.ReadAll(io.LimitReader(part, pypiFieldMax+1))
			if err != nil {
				return err
			}
			total += len(b) + len(name)
			if len(b) > pypiFieldMax || total > pypiFieldsMax {
				return &packages.Error{Status: http.StatusRequestEntityTooLarge, Code: "too_large",
					Msg: "Los metadatos de la subida pasan de 2 MiB (o un campo, de 1 MiB): acorta la descripción."} // idioma: no (va al cliente de paquetes)
			}
			f.fields[name] = append(f.fields[name], strings.ReplaceAll(strings.ToValidUTF8(string(b), ""), "\x00", ""))
		}
	}
}

// checkSums compara las sumas que haya mandado el cliente con las de lo recibido.
func (f *pypiForm) checkSums() error {
	bad := pypiInvalid("La suma no coincide con la del archivo: se dañó por el camino. Vuelve a subirlo.") // idioma: no (va al cliente de paquetes)
	if v := f.get("sha256_digest"); v != "" && !strings.EqualFold(v, f.file.SHA256) {
		return bad
	}
	if v := f.get("blake2_256_digest"); v != "" && !strings.EqualFold(v, hex.EncodeToString(f.blake2256)) {
		return bad
	}
	// El MD5 llega en hexadecimal o, según la documentación de PyPI, en base64 de URL sin relleno.
	if v := f.get("md5_digest"); v != "" && !strings.EqualFold(v, hex.EncodeToString(f.md5)) &&
		strings.TrimRight(v, "=") != base64.RawURLEncoding.EncodeToString(f.md5) {
		return bad
	}
	return nil
}

// manifest es lo que se guarda de los metadatos.
func (f *pypiForm) manifest() (json.RawMessage, error) {
	m := map[string]any{}
	for _, k := range []string{"summary", "requires_python", "license", "license_expression"} {
		if v := f.get(k); v != "" && len(v) <= 1024 {
			m[k] = v
		}
	}
	for _, k := range []string{"requires_dist", "project_urls"} {
		if v := f.fields[k]; len(v) > 0 {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// pypiError contesta a una subida en texto: twine (con --verbose) y uv enseñan el cuerpo, y de un JSON uv solo saca `code`.
func pypiError(w http.ResponseWriter, err error) {
	status, _, msg := packages.Classify(err)
	if status == http.StatusInternalServerError {
		slog.Error("paquetes: fallo en el registro", "error", err)
	}
	if status == http.StatusRequestEntityTooLarge && msg == packages.TooLargeMsg() {
		msg = "La publicación es demasiado grande. " + packages.Limits() // idioma: no (va al cliente de paquetes)
	}
	http.Error(w, msg, status)
}

func (s *Server) pypiPublish(w http.ResponseWriter, c regCall, orgSlug string) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		s.regChallenge(w, r)
		pypiError(w, &packages.Error{Status: http.StatusUnauthorized, Msg: needPyPIToken})
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil || !s.publishesSomewhere(ctx, c.actor, org.ID) {
		pypiError(w, noPublishThere(orgSlug))
		return
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/form-data" || params["boundary"] == "" {
		pypiError(w, pypiInvalid("Se publica con un formulario multipart/form-data, como hacen twine y `uv publish`.")) // idioma: no (va al cliente de paquetes)
		return
	}
	body, leave, err := receive(w, c, pypiBodyLimit(r.URL.Path))
	if err != nil {
		pypiError(w, err)
		return
	}
	defer leave()
	form := pypiForm{fields: map[string][]string{}}
	defer func() { form.file.Discard() }()
	err = form.read(multipart.NewReader(body, params["boundary"]), func(data io.Reader) (*packages.Staged, error) {
		staged, err := s.pkgs.Stage(ctx, org.ID, data, r.ContentLength, packages.MaxPyPIFile)
		var own *packages.Error
		if errors.As(err, &own) && own.Status == http.StatusRequestEntityTooLarge { // el texto común habla de package.json
			err = &packages.Error{Status: own.Status, Code: own.Code,
				Msg: "El archivo pasa el tope de " + strconv.FormatInt(packages.MaxPyPIFile>>20, 10) + " MiB por rueda o sdist."} // idioma: no (va al cliente de paquetes)
		}
		return staged, err
	})
	if err != nil {
		pypiError(w, err)
		return
	}
	switch {
	case form.get(":action") != "file_upload" || form.get("protocol_version") != "1":
		err = pypiInvalid("Solo se admite la subida de archivos (:action=file_upload, protocol_version=1).") // idioma: no (va al cliente de paquetes)
	case form.file == nil:
		err = pypiInvalid("La subida no trae el archivo (el campo «content»).") // idioma: no (va al cliente de paquetes)
	default:
		err = form.checkSums()
	}
	if err != nil {
		pypiError(w, err)
		return
	}
	name, ok := packages.PyPIName(form.get("name"))
	if !ok {
		pypiError(w, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "invalid_name",
			Msg: "Ese nombre de paquete no vale: letras, números y . _ -, que empiece y acabe en letra o número y de hasta 128."}) // idioma: no (va al cliente de paquetes)
		return
	}
	version, ok := packages.PyPIVersion(form.get("version"))
	if !ok {
		pypiError(w, pypiInvalid("La versión no es de PEP 440, o lleva una parte local («+…»), que no se admite.")) // idioma: no (va al cliente de paquetes)
		return
	}
	file, ok := packages.ParsePyPIFile(form.filename)
	if !ok || !file.Matches(name, version) {
		pypiError(w, pypiInvalid("El archivo tiene que ser una rueda (nombre-versión-python-abi-plataforma.whl) o un sdist (nombre-versión.tar.gz) de ese paquete y esa versión.")) // idioma: no (va al cliente de paquetes)
		return
	}
	if t := form.get("filetype"); t != "" && t != file.Type {
		pypiError(w, pypiInvalid("«filetype» no corresponde al archivo.")) // idioma: no (va al cliente de paquetes)
		return
	}
	p, err := s.pypiProject(ctx, c.actor, org, form.get("name"), name, form.fields["project_urls"])
	if err != nil {
		pypiError(w, err)
		return
	}
	// El token y los permisos se miran otra vez: recibir el archivo puede tardar.
	again, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	u, err := s.mayPublish(ctx, again.actor, p)
	if err != nil {
		pypiError(w, err)
		return
	}
	tx, err := s.sourceTx(ctx, p, 0, false)
	if err != nil {
		pypiError(w, err)
		return
	}
	manifest, err := form.manifest()
	if err != nil {
		pypiError(w, err)
		return
	}
	readme := form.get("description")
	if strings.HasPrefix(form.get("description_content_type"), "text/x-rst") {
		readme = "" // se enseñaría como Markdown
	}
	_, v, err := s.pkgs.PublishPyPI(ctx, packages.Publication{
		Project: p, Format: packages.PyPI, Name: name, Version: version, Filename: form.filename,
		Tx: tx, Manifest: manifest, Readme: readme, By: u.Handle, ByID: u.ID, ByAgent: u.Kind == "agent", File: form.file,
	})
	if err != nil {
		pypiError(w, err)
		return
	}
	// El aviso de «publicó» salta con la versión; el archivo que se añade después se anota aquí.
	if len(v.Files) > 1 {
		s.auditPackage(ctx, p, "package.published", "@"+org.Slug+"/"+name+"@"+v.Version,
			map[string]any{"formato": packages.PyPI, "archivo": form.filename, "tx": v.Tx})
	}
	regJSON(w, http.StatusOK, map[string]any{"name": name, "version": v.Version, "file": form.filename, "tx": v.Tx, "sha256": form.file.SHA256})
}

// pypiDeclared es el proyecto que nombra una Project-URL que apunte a esta instalación («Etiqueta, URL»). La etiquetada
// «jighub» manda; sin ella, las que haya tienen que nombrar el mismo.
func pypiDeclared(urls []string, base, org string) (slug string, ambiguous bool) {
	prefix := strings.TrimRight(base, "/") + "/" + org + "/"
	for _, line := range urls {
		label, url, _ := strings.Cut(line, ",")
		rest, ok := strings.CutPrefix(strings.TrimSpace(url), prefix)
		if !ok {
			continue
		}
		p, _, _ := strings.Cut(rest, "/")
		p, _, _ = strings.Cut(p, "#")
		p, _, _ = strings.Cut(p, "?")
		p = strings.TrimSuffix(p, ".git")
		switch {
		case p == "":
		case strings.EqualFold(strings.TrimSpace(label), "jighub"):
			return p, false
		case slug == "":
			slug = p
		case !nombres.SameProject(slug, p):
			ambiguous = true
		}
	}
	return slug, ambiguous
}

// pypiProject decide de qué proyecto es lo que se publica, como en npm: el del paquete si ya existe; si no, el que diga una
// Project-URL, y si ninguna dice, el que se llame como el paquete.
func (s *Server) pypiProject(ctx context.Context, actor authz.Actor, org store.Organization, raw, name string, urls []string) (store.Project, error) {
	slug, ambiguous := pypiDeclared(urls, s.cfg.BaseURL, org.Slug)
	if ambiguous {
		return store.Project{}, pypiInvalid("Las Project-URL nombran proyectos distintos: deja en [project.urls] la que se llama «jighub».") // idioma: no (va al cliente de paquetes)
	}
	pkg, err := s.pkgs.Get(ctx, org.ID, packages.PyPI, name)
	switch {
	case err == nil:
		p, err := s.q.GetProjectByID(ctx, pkg.ProjectID)
		if err != nil {
			return p, err
		}
		res := authz.ProjectRes(p)
		publishes := s.authz.Can(ctx, actor, authz.PackagePublish, res)
		if publishes && (slug == "" || nombres.SameProject(slug, p.Slug)) {
			return p, nil
		}
		// De quién es solo lo sabe quien ya ve ese proyecto.
		switch {
		case !publishes && !s.authz.Can(ctx, actor, authz.PackageRead, res):
			return p, packages.ErrTaken
		case !publishes:
			return p, &packages.Error{Status: http.StatusForbidden, Msg: "«" + name + "» es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no (va al cliente de paquetes)
				" y este token no publica ahí: usa uno con package.publish para ese proyecto, o publica con otro nombre."} // idioma: no (va al cliente de paquetes)
		}
		return p, &packages.Error{Status: http.StatusConflict, Code: "name_taken", Msg: "«" + name + "» ya es del proyecto " + org.Slug + "/" + p.Slug + // idioma: no (va al cliente de paquetes)
			" y una Project-URL nombra otro: corrígela, o publica con otro nombre."} // idioma: no (va al cliente de paquetes)
	case !errors.Is(err, packages.ErrNotFound):
		return store.Project{}, err
	}
	candidates := []string{slug}
	if slug == "" {
		candidates = []string{raw, name}
	}
	for _, candidate := range candidates {
		p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: candidate})
		if err == nil && s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
			return p, nil
		}
	}
	return store.Project{}, &packages.Error{Status: http.StatusUnprocessableEntity, Code: "no_project",
		Msg: "No se sabe de qué proyecto es el paquete: añade al pyproject.toml, en [project.urls], jighub = \"" + // idioma: no (va al cliente de paquetes)
			strings.TrimRight(s.cfg.BaseURL, "/") + "/" + org.Slug + "/PROYECTO\" con un proyecto donde puedas publicar."}
}
