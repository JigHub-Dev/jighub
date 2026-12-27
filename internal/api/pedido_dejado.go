package api

// «Lo que te dejó»: los archivos que un agente (o una persona) deja en un pedido (internal/issues/pedido_dejado.go). Lo lee
// quien puede leer el proyecto; lo deja quien puede entrar cambios.
//
//	GET, POST    .../requests/{number}/files     lo del pedido de un issue
//	GET, POST    .../auto-requests/{tx}/files    lo del pedido automático que tiene ese @N
//	GET, DELETE  .../request-files/{id}          un archivo (?rev=N) o quitarlo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/espacio"
	"jighub/internal/issues"
	"jighub/internal/quota"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// requestFileBody: 5 MB en base64, con el nombre y la envoltura.
const requestFileBody = 7<<20 + 64<<10

const (
	requestFilePublic  = "Proyecto público: cualquiera puede leer lo que dejas aquí."
	requestFilePrivate = "Lo ve quien puede ver el proyecto."
)

type requestFileJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"` // lo puso quien lo dejó: es un dato
	// Kind: markdown | image | download
	Kind      string    `json:"kind"`
	Bytes     int64     `json:"bytes"`
	Rev       int       `json:"rev"`
	By        string    `json:"by"`
	Agent     bool      `json:"agent"`
	Request   int       `json:"request,omitempty"` // el issue al que está anclado
	Change    uint64    `json:"change,omitempty"`  // o el @N
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type requestFilesJSON struct {
	Files []requestFileJSON `json:"files"` // del más antiguo al más nuevo
}

type requestFileIn struct {
	Name string `json:"name"`
	// Text o ContentBase64, uno de los dos.
	Text          *string `json:"text,omitempty"`
	ContentBase64 *string `json:"content_base64,omitempty"`
}

type requestFileSavedJSON struct {
	File   requestFileJSON `json:"file"`
	Public bool            `json:"public"`
	Note   string          `json:"note"` // quién lo ve
}

