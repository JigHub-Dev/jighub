package jigd

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Crear, traer y borrar proyectos (docs/PROTOCOLO.md de jig). `project_create` crea uno cuyo `@1` son los archivos que viajan en la
// petición (clase `create`); `git_import` lo crea desde un repositorio git que ya está en el disco del servidor (clase `admin`, con ruta
// absoluta: jighub y jigd tienen que ver la misma carpeta) y `import_status` dice cómo va; `project_delete` lo borra, tras tomar un
// respaldo (clase `admin` del proyecto).
func init() {
	readOnlyOps["project_info"] = true
	readOnlyOps["import_status"] = true
	for op := range importOps {
		writeOps[op] = true
	}
	writeOps["project_create"] = true
	writeOps["project_delete"] = true
}

// importOps son las operaciones que crean un proyecto desde el disco de jigd: tardan (importTimeout). jighub las envía siempre a
// petición de una persona con permiso de crear proyectos en la organización. Por red llevan `all:admin` (alcances.go): con un jigd
// que solo aloja, es el único que lee una carpeta suya, y solo las de `[intake] import_roots`.
var importOps = map[string]bool{"git_import": true}

// gitImportArgs es todo lo que puede llevar una petición de `git_import` (ver tokenAsk).
var gitImportArgs = []string{"project", "repo", "history", "branch"}

// ImportRepoDir es la carpeta que jigd lee al importar: el clon que jighub hace bajo workDir (JIGHUB_IMPORT_DIR). La elige jighub
// con el identificador que generó para la importación; de quien importa no entra nada en la ruta. El emisor no firma ningún
// `git_import` con otra.
func ImportRepoDir(workDir string, id uuid.UUID) string {
	return filepath.Join(workDir, "importaciones", id.String(), "repo.git")
}

type importKey struct{}

// WithImport dice por qué importación se hace el `git_import` de ctx. Sin ella el emisor no lo firma.
func WithImport(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, importKey{}, id)
}

// importTimeout es el plazo de `git_import`: el servidor lee todo el repositorio y escribe cada @N antes de contestar.
const importTimeout = 45 * time.Minute

// deleteTimeout es el plazo de `project_delete`: antes de borrar, el servidor toma y verifica un respaldo.
const deleteTimeout = 15 * time.Minute

type reqIDKey struct{}

// WithRequestID fija el `id` de la petición que haga Call con este contexto. Un `id` repetido en `project_create` y `git_import` hace que
// jigd compruebe el estado y devuelva la respuesta de la primera vez: es lo que permite reintentar una importación sin duplicarla.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, reqIDKey{}, id)
}

// reqSeq numera las peticiones de todos los clientes del proceso.
var reqSeq atomic.Uint64

// idPrefix distingue las peticiones de este proceso de las de otros. jigd recuerda la respuesta de `start`, `release`, `sync` y
// compañía por `id` (sin mirar los argumentos ni quién la pide): un contador que empieza en 1 en cada arranque devolvería, tras
// reiniciar jighub, la carpeta de otra petición en lugar de hacer la nueva.
var idPrefix = func() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read no devuelve error desde Go 1.24
	return "jh-" + hex.EncodeToString(b[:]) + "-"
}()

// RequestID es el `id` que puso WithRequestID, o "". Lo usa quien imita a jigd en las pruebas.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(reqIDKey{}).(string)
	return id
}

func (c *Client) requestID(ctx context.Context) string {
	if id := RequestID(ctx); id != "" {
		return id
	}
	return idPrefix + strconv.FormatUint(reqSeq.Add(1), 10)
}

// Created es lo que contesta `project_create`.
type Created struct {
	Project string `json:"project"`
	Tx      uint64 `json:"tx"`
	Files   int    `json:"files"`
}

// SourceFile es un archivo que viaja en `project_create`: su contenido tal cual, sea texto o no.
type SourceFile struct {
	Path       string
	Content    []byte
	Executable bool
}

// maxInlineFiles es lo que puede ocupar la lista de archivos de `project_create`: jig lee la petición en una línea de 4 MiB.
const maxInlineFiles = 4<<20 - 64<<10

