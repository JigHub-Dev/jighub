package web

// El protocolo de contenedores (opencontainers/distribution-spec) en /v2/, para `docker login`, `push` y `pull`. El «token»
// que entrega /v2/token es el mismo que llega como contraseña: los permisos se miran en cada petición.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/packages"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tope"
)

func ociBodyLimit(path string) int64 {
	switch {
	case strings.Contains(path, "/blobs/uploads"):
		return packages.MaxOCIBlob + 1
	case strings.Contains(path, "/manifests/"):
		return packages.MaxOCIManifest + 1
	}
	return 1 << 20
}

const ociNeedLogin = "Para esto hace falta identificarse: `docker login` con cualquier usuario y, de contraseña, un token con package.publish." // idioma: no (va al cliente de paquetes)

func ociError(w http.ResponseWriter, status int, code, msg string) {
	regJSON(w, status, map[string]any{"error": msg, "code": code, "errors": []map[string]string{{"code": code, "message": msg}}})
}

// ociFail contesta un fallo: los que ya traen un código del protocolo, con él; el resto, con el que toca a su estado. Sin
// `detail`: los clientes de contenedores lo pegan detrás del mensaje y salía dos veces.
func ociFail(w http.ResponseWriter, err error) {
	var own *packages.Error
	if errors.As(err, &own) && own.Code != "" && own.Code == strings.ToUpper(own.Code) {
		ociError(w, own.Status, own.Code, own.Msg)
		return
	}
	status, code, msg := packages.Classify(err)
	if status == http.StatusInternalServerError {
		slog.Error("paquetes: fallo en el registro", "error", err)
	}
	ociError(w, status, ociCode(status, code), msg)
}

func (s *Server) ociUnauthorized(w http.ResponseWriter, r *http.Request) {
	s.regChallenge(w, r)
	ociError(w, http.StatusUnauthorized, "UNAUTHORIZED", ociNeedLogin)
}

// ociMissing es el «no está», igual exista o no la imagen para quien no la puede ver. Sin cabecera Authorization contesta el
// desafío (401): docker pide lo primero sin ella y solo va por el token si se le dice; con un 404 ahí, un privado no se
// podría bajar ni con la sesión iniciada.
func (s *Server) ociMissing(w http.ResponseWriter, r *http.Request, actor authz.Actor, code string) {
	msg := "No existe." // idioma: no (va al cliente de paquetes)
	if actor.IsAnonymous() {
		if r.Header.Get("Authorization") == "" {
			s.ociUnauthorized(w, r)
			return
		}
		msg = "No existe, o es privado y falta `docker login`." // idioma: no (va al cliente de paquetes)
	}
	ociError(w, http.StatusNotFound, code, msg)
}