type requestFileVersionJSON struct {
	Rev   int       `json:"rev"`
	Bytes int64     `json:"bytes"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
}

type requestFileDataJSON struct {
	requestFileJSON
	// Text si el contenido es texto UTF-8; si no, ContentBase64.
	Text          string                   `json:"text,omitempty"`
	ContentBase64 string                   `json:"content_base64,omitempty"`
	Versions      []requestFileVersionJSON `json:"versions"` // la más nueva primero
}

func (a *API) requestFile(org store.Organization, p store.Project, f issues.LeftFile) requestFileJSON {
	return requestFileJSON{ID: f.ID.String(), Name: f.Name, Kind: f.Kind(), Bytes: f.Bytes, Rev: f.Rev, By: f.By, Agent: f.Agent,
		Request: f.Issue, Change: f.Change, UpdatedAt: f.UpdatedAt, URL: a.base(org, p) + "/pedido-archivo/" + f.ID.String()}
}

func (a *API) requestFiles(org store.Organization, p store.Project, list []issues.LeftFile) []requestFileJSON {
	out := make([]requestFileJSON, 0, len(list))
	for _, f := range list {
		out = append(out, a.requestFile(org, p, f))
	}
	return out
}

func (a *API) failRequestFile(w http.ResponseWriter, err error) {
	var invalid issues.LeftInvalid
	var full *quota.Exceeded
	switch {
	case errors.As(err, &invalid):
		fail(w, http.StatusUnprocessableEntity, "invalid", invalid.Error())
	case errors.Is(err, issues.ErrLeftForbidden):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese pedido o ese archivo.")
	case errors.As(err, &full):
		failQuota(w, full, full.Error())
	case errors.Is(err, espacio.ErrUnmeasured):
		fail(w, http.StatusServiceUnavailable, "server_error", "No se pudo comprobar el espacio porque jig no responde. Inténtalo de nuevo en un momento.")
	default:
		a.failIssue(w, err)
	}
}

// requestFileRef lee de la ruta en qué pedido y pone al día el índice del tronco: quien acaba de entrar su cambio ya puede
// nombrarlo.
func (a *API) requestFileRef(w http.ResponseWriter, r *http.Request, p store.Project) (issues.LeftRef, bool) {
	raw := r.PathValue("tx")
	if raw == "" {
		n, good := a.issueNumber(w, r)
		if good {
			a.refreshLands(r.Context(), p)
		}
		return issues.LeftRef{Issue: n}, good
	}
	tx, err := strconv.ParseUint(raw, 10, 63)
	if err != nil || tx == 0 {
		fail(w, http.StatusNotFound, "not_found", "No hay ese cambio.")
		return issues.LeftRef{}, false
	}
	a.refreshLands(r.Context(), p)
	return issues.LeftRef{Change: tx}, true
}

// leftBy es quien llama como quien deja o quita: de un agente responde su responsable.
func (a *API) leftBy(ctx context.Context, c caller) (issues.LeftBy, error) {
	by := issues.LeftBy{ID: c.actor.ID, Owner: c.actor.ID, Name: c.actor.Handle, Agent: !c.actor.IsHuman()}
	if !by.Agent {
		return by, nil
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err == nil && u.ResponsibleUserID != nil {
		by.Owner = *u.ResponsibleUserID
	}
	return by, err
}

func (a *API) requestFileList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ref, good := a.requestFileRef(w, r, p)
	if !good {
		return
	}
	list, err := a.iss.Issues.Left(r.Context(), cp, ref)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	ok(w, requestFilesJSON{Files: a.requestFiles(org, p, list)})
}

// requestFileWriter comprueba que quien llama puede dejar o quitar en este proyecto.
func (a *API) requestFileWriter(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Organization, store.Project, conv.Project, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, org, p, cp, false
	}
	if !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return r, org, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, org, p, cp, good
}

func (a *API) requestFileLeave(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.requestFileWriter(w, r, c)
	if !good {
		return
	}
	ref, good := a.requestFileRef(w, r, p)
	if !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in requestFileIn
	if !readBody(w, r, &in, bodyRules{max: requestFileBody, strict: true, tooBig: "content: cada archivo puede medir 5 MB como mucho."}) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	var data []byte
	switch {
	case (in.Text == nil) == (in.ContentBase64 == nil):
		fail(w, http.StatusUnprocessableEntity, "invalid", "Manda text o content_base64, uno de los dos.")
		return
	case in.Text != nil:
		data = []byte(*in.Text)
	default:
		var err error
		if data, err = base64.StdEncoding.DecodeString(*in.ContentBase64); err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", "content_base64 no es base64.")
			return
		}
	}
	by, err := a.leftBy(r.Context(), c)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	f, err := a.iss.Issues.Leave(r.Context(), cp, by, ref, in.Name, data)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	out := requestFileSavedJSON{File: a.requestFile(org, p, f), Public: p.Visibility == authz.VisPublic, Note: requestFilePrivate}
	if out.Public {
		out.Note = requestFilePublic
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
}

// requestFileRead lee el archivo {id}. Lo anclado a un issue se apaga con la sección de issues.
func (a *API) requestFileRead(w http.ResponseWriter, r *http.Request, p store.Project, cp conv.Project, rev int) (issues.LeftFile, []byte, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failRequestFile(w, issues.ErrNotFound)
		return issues.LeftFile{}, nil, false
	}
	f, data, err := a.iss.Issues.LeftShown(r.Context(), cp, id, rev)
	if err != nil {
		a.failRequestFile(w, err)
		return f, nil, false
	}
	if f.Issue > 0 && secciones.Off(p, secciones.Issues) {
		fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagada la sección "+secciones.Issues.Name()+".")
		return f, nil, false
	}
	return f, data, true
}

func (a *API) requestFileGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rev := 0
	if v := r.URL.Query().Get("rev"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "rev es el número de una versión.")
			return
		}
		rev = int(n)
	}
	f, data, good := a.requestFileRead(w, r, p, cp, rev)
	if !good {
		return
	}
	versions, err := a.iss.Issues.LeftVersions(r.Context(), cp, f.ID)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	if rev > 0 {
		f.Rev, f.Bytes = rev, int64(len(data))
	}
	out := requestFileDataJSON{requestFileJSON: a.requestFile(org, p, f), Versions: []requestFileVersionJSON{}}
	if issues.LeftIsText(data) {
		out.Text = string(data)
	} else {
		out.ContentBase64 = base64.StdEncoding.EncodeToString(data)
	}
	for _, v := range versions {
		out.Versions = append(out.Versions, requestFileVersionJSON{Rev: v.Rev, Bytes: v.Bytes, By: v.By, At: v.At})
	}
	okDiff(w, out) // sin escapar <, > y &: un HTML de 5 MB pasaría a ser seis veces mayor
}

func (a *API) requestFileRemove(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, p, cp, good := a.requestFileWriter(w, r, c)
	if !good {
		return
	}
	f, _, good := a.requestFileRead(w, r, p, cp, 0)
	if !good {
		return
	}
	by, err := a.leftBy(r.Context(), c)
	if err != nil {
		a.failRequestFile(w, err)
		return
	}
	if _, err := a.iss.Issues.Unleave(r.Context(), cp, by, f.ID, a.can(r.Context(), c, authz.ProjectSettings, p)); err != nil {
		a.failRequestFile(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