// ErrTooLargeToCreate: esos archivos no caben en una petición de `project_create`.
var ErrTooLargeToCreate = errors.New("los archivos no caben en una petición de project_create")

// ProjectCreateFiles es ProjectCreate con archivos de cualquier contenido y su marca de ejecutable.
func (c *Client) ProjectCreateFiles(ctx context.Context, project string, files []SourceFile, human, agent string) (Created, error) {
	list := make([]map[string]any, 0, len(files))
	for _, f := range files {
		item := map[string]any{"path": f.Path}
		// Texto si al escribirlo en JSON no ocupa más que en base64 (los caracteres de control y <, >, & se escapan).
		encoded := base64.StdEncoding.EncodedLen(len(f.Content))
		text, err := json.Marshal(string(f.Content))
		if err == nil && utf8.Valid(f.Content) && len(text) <= encoded+2 {
			item["content"] = string(f.Content)
		} else {
			item["content_base64"] = base64.StdEncoding.EncodeToString(f.Content)
		}
		if f.Executable {
			item["executable"] = true
		}
		list = append(list, item)
	}
	if size, err := json.Marshal(list); err != nil {
		return Created{}, err
	} else if len(size) > maxInlineFiles {
		return Created{}, ErrTooLargeToCreate
	}
	args := map[string]any{"project": project, "files": list}
	if human != "" {
		args["human"] = human
	}
	if agent != "" {
		args["agent"] = agent
	}
	var out Created
	err := c.Call(ctx, "project_create", args, &out)
	return out, err
}

// ProjectCreate crea el proyecto con un `@1` que tiene exactamente `files` (ruta relativa → texto). `human` y `agent` dicen quién lo
// pidió; vacíos, `@1` queda a nombre de la identidad del token (o de `jig` por el socket).
func (c *Client) ProjectCreate(ctx context.Context, project string, files map[string]string, human, agent string) (Created, error) {
	list := make([]map[string]any, 0, len(files))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		list = append(list, map[string]any{"path": path, "content": files[path]})
	}
	args := map[string]any{"project": project, "files": list}
	if human != "" {
		args["human"] = human
	}
	if agent != "" {
		args["agent"] = agent
	}
	var out Created
	err := c.Call(ctx, "project_create", args, &out)
	return out, err
}

// GitImported es lo que contesta `git_import`.
type GitImported struct {
	Project          string   `json:"project"`
	Branch           string   `json:"branch"`
	Commits          int      `json:"commits"`
	Files            int      `json:"files"`
	Head             string   `json:"head"`
	Tx               uint64   `json:"tx"`
	History          bool     `json:"history"`
	ManifestChecked  int      `json:"manifest_checked"`
	ManifestMismatch int      `json:"manifest_mismatch_count"`
	SubmodulesSkiped []string `json:"submodules_skipped"`
	Ms               int64    `json:"ms"`
	// Excluded es lo que jig dejó fuera por no ser código fuente (los primeros); ExcludedCount, cuántos en total.
	Excluded      []ExcludedFile `json:"excluded"`
	ExcludedCount int            `json:"excluded_count"`
}

// ExcludedFile es un archivo que una importación dejó fuera y por qué.
type ExcludedFile struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// GitImport crea el proyecto desde la rama `branch` del repositorio git `repo` (ruta absoluta en el disco de jigd). Con `history` hay un
// `@N` por confirmación de primer padre; sin ella, un solo `@1` con el árbol de la punta.
func (c *Client) GitImport(ctx context.Context, project, repo, branch string, history bool) (GitImported, error) {
	args := map[string]any{"project": project, "repo": repo, "history": history}
	if branch != "" {
		args["branch"] = branch
	}
	var out GitImported
	err := c.Call(ctx, "git_import", args, &out)
	return out, err
}