func (s *Server) ociRoute(w http.ResponseWriter, c regCall, rest string) {
	r := c.r
	w.Header().Set("Docker-Distribution-Api-Version", "registry/2.0")
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch rest {
	case "":
		// Sin credencial, el desafío: así es como docker sabe dónde pedir el token.
		if r.Header.Get("Authorization") == "" {
			s.ociUnauthorized(w, r)
			return
		}
		regJSON(w, http.StatusOK, map[string]any{})
		return
	case "token":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			ociError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "El token se pide con GET.") // idioma: no (va al cliente de paquetes)
			return
		}
		token := ociAnonymous
		if !c.actor.IsAnonymous() {
			token, _ = regToken(r.URL.Path, r.Header.Get("Authorization"))
		}
		regJSON(w, http.StatusOK, map[string]any{"token": token, "access_token": token, "expires_in": 3600})
		return
	}
	segs := strings.Split(rest, "/")
	if len(segs) < 4 {
		s.ociMissing(w, r, c.actor, "NAME_UNKNOWN")
		return
	}
	org, name, kind, ref := segs[0], segs[1], segs[2], segs[3]
	if kind != "blobs" && kind != "manifests" && kind != "tags" && kind != "referrers" || !packages.ValidName(packages.OCI, name) {
		ociError(w, http.StatusNotFound, "NAME_INVALID", "La imagen se llama organización/nombre: un solo nombre, en minúsculas, con números y . _ - entre medias.") // idioma: no (va al cliente de paquetes)
		return
	}
	switch {
	case kind == "blobs" && ref == "uploads":
		id := ""
		if len(segs) == 5 {
			id = segs[4]
		}
		if len(segs) <= 5 {
			s.ociUploads(w, c, org, name, id)
			return
		}
	case len(segs) != 4:
	case kind == "blobs" && read:
		s.ociBlob(w, c, org, name, ref)
		return
	case kind == "manifests" && read:
		s.ociGetManifest(w, c, org, name, ref)
		return
	case kind == "manifests" && r.Method == http.MethodPut:
		s.ociPutManifest(w, c, org, name, ref)
		return
	case kind == "manifests" && r.Method == http.MethodDelete:
		s.ociDeleteManifest(w, c, org, name, ref)
		return
	case kind == "tags" && ref == "list" && read:
		s.ociTags(w, c, org, name)
		return
	case kind == "blobs" || kind == "manifests":
		ociError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "Las capas no se borran sueltas: se van con los manifiestos que las usan.") // idioma: no (va al cliente de paquetes)
		return
	}
	s.ociMissing(w, r, c.actor, "NAME_UNKNOWN")
}

// ---------- desde dónde ----------

// ociReadRepo es de dónde puede leer capas quien pide: las del paquete que ve, y las suyas aún sin manifiesto.
func (s *Server) ociReadRepo(ctx context.Context, actor authz.Actor, orgSlug, name string) (packages.OCIRepo, error) {
	repo := packages.OCIRepo{Name: name}
	if !actor.IsAnonymous() {
		repo.User = actor.ID
	}
	found, err := s.visiblePackage(ctx, actor, orgSlug, packages.OCI, name)
	switch {
	case err == nil:
		repo.Org, repo.Project = found.Org.ID, found.p.ID
	case errors.Is(err, packages.ErrNotFound):
		if org, e := s.q.GetOrgBySlug(ctx, orgSlug); e == nil {
			repo.Org = org.ID
		}
	default:
		return repo, err
	}
	return repo, nil
}

// ociUploadRepo es dónde quedan las capas que sube quien pide. Si el paquete existe y publica en él, en su proyecto; si no
// hay paquete (o no lo ve: se le contesta igual), quedan a su nombre hasta que suba el manifiesto.
func (s *Server) ociUploadRepo(ctx context.Context, actor authz.Actor, orgSlug, name string) (packages.OCIRepo, error) {
	repo := packages.OCIRepo{Name: name, User: actor.ID}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil || !s.publishesSomewhere(ctx, actor, org.ID) {
		return repo, noPublishThere(orgSlug)
	}
	repo.Org = org.ID
	pkg, err := s.pkgs.Get(ctx, org.ID, packages.OCI, name)
	if errors.Is(err, packages.ErrNotFound) {
		return repo, nil
	}
	if err != nil {
		return repo, err
	}
	p, err := s.q.GetProjectByID(ctx, pkg.ProjectID)
	if err != nil {
		return repo, err
	}
	if !s.authz.Can(ctx, actor, authz.PackagePublish, authz.ProjectRes(p)) && !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
		return repo, nil
	}
	if _, err := s.mayPublish(ctx, actor, p); err != nil {
		return repo, err
	}
	repo.Project = p.ID
	return repo, nil
}

// ---------- capas ----------

