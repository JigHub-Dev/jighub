package api

// Los adjuntos de una versión por la API: subir (o reemplazar) y borrar, para que un guion publique sus binarios sin pasar por
// la web. El cuerpo es el archivo tal cual. Las reglas son las de la web: project.land, nombres protegidos, topes y espacio.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/subidas"
)

// IsReleaseAssetUpload dice si es la ruta que sube un adjunto. path va partido como lo parte el enrutador (una barra escapada
// dentro de un segmento no separa).
func IsReleaseAssetUpload(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 10 && p[1] == "api" && p[2] == "v1" && p[3] == "projects" && p[6] == "releases" && p[8] == "assets"
}

func attachmentView(base string, rel releases.Release, at releases.Attachment) assetJSON {
	d := base + "/versiones/" + url.PathEscape(rel.Tag) + "/descargar/" + url.PathEscape(at.Name)
	return assetJSON{Name: at.Name, Format: "upload", State: "ready", Size: at.Size, SHA256: at.SHA256, DownloadURL: d, SHA256URL: d + ".sha256", BuiltAt: at.UploadedAt, Downloads: at.Downloads, Tx: rel.Tx, Trunk: rel.Trunk, UploadedBy: at.UploadedBy}
}

// errAnswered corta una subida cuando la respuesta ya salió (quien subía dejó de poder mientras llegaba el archivo).
var errAnswered = errors.New("api: ya contestada")

// atEnd llama a check cuando el archivo llegó entero, antes de que quien lo lee lo dé por bueno.
type atEnd struct {
	r     io.Reader
	check func() error
}

func (a atEnd) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if errors.Is(err, io.EOF) {
		if cerr := a.check(); cerr != nil {
			return n, cerr
		}
	}
	return n, err
}

// assetWriting comprueba lo común de subir y borrar: el proyecto, project.land, los bloqueos y que la versión exista.
func (a *API) assetWriting(w http.ResponseWriter, r *http.Request, c caller) (org store.Organization, p store.Project, rel releases.Release, good bool) {
	org, p, _, good = a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return org, p, rel, false
	}
	rel, good = a.relOf(w, r, c, p)
	return org, p, rel, good
}

func (a *API) assetUpload(w http.ResponseWriter, r *http.Request, c caller) {
	// Lo que se rechaza sin leer el archivo cierra la conexión: no se traga 256 MiB para nada.
	stored := false
	defer func() {
		if !stored {
			w.Header().Set("Connection", "close")
		}
	}()
	org, p, rel, good := a.assetWriting(w, r, c)
	if !good {
		return
	}
	replace := false
	switch r.URL.Query().Get("replace") {
	case "":
	case "true":
		replace = true
	case "false":
	default:
		failDetails(w, http.StatusBadRequest, "invalid_request", "`replace` es true o false.",
			campoerr.Dato{Field: "replace", Allowed: []string{"true", "false"}})
		return
	}
	if !subidas.OnlyType(r, "application/octet-stream") {
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el archivo como cuerpo, con Content-Type: application/octet-stream.")
		return
	}
	if a.rel.Slot == nil || a.rel.Body == nil {
		fail(w, http.StatusNotImplemented, "not_available", "Esta instalación no admite subidas por la API.")
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil || who.ID == nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	free, good := a.rel.Slot(*who.ID, org.ID, c.ip)
	if !good {
		failUploads(w)
		return
	}
	defer free()
	body := &sent{r: a.rel.Body(w, http.MaxBytesReader(w, r.Body, releases.MaxAttachmentSize+1))}
	// Recibirlo puede tardar minutos: se vuelve a mirar el token, el permiso, el archivado y los bloqueos antes de guardar.
	checked := atEnd{body, func() error {
		now, cur, ok := a.stillMay(w, r, c, p, authz.ProjectLand)
		if !ok || !a.gateBlocked(w, r, now, cur) {
			return errAnswered
		}
		return nil
	}}
	save := a.rel.Rels.AddAttachment
	if replace {
		save = a.rel.Rels.ReplaceAttachment
	}
	att, err := save(ctx, p, rel, who, r.PathValue("name"), releases.WithSize(checked, r.ContentLength))
	var tooBig *http.MaxBytesError
	var full *quota.Exceeded
	switch {
	case err == nil:
		stored = true
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(attachmentView(a.base(org, p), rel, att))
	case errors.Is(err, errAnswered):
	case errors.As(err, &tooBig):
		failTooBig(w, "El archivo pasa el tope de "+releases.HumanBytes(releases.MaxAttachmentSize)+" por archivo: divídelo o enlázalo en las notas.", "release_asset", releases.MaxAttachmentSize)
	case body.err != nil:
		fail(w, http.StatusRequestTimeout, "too_slow", "El archivo no llegó entero o llegaba demasiado despacio. Vuelve a enviarlo.")
	case errors.Is(err, authz.ErrDiskFull):
		_, _ = io.Copy(io.Discard, body) // puede cortar a media subida: que quien sube reciba la respuesta y no un corte de conexión
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.Is(err, espacio.ErrUnmeasured):
		fail(w, http.StatusServiceUnavailable, "server_error", "No se pudo comprobar el espacio porque jig no responde. Inténtalo de nuevo en un momento.")
	case errors.As(err, &full):
		failQuota(w, full, full.Error())
	default:
		a.failRel(w, err)
	}
}

func (a *API) assetDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, rel, good := a.assetWriting(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	att, err := a.rel.Rels.AttachmentNamed(ctx, rel, r.PathValue("name"))
	if err == nil {
		err = a.rel.Rels.DeleteAttachment(ctx, p, who, rel, att.ID)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, releases.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "Esta versión no tiene ningún adjunto con ese nombre.")
	default:
		a.failRel(w, err)
	}
}