// ImportStatus es cómo va un `git_import`. State: `importing`, `done`, `failed` (con Error) o `unknown`. Done y Total son
// confirmaciones ya escritas como `@N`; el avance vive en la memoria de jigd, así que tras reiniciarlo solo viene State.
type ImportStatus struct {
	State string `json:"state"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ImportStatus pregunta, por otra conexión, por el `git_import` del proyecto.
func (c *Client) ImportStatus(ctx context.Context, project string) (ImportStatus, error) {
	var out ImportStatus
	err := c.Call(ctx, "import_status", map[string]any{"project": project}, &out)
	return out, err
}

// Deleted es lo que contesta `project_delete`: el respaldo que quedó, por qué no quedó (BackupSkipped, "over_cap" si no cabía en
// el tope del servidor) y los restos que no se pudieron borrar. Cuando se lee, el proyecto ya está borrado: por eso leerlo no falla
// nunca y lo que venga con otra forma queda sin confirmar.
type Deleted struct {
	Backup        Backup
	BackupSkipped string
	Warnings      []string
}

// Backup es el respaldo que jig dice haber guardado al borrar.
type Backup struct {
	Bytes     *int64 `json:"bytes"`
	ExpiresMs int64  `json:"expires_ms"` // hasta cuándo lo guarda, en ms desde 1970; 0 (jig manda nulo) si no caduca
	Raw       string `json:"-"`          // lo que mandó jig si fue un texto (uno anterior manda la ruta): no confirma nada
}

// Confirmed dice si jig confirmó el respaldo con su forma: `{bytes, expires_ms}`.
func (b Backup) Confirmed() bool { return b.Bytes != nil }

// String es lo que se anota en el registro y en la auditoría.
func (b Backup) String() string {
	switch {
	case b.Confirmed() && b.ExpiresMs == 0:
		return "sin caducidad"
	case b.Confirmed():
		return "hasta " + time.UnixMilli(b.ExpiresMs).UTC().Format(time.RFC3339)
	case b.Raw != "":
		return b.Raw
	}
	return "sin confirmar"
}

// UnmarshalJSON nunca devuelve error (ver Deleted).
func (d *Deleted) UnmarshalJSON(raw []byte) error {
	var f map[string]json.RawMessage
	_ = json.Unmarshal(raw, &f)
	*d = Deleted{}
	if json.Unmarshal(f["backup"], &d.Backup.Raw) != nil && json.Unmarshal(f["backup"], &d.Backup) != nil {
		d.Backup = Backup{}
	}
	_ = json.Unmarshal(f["backup_skipped"], &d.BackupSkipped)
	_ = json.Unmarshal(f["warnings"], &d.Warnings)
	return nil
}

// CapDeleteExpectHead es la capacidad que `ping` anuncia cuando `project_delete` entiende `expect_head` y lo comprueba a la vez
// que `expect_project_id`. Un jigd sin ella ignora `expect_head` y borra.
const CapDeleteExpectHead = "delete_expect_head"

// CapExpectProjectID es la capacidad que `ping` anuncia cuando toda operación comprueba `expect_project_id`. Un jigd sin ella
// lo ignora.
const CapExpectProjectID = "expect_project_id"

// ErrNoExpectedID: jigd sabe comprobar qué proyecto se va a borrar y no hay id que darle, así que no se borra.
var ErrNoExpectedID = errors.New("jigd: no se sabe el id del proyecto que se va a borrar")

type expectKey struct{}

// expected es lo que jig comprueba antes de borrar.
type expected struct {
	projectID string
	heads     map[string]uint64
}

// ExpectDelete deja en el contexto lo que ProjectDelete pide a jig comprobar antes de borrar, las dos cosas juntas: que el proyecto
// de ese nombre sigue siendo projectID, y que heads son las puntas de TODOS los troncos, también los cerrados, y nada espera para
// entrar. Un jigd sin la capacidad borra como siempre. Si no se le puede preguntar, o la tiene y no se sabe el id, es un error y
// no hay que borrar.
func (c *Client) ExpectDelete(ctx context.Context, projectID string, heads map[string]uint64) (context.Context, error) {
	if heads == nil {
		heads = map[string]uint64{} // sin puntas jig se niega; un `null` sería como no pedirlo
	}
	return c.expectIf(ctx, CapDeleteExpectHead, expected{projectID, heads})
}

// ExpectProject deja en el contexto solo el id: es para el borrado que confirma un dueño, que quiere quitar ese proyecto tenga lo
// que tenga, y por eso no compara puntas. Sin la capacidad `expect_project_id` borra como siempre; con ella y sin id es
// ErrNoExpectedID.
func (c *Client) ExpectProject(ctx context.Context, projectID string) (context.Context, error) {
	return c.expectIf(ctx, CapExpectProjectID, expected{projectID: projectID})
}

func (c *Client) expectIf(ctx context.Context, capability string, e expected) (context.Context, error) {
	caps, err := c.capabilities(ctx)
	if err != nil {
		return ctx, err
	}
	if !slices.Contains(caps, capability) {
		return ctx, nil
	}
	if e.projectID == "" {
		return ctx, ErrNoExpectedID
	}
	return context.WithValue(ctx, expectKey{}, e), nil
}

// ExpectedGone dice si jig no borró porque ya no hay ningún proyecto con ese nombre (`ProjectMismatch` con `actual: null`).
func ExpectedGone(err error) bool {
	var e *Error
	var d map[string]json.RawMessage
	if !errors.As(err, &e) || e.Code != "ProjectMismatch" || json.Unmarshal(e.Details, &d) != nil {
		return false
	}
	return string(d["actual"]) == "null"
}

// DeleteRefusal es por qué `project_delete` se negó a borrar por lo que se esperaba: "project_mismatch" (el nombre es ya de otro
// proyecto, o de ninguno), "head_moved" (una punta es otra, o hay otro tronco), "pending" (algo espera para entrar),
// "expect_head_needs_every_trunk" o "" si fue por otra cosa.
func DeleteRefusal(err error) string {
	var e *Error
	var d struct {
		Reason string `json:"reason"`
	}
	if !errors.As(err, &e) {
		return ""
	}
	if e.Code == "ProjectMismatch" {
		return "project_mismatch"
	}
	if json.Unmarshal(e.Details, &d) != nil {
		return ""
	}
	switch {
	case e.Code == "Conflict" && (d.Reason == "head_moved" || d.Reason == "pending"),
		e.Code == "InvalidArgument" && d.Reason == "expect_head_needs_every_trunk":
		return d.Reason
	}
	return ""
}

// ProjectDelete borra el proyecto en jigd, sin vuelta atrás. `confirm` es su nombre escrito otra vez.
func (c *Client) ProjectDelete(ctx context.Context, project, confirm, agent string) (Deleted, error) {
	args := map[string]any{"project": project, "confirm": confirm}
	if agent != "" {
		args["agent"] = agent
	}
	if e, ok := ctx.Value(expectKey{}).(expected); ok {
		args["expect_project_id"] = e.projectID
		if e.heads != nil {
			args["expect_head"] = e.heads
		}
	}
	var out Deleted
	err := c.Call(ctx, "project_delete", args, &out)
	return out, err
}

// BusyFolders son las carpetas ocupadas que hicieron que `project_delete` se negara (nil si fue por otra cosa).
func BusyFolders(err error) []string {
	var e *Error
	if !errors.As(err, &e) || e.Code != "Conflict" {
		return nil
	}
	var d struct {
		Reason  string            `json:"reason"`
		Folders []json.RawMessage `json:"folders"`
	}
	if json.Unmarshal(e.Details, &d) != nil || d.Reason != "busy_folders" {
		return nil
	}
	out := make([]string, 0, len(d.Folders))
	for _, raw := range d.Folders { // el nombre suelto o un objeto con `folder`
		var name string
		if json.Unmarshal(raw, &name) != nil {
			var o struct {
				Folder string `json:"folder"`
			}
			_ = json.Unmarshal(raw, &o)
			name = o.Folder
		}
		if name != "" {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		out = append(out, "una carpeta")
	}
	return out
}

// IsBusy dice si jigd contestó que está ocupado con eso mismo.
func IsBusy(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "Busy"
}

// IsConflict dice si el error es un Conflict de jigd (por ejemplo, un proyecto con ese nombre ya existe).
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "Conflict"
}