func (s *Server) ociBlob(w http.ResponseWriter, c regCall, org, name, digest string) {
	r, ctx := c.r, c.r.Context()
	repo, err := s.ociReadRepo(ctx, c.actor, org, name)
	if err != nil {
		ociFail(w, err)
		return
	}
	_, ok, err := s.pkgs.Blob(ctx, repo, digest)
	if err != nil {
		ociFail(w, err)
		return
	}
	if !ok {
		s.ociMissing(w, r, c.actor, "BLOB_UNKNOWN")
		return
	}
	f, err := s.pkgs.OpenBlob(digest)
	if err != nil {
		ociFail(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	// Con Content-Disposition el plazo de escritura se renueva mientras el cliente lee (guardWriter).
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Docker-Content-Digest", digest)
	h.Set("ETag", `"`+digest+`"`)
	http.ServeContent(w, r, "", time.Time{}, f)
}

func ociUploadLocation(org, name string, id uuid.UUID) string {
	return ociPrefix + org + "/" + name + "/blobs/uploads/" + id.String()
}

func ociAccepted(w http.ResponseWriter, status int, org, name string, id uuid.UUID, size int64) {
	h := w.Header()
	h.Set("Location", ociUploadLocation(org, name, id))
	h.Set("Docker-Upload-UUID", id.String())
	h.Set("Range", "0-"+strconv.FormatInt(max(size-1, 0), 10))
	h.Set("Content-Length", "0")
	w.WriteHeader(status)
}

func ociCreated(w http.ResponseWriter, location, digest string) {
	h := w.Header()
	h.Set("Location", location)
	h.Set("Docker-Content-Digest", digest)
	h.Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

// ociUploads es /v2/{org}/{nombre}/blobs/uploads/[id].
func (s *Server) ociUploads(w http.ResponseWriter, c regCall, orgSlug, name, rawID string) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		s.ociUnauthorized(w, r)
		return
	}
	repo, err := s.ociUploadRepo(ctx, c.actor, orgSlug, name)
	if err != nil {
		ociFail(w, err)
		return
	}
	digest := r.URL.Query().Get("digest")
	blobURL := func() string { return ociPrefix + orgSlug + "/" + name + "/blobs/" + digest }

	if rawID == "" {
		if r.Method != http.MethodPost {
			ociError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "Una subida se abre con POST.") // idioma: no (va al cliente de paquetes)
			return
		}
		// Montar la capa de otra imagen que quien pide puede leer; si no se puede, se sube.
		if mount := r.URL.Query().Get("mount"); mount != "" {
			fromOrg, fromName, _ := strings.Cut(r.URL.Query().Get("from"), "/")
			if from, err := s.ociReadRepo(ctx, c.actor, fromOrg, fromName); err == nil {
				ok, err := s.pkgs.Mount(ctx, from, repo, mount)
				if err != nil {
					ociFail(w, err)
					return
				}
				if ok {
					ociCreated(w, ociPrefix+orgSlug+"/"+name+"/blobs/"+mount, mount)
					return
				}
			}
		}
		id, err := s.pkgs.NewUpload(repo)
		if err != nil {
			ociFail(w, err)
			return
		}
		if digest == "" { // lo normal: después llegan el PATCH y el PUT
			ociAccepted(w, http.StatusAccepted, orgSlug, name, id, 0)
			return
		}
		if _, ok := s.ociChunk(w, c, repo, id, -1); !ok {
			_ = s.pkgs.Cancel(repo, id)
			return
		}
		if !s.ociCommit(w, c, orgSlug, name, id, digest) {
			return
		}
		ociCreated(w, blobURL(), digest)
		return
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		ociError(w, http.StatusNotFound, "BLOB_UPLOAD_UNKNOWN", "Esa subida no existe o venció: empieza otra.") // idioma: no (va al cliente de paquetes)
		return
	}
	start := int64(-1)
	if cr := strings.TrimPrefix(r.Header.Get("Content-Range"), "bytes "); cr != "" {
		from, _, _ := strings.Cut(cr, "-")
		if start, err = strconv.ParseInt(from, 10, 64); err != nil || start < 0 {
			ociError(w, http.StatusRequestedRangeNotSatisfiable, "BLOB_UPLOAD_INVALID", "Content-Range no vale.") // idioma: no (va al cliente de paquetes)
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		size, err := s.pkgs.UploadSize(repo, id)
		if err != nil {
			ociFail(w, err)
			return
		}
		ociAccepted(w, http.StatusNoContent, orgSlug, name, id, size)
	case http.MethodPatch:
		if size, ok := s.ociChunk(w, c, repo, id, start); ok {
			ociAccepted(w, http.StatusAccepted, orgSlug, name, id, size)
		}
	case http.MethodPut:
		if r.ContentLength != 0 {
			if _, ok := s.ociChunk(w, c, repo, id, start); !ok {
				return
			}
		}
		if s.ociCommit(w, c, orgSlug, name, id, digest) {
			ociCreated(w, blobURL(), digest)
		}
	case http.MethodDelete:
		if err := s.pkgs.Cancel(repo, id); err != nil {
			ociFail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		ociError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "Método no admitido en una subida.") // idioma: no (va al cliente de paquetes)
	}
}

// ociCommit cierra la subida con los permisos mirados otra vez: recibirla pudo tardar.
func (s *Server) ociCommit(w http.ResponseWriter, c regCall, orgSlug, name string, id uuid.UUID, digest string) bool {
	again, ok := s.registryCaller(w, c.r)
	if !ok {
		return false
	}
	ctx := again.r.Context()
	repo, err := s.ociUploadRepo(ctx, again.actor, orgSlug, name)
	if err == nil {
		err = s.pkgs.Commit(ctx, repo, id, digest)
	}
	if err != nil {
		ociFail(w, err)
		return false
	}
	return true
}

// ociChunk recibe el cuerpo en la subida, apartando espacio según llega.
func (s *Server) ociChunk(w http.ResponseWriter, c regCall, repo packages.OCIRepo, id uuid.UUID, start int64) (int64, bool) {
	ctx := c.r.Context()
	have, err := s.pkgs.UploadSize(repo, id)
	if err != nil {
		ociFail(w, err)
		return 0, false
	}
	leave, err := ociSlot(ctx, c.actor)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		ociFail(w, err)
		return 0, false
	}
	defer leave()
	in := newOCIReader(w, http.MaxBytesReader(w, c.r.Body, packages.MaxOCIBlob+1))
	meter := &ociMeter{r: in, reserve: func(n int64) (func(), error) { return s.space.Reserve(ctx, repo.Org, n) }}
	defer meter.release()
	first := int64(ociReserveStep)
	if n := c.r.ContentLength; n >= 0 {
		first = min(first, n)
	}
	if err := meter.hold(max(have+first, 1)); err != nil {
		ociFail(w, err)
		return 0, false
	}
	meter.held -= have // lo ya recibido no cuenta para lo que falta por llegar
	size, err := s.pkgs.Append(repo, id, start, meter)
	var big *http.MaxBytesError
	switch {
	case err == nil:
		return size, true
	case in.err != nil && !errors.As(in.err, &big): // se cortó o llegó demasiado despacio: se puede seguir con otro PATCH
		ociError(w, http.StatusBadRequest, "BLOB_UPLOAD_INVALID", "La capa no llegó entera: vuelve a intentarlo.") // idioma: no (va al cliente de paquetes)
	default:
		if have, e := s.pkgs.UploadSize(repo, id); e == nil {
			w.Header().Set("Range", "0-"+strconv.FormatInt(max(have-1, 0), 10))
		}
		ociFail(w, err)
	}
	return 0, false
}

// ociSlot espera un puesto de subida: docker sube hasta cinco capas a la vez y rechazarlas le gasta los reintentos.
func ociSlot(ctx context.Context, actor authz.Actor) (func(), error) {
	give := time.After(10 * time.Minute)
	for {
		if leave, ok := subidas.Cuentas.Entrar(actor.ID.String()); ok {
			return leave, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-give:
			return nil, &packages.Error{Status: http.StatusTooManyRequests, Msg: subidas.Full}
		case <-time.After(100 * time.Millisecond):
		}
	}
}

const (
	ociReserveStep = 64 << 20
	ociUploadTime  = 2 * time.Hour // una capa de 2 GiB no cabe en el plazo de las demás subidas
)

// ociReader corta la subida que se para o no llega al ritmo mínimo.
type ociReader struct {
	r        io.Reader
	rc       *http.ResponseController
	start    time.Time
	n        int64
	err      error
	deadline time.Time
}

func newOCIReader(w http.ResponseWriter, r io.Reader) *ociReader {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(ociUploadTime + writeBudget))
	return &ociReader{r: r, rc: rc, start: time.Now()}
}

func (o *ociReader) Read(b []byte) (int, error) {
	now := time.Now()
	spent := now.Sub(o.start)
	if spent > ociUploadTime || spent > uploadGrace && o.n < int64((spent-uploadGrace).Seconds())*uploadMinRate {
		o.err = errUploadSlow
		return 0, o.err
	}
	if o.deadline.Sub(now) < uploadStall/2 {
		o.deadline = now.Add(uploadStall)
		_ = o.rc.SetReadDeadline(o.deadline)
	}
	n, err := o.r.Read(b)
	o.n += int64(n)
	switch {
	case errors.Is(err, io.EOF):
		_ = o.rc.SetReadDeadline(time.Time{})
	case err != nil:
		o.err = err
	}
	return n, err
}

// ociMeter aparta espacio de la cuenta a tramos según llega la capa: docker no siempre dice cuánto va a mandar.
type ociMeter struct {
	r        io.Reader
	reserve  func(int64) (func(), error)
	n, held  int64
	releases []func()
}

func (m *ociMeter) hold(n int64) error {
	free, err := m.reserve(n)
	if err != nil {
		return err
	}
	m.releases = append(m.releases, free)
	m.held += n
	return nil
}

func (m *ociMeter) release() {
	for _, f := range m.releases {
		f()
	}
}

func (m *ociMeter) Read(b []byte) (int, error) {
	n, err := m.r.Read(b)
	m.n += int64(n)
	if m.n > m.held {
		if e := m.hold(ociReserveStep); e != nil {
			return 0, e
		}
	}
	return n, err
}

// ---------- manifiestos ----------

// ociProject decide de qué proyecto es la imagen: el del paquete si ya existe; si no, el de la etiqueta `jighub.project` (o
// `org.opencontainers.image.source` con la dirección de un proyecto de aquí) y, sin ellas, el que se llame como ella.
func (s *Server) ociProject(ctx context.Context, actor authz.Actor, org store.Organization, name string, m packages.OCIManifest) (store.Project, map[string]string, error) {
	labels := map[string]string{}
	pkg, err := s.pkgs.Get(ctx, org.ID, packages.OCI, name)
	if err != nil && !errors.Is(err, packages.ErrNotFound) {
		return store.Project{}, labels, err
	}
	var p store.Project
	repo := packages.OCIRepo{Org: org.ID, Name: name, User: actor.ID}
	if err == nil {
		if p, err = s.q.GetProjectByID(ctx, pkg.ProjectID); err != nil {
			return p, labels, err
		}
		// Publicar o leer: sin ninguna de las dos, el nombre no está disponible, sin decir de quién es.
		if !s.authz.Can(ctx, actor, authz.PackagePublish, authz.ProjectRes(p)) && !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
			return p, labels, packages.ErrTaken
		}
		repo.Project = p.ID
	}
	for _, set := range s.pkgs.Labels(ctx, repo, m) {
		for _, key := range []string{"jighub.project", "jighub.tx", "org.opencontainers.image.source"} {
			if labels[key] == "" {
				labels[key] = set[key]
			}
		}
	}
	if repo.Project != uuid.Nil {
		return p, labels, nil
	}
	slug := strings.TrimPrefix(labels["jighub.project"], org.Slug+"/")
	if rest, ok := strings.CutPrefix(labels["org.opencontainers.image.source"], strings.TrimRight(s.cfg.BaseURL, "/")+"/"+org.Slug+"/"); ok && slug == "" {
		slug, _, _ = strings.Cut(rest, "/")
		slug = strings.TrimSuffix(slug, ".git")
	}
	if slug == "" {
		slug = name
	}
	p, err = s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil || !s.authz.Can(ctx, actor, authz.PackageRead, authz.ProjectRes(p)) {
		return p, labels, &packages.Error{Status: http.StatusBadRequest, Code: "MANIFEST_INVALID",
			Msg: "No se sabe de qué proyecto es la imagen: constrúyela con `docker build --label jighub.project=PROYECTO`, con un proyecto de " + org.Slug + " donde puedas publicar (o llámala como él)."} // idioma: no (va al cliente de paquetes)
	}
	return p, labels, nil
}

func (s *Server) ociPutManifest(w http.ResponseWriter, c regCall, orgSlug, name, ref string) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		s.ociUnauthorized(w, r)
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil || !s.publishesSomewhere(ctx, c.actor, org.ID) {
		ociFail(w, noPublishThere(orgSlug))
		return
	}
	leave, err := ociSlot(ctx, c.actor)
	if err != nil {
		ociFail(w, err)
		return
	}
	defer leave()
	// Un manifiesto se lee entero en memoria: se aparta antes, como el índice de npm.
	ctx, free, err := tope.Heavy.Reserve(ctx, 3*packages.MaxOCIManifest)
	if err != nil {
		ociFail(w, err)
		return
	}
	defer free()
	body, err := io.ReadAll(io.LimitReader(newOCIReader(w, http.MaxBytesReader(w, r.Body, packages.MaxOCIManifest+1)), packages.MaxOCIManifest+1))
	if err != nil {
		ociFail(w, err)
		return
	}
	manifest, err := packages.ParseOCIManifest(r.Header.Get("Content-Type"), body)
	if err != nil {
		ociFail(w, err)
		return
	}
	digest, tag := packages.Digest(body), ref
	if strings.Contains(ref, ":") {
		if ref != digest {
			ociError(w, http.StatusBadRequest, "DIGEST_INVALID", "El manifiesto no tiene ese digest (solo se admite sha256).") // idioma: no (va al cliente de paquetes)
			return
		}
		tag = ""
	}
	p, labels, err := s.ociProject(ctx, c.actor, org, name, manifest)
	if err != nil {
		ociFail(w, err)
		return
	}
	// El token y los permisos se miran otra vez, como al publicar en npm.
	again, ok := s.registryCaller(w, r)
	if !ok {
		return
	}
	u, err := s.mayPublish(ctx, again.actor, p)
	if err != nil {
		ociFail(w, err)
		return
	}
	declared, convErr := strconv.ParseUint(strings.TrimPrefix(labels["jighub.tx"], "@"), 10, 64)
	tx, err := s.sourceTx(ctx, p, declared, convErr == nil)
	if err != nil && convErr == nil { // la etiqueta puede venir heredada de la imagen base
		convErr = err
		tx, err = s.sourceTx(ctx, p, 0, false)
	}
	if err != nil {
		ociFail(w, err)
		return
	}
	if _, err := s.pkgs.PushManifest(ctx, packages.OCIPush{Project: p, Repo: packages.OCIRepo{Name: name, User: again.actor.ID}, Tag: tag, Body: body,
		Manifest: manifest, Tx: tx, TxDeclared: convErr == nil, Actor: again.actor, By: u.Handle, ByID: u.ID, ByAgent: u.Kind == "agent"}); err != nil {
		ociFail(w, err)
		return
	}
	ociCreated(w, ociPrefix+orgSlug+"/"+name+"/manifests/"+digest, digest)
}

// ociFind busca el manifiesto vigente por digest o por etiqueta.
func ociFind(vs []packages.Version, ref string) (packages.Version, bool) {
	for _, v := range vs {
		if v.Retracted.IsZero() && v.File != nil && (v.Version == ref || slices.Contains(v.Tags, ref)) {
			return v, true
		}
	}
	return packages.Version{}, false
}

func (s *Server) ociGetManifest(w http.ResponseWriter, c regCall, org, name, ref string) {
	r, ctx := c.r, c.r.Context()
	found, err := s.visiblePackage(ctx, c.actor, org, packages.OCI, name)
	if errors.Is(err, packages.ErrNotFound) {
		s.ociMissing(w, r, c.actor, "MANIFEST_UNKNOWN")
		return
	}
	if err != nil {
		ociFail(w, err)
		return
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		ociFail(w, err)
		return
	}
	v, ok := ociFind(vs, ref)
	if !ok {
		s.ociMissing(w, r, c.actor, "MANIFEST_UNKNOWN")
		return
	}
	mediaType, err := s.pkgs.MediaType(ctx, v.ID)
	if err != nil {
		ociFail(w, err)
		return
	}
	f, err := s.pkgs.Open(v)
	if err != nil {
		ociFail(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", mediaType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Docker-Content-Digest", v.Version)
	h.Set("ETag", `"`+v.Version+`"`)
	if countsAsDownload(r) && packages.ImageManifest(mediaType) && r.Header.Get("If-None-Match") != h.Get("ETag") {
		s.pkgs.CountDownload(ctx, v.ID)
	}
	http.ServeContent(w, r, "", time.Time{}, f)
}

// ociDeleteManifest: una etiqueta se quita como en `npm dist-tag`; un digest se retira como en npm (lo de un agente, a la
// papelera).
func (s *Server) ociDeleteManifest(w http.ResponseWriter, c regCall, org, name, ref string) {
	r, ctx := c.r, c.r.Context()
	if c.actor.IsAnonymous() {
		s.ociUnauthorized(w, r)
		return
	}
	found, err := s.visiblePackage(ctx, c.actor, org, packages.OCI, name)
	if err != nil {
		ociFail(w, err)
		return
	}
	if strings.Contains(ref, ":") {
		if err = s.mayRetract(ctx, c.actor, found.p); err == nil {
			err = s.pkgs.Retract(ctx, found.p, found.pkg, ref, c.actor)
		}
	} else if _, err = s.mayPublish(ctx, c.actor, found.p); err == nil {
		if err = s.pkgs.DeleteTag(ctx, found.pkg, ref, c.actor); err == nil {
			s.auditPackage(ctx, found.p, "package.tagged", "@"+org+"/"+name, map[string]any{"etiqueta": ref, "método": r.Method}) // idioma: no (va al cliente de paquetes)
		}
	}
	if err != nil {
		ociFail(w, err)
		return
	}
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusAccepted)
}

// ociTags es tags/list, con la paginación de la especificación.
func (s *Server) ociTags(w http.ResponseWriter, c regCall, org, name string) {
	r, ctx := c.r, c.r.Context()
	found, err := s.visiblePackage(ctx, c.actor, org, packages.OCI, name)
	if errors.Is(err, packages.ErrNotFound) {
		s.ociMissing(w, r, c.actor, "NAME_UNKNOWN")
		return
	}
	if err != nil {
		ociFail(w, err)
		return
	}
	vs, err := s.pkgs.Versions(ctx, found.pkg.ID)
	if err != nil {
		ociFail(w, err)
		return
	}
	tags := []string{}
	for _, v := range vs {
		if v.Retracted.IsZero() && v.Trashed.IsZero() {
			tags = append(tags, v.Tags...)
		}
	}
	sort.Strings(tags)
	q := r.URL.Query()
	if last := q.Get("last"); last != "" {
		i, has := slices.BinarySearch(tags, last)
		if has {
			i++
		}
		tags = tags[i:]
	}
	if n, err := strconv.Atoi(q.Get("n")); err == nil && n >= 0 && n < len(tags) {
		tags = tags[:n]
		if n > 0 {
			w.Header().Set("Link", `<`+ociPrefix+org+"/"+name+`/tags/list?n=`+strconv.Itoa(n)+`&last=`+tags[n-1]+`>; rel="next"`)
		}
	}
	regJSON(w, http.StatusOK, map[string]any{"name": org + "/" + name, "tags": tags})
}
