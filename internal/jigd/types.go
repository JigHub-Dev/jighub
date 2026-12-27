package jigd

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Kind es el tipo de un registro del tronco: `import`, `land` o `revert` (con `of`, el @N revertido).
type Kind struct {
	Type string  `json:"type"`
	Of   *uint64 `json:"of,omitempty"`
}

// Record es una línea del tronco tal como la devuelve `log`.
type Record struct {
	Tx     uint64  `json:"tx"`
	Parent uint64  `json:"parent"`
	Agent  string  `json:"agent"`
	Model  *string `json:"model"`
	Human  *string `json:"human"`
	// P13: quién responde por el agente; Verified solo si salió de un token autenticado (los que emite jighub).
	Responsible  *Responsibility `json:"responsible"`
	MergedBy     *string         `json:"merged_by"` // quien unió un cambio de otro autor (P3.1); nil si el llamador era el autor
	Kind         Kind            `json:"kind"`
	Files        int             `json:"files"`
	Folder       string          `json:"folder"`
	Motive       string          `json:"motive"`
	Task         string          `json:"task"`
	Links        int             `json:"links"`
	HasNotes     bool            `json:"has_notes"`
	GitCommit    *string         `json:"git_commit"`
	OriginCommit *string         `json:"origin_commit"` // el SHA que tenía en el repositorio del que llegó; con fusiones no es el del espejo
	// RevertedBy es el @N que deshizo este cambio, si lo hay.
	RevertedBy *uint64 `json:"reverted_by,omitempty"`
	TimeUnixMs int64   `json:"time_unix_ms"`
	// DeclaredOrigin: el cambio llegó subido con jig desde otro jig (jig 307). Agente, tarea, motivo, fecha y notas son los
	// del origen, y lo que dice de sus comprobaciones no lo comprobó este servidor.
	DeclaredOrigin *DeclaredOrigin `json:"declared_origin,omitempty"`
	// Omitted: lo que el origen no publicó de un cambio declarado (Omitted*).
	Omitted []string `json:"omitted,omitempty"`
	// Claimed: lo que el cambio dice de sí y nadie comprobó. De lo subido desde git trae el autor de la confirmación.
	Claimed *Claimed `json:"claimed,omitempty"`
}

// Claimed es el `claimed` de `log` y `show`.
type Claimed struct {
	Author string `json:"author,omitempty"` // «Nombre <correo>»
}

// GitAuthor es el autor de la confirmación de git de un cambio subido desde git. De otro cambio no se toma: lo escribe
// cualquiera.
func (r Record) GitAuthor() (name, email string) {
	if r.Claimed == nil || r.Declared() || !r.Uploaded() {
		return "", ""
	}
	name = r.Claimed.Author
	if i := strings.LastIndex(name, "<"); i >= 0 && strings.HasSuffix(name, ">") {
		name, email = name[:i], name[i+1:len(name)-1]
	}
	return strings.TrimSpace(name), strings.TrimSpace(email)
}

// DeclaredOrigin es lo que el jig de origen declara de un cambio. Ninguno de sus datos está comprobado aquí.
type DeclaredOrigin struct {
	ProjectID string          `json:"project_id"`
	Check     *DeclaredCheck  `json:"check"` // nil: no dice ninguna
	Zones     []DeclaredCheck `json:"zones"`
	AgentTest *bool           `json:"agent_test"` // si pasó la prueba del agente; nil: no lo dice
	Green     string          `json:"green"`      // "fast", "full" o vacío si no lo dice
}

// DeclaredCheck es una orden que el origen dice haber corrido. La duración es la suya, sin tope de signo.
type DeclaredCheck struct {
	Command    string `json:"command"`
	DurationMs uint64 `json:"duration_ms"`
}

// Lo que puede venir en `omitted`; el motivo se llama `reason` en la ficha que sube jig.
const (
	OmittedAgent  = "agent"
	OmittedModel  = "model"
	OmittedTask   = "task"
	OmittedMotive = "reason"
	OmittedNotes  = "notes"
	OmittedCheck  = "check"
	OmittedZones  = "zones"
	OmittedFiles  = "files" // faltan versiones de archivos
)

// Declared dice si el cambio se subió con jig y su historia es la que declara el origen.
func (r Record) Declared() bool { return r.DeclaredOrigin != nil }

// Omits dice si el origen dejó sin publicar ese dato.
func (r Record) Omits(what string) bool { return slices.Contains(r.Omitted, what) }

// Unpublished es un cambio declarado que llega sin archivos publicados. Su ficha llega igual: no hay huecos en la numeración.
func (r Record) Unpublished() bool { return r.Declared() && r.Files == 0 }

// UploadTask es la tarea con la que jig anota cada @N de `jig git upload` sobre un proyecto que ya existía (operación
// `git_bundle_apply`, jig @298). La pone el servidor, y el SHA de origen que la acompaña no lo puede declarar nadie por la red:
// jigd quita `git` de toda petición que le llega así.
const UploadTask = "subida desde git"

// Uploaded dice si el registro es historia que alguien trajo de su máquina y no un cambio nuevo: no avisa, no cierra issues, no
// suma actividad a nadie (docs/WEBHOOKS.md, «Historia subida desde git»). Lo que entra por `git push` al espejo trae SHA de origen pero no esta tarea.
func (r Record) Uploaded() bool {
	return r.Declared() || (r.Kind.Type == "land" || r.Kind.Type == "import") && r.OriginCommit != nil && r.Task == UploadTask
}

// IndexKind es la clase con la que el índice de jighub guarda el registro: la historia traída es `import`, igual que el @1 de
// una importación, y así ninguna cuenta de actividad, aviso ni `fixes`, que miran los `land`, la toma por un cambio nuevo.
func (r Record) IndexKind() string {
	if r.Uploaded() {
		return "import"
	}
	return r.Kind.Type
}

// Time devuelve la hora del registro.
func (r Record) Time() time.Time { return time.UnixMilli(r.TimeUnixMs) }

// LogResult es la respuesta de `log`: registros del más nuevo al más viejo.
type LogResult struct {
	Project string   `json:"project"`
	Tip     uint64   `json:"tip"`
	Records []Record `json:"records"`
}

// Link enlaza un cambio con otro (`follows`, `fixes`, `relates`, `reverts`, ...).
type Link struct {
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Motive string `json:"motive"`
	Tx     uint64 `json:"tx"`
}

// Notes es la nota larga que el agente guardó con `--notes`.
type Notes struct {
	Bytes int    `json:"bytes"`
	Hash  string `json:"hash"`
	Text  string `json:"text"`
}

// AgentSays es lo que dice el agente del cambio (aparte de lo que comprobó el servidor).
type AgentSays struct {
	Agent  string `json:"agent"`
	Links  []Link `json:"links"`
	Motive string `json:"motive"`
	Notes  *Notes `json:"notes"`
	Task   string `json:"task"`
}

// Check es el resultado del `check` que corrió el servidor al unir.
type Check struct {
	Command    string `json:"command"`
	DurationMs int64  `json:"duration_ms"`
}

// ServerSaw es la evidencia que solo produce el servidor.
type ServerSaw struct {
	AgentTest  json.RawMessage `json:"agent_test"`
	ApprovedBy json.RawMessage `json:"approved_by"`
	Approval   json.RawMessage `json:"approval"` // resumen de la aprobación por la que entró (un `approvals` de uno), si la hubo
	BatchID    int64           `json:"batch_id"` // el lote de la cola de land en que entró (`queue.recent[].batch_id`)
	BatchSize  int             `json:"batch_size"`
	Check      *Check          `json:"check"`
	Warnings   json.RawMessage `json:"warnings"` // avisos con que entró (internal/filtro)
	Repair     json.RawMessage `json:"repair"`
	Resolver   json.RawMessage `json:"resolver"`
	RevertedBy json.RawMessage `json:"reverted_by"`
	Verified   json.RawMessage `json:"verified"`
	Zones      json.RawMessage `json:"zones"`
	// Injertos (P1): de dónde vino este cambio (si entró con `graft`) y adónde se injertó (si se llevó a otro tronco).
	GraftedFrom *GraftFrom `json:"grafted_from"`
	GraftedTo   []GraftTo  `json:"grafted_to"`
}

// GraftFrom dice que un cambio entró injertado: los cambios `From..To` del tronco `Trunk`.
type GraftFrom struct {
	Trunk  string `json:"trunk"`
	From   uint64 `json:"from"`
	To     uint64 `json:"to"`
	Squash bool   `json:"squash"`
	Exact  bool   `json:"exact"`
}

// GraftTo dice que este cambio se injertó como `Tx` en el tronco `Trunk`.
type GraftTo struct {
	Trunk  string `json:"trunk"`
	Tx     uint64 `json:"tx"`
	From   uint64 `json:"from"` // tramo del tronco consultado que llevó ese injerto
	To     uint64 `json:"to"`
	Squash bool   `json:"squash"`
	Exact  bool   `json:"exact"`
}

// Change es un archivo tocado por un cambio.
type Change struct {
	Op   string `json:"op"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	// OldPath es la ruta de antes de un renombre. `show` no la da: la pone jighub con lo que empareja el diff.
	OldPath string `json:"old_path,omitempty"`
}

// Links reúne los enlaces entrantes y salientes de un cambio.
type Links struct {
	In  []Link `json:"in"`
	Out []Link `json:"out"`
}

// Show es la ficha completa de un @N.
type Show struct {
	Record
	AgentSays AgentSays         `json:"agent_says"`
	ServerSaw ServerSaw         `json:"server_saw"`
	Changes   []Change          `json:"changes"`
	LinkSet   Links             `json:"links"`
	PostNotes []json.RawMessage `json:"post_notes"`
	Manifest  string            `json:"manifest"`
	Report    *RevertReport     `json:"report"` // de una reversión o un revertido: el informe guardado del @N revertido
}

// RevertReport es lo que se usa aquí del informe que el verificador de jig guarda antes de revertir (reports/<c>.json, F4 §3.1).
type RevertReport struct {
	Revert uint64 `json:"revert"`  // el @N previsto para su reversión
	TimeMs int64  `json:"time_ms"` // la hora de ese registro
}

// ByVerifier dice si este @N es una reversión que hizo el verificador de jig, y es lo único que permite decir «lo revirtió el
// servidor». El autor no lo prueba (por el socket cualquiera firma como «jigd») ni las pruebas que trae verify_status (salen del
// informe del @N revertido, también en una reversión pedida a mano después). El informe solo lo escribe el verificador, y tiene
// que nombrar este @N y esta hora, porque el @N que anota es el previsto.
func (s Show) ByVerifier() bool {
	return s.Kind.Type == "revert" && s.Report != nil && s.Report.Revert == s.Tx && s.Report.TimeMs == s.TimeUnixMs
}

// UnmarshalJSON resuelve que `links` es un número en `log` y un objeto en `show`.
func (s *Show) UnmarshalJSON(b []byte) error {
	type plain Show
	aux := struct {
		*plain
		Links json.RawMessage `json:"links"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	// Record también define `links` (número); el cuerpo de show trae un objeto: se lee por separado.
	var l Links
	if len(aux.Links) > 0 && aux.Links[0] == '{' {
		if err := json.Unmarshal(aux.Links, &l); err != nil {
			return err
		}
	}
	s.LinkSet = l
	return nil
}

// FileDiff es un archivo dentro de un diff.
type FileDiff struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Diff    string `json:"diff,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
	Note    string `json:"note,omitempty"`
	// NoteCode es lo que dice Note, para decidir (NoteBinary…); Note es para leer.
	NoteCode string `json:"note_code,omitempty"`
	// Similarity es el % en común de un renombre; 0 si no lo es.
	Similarity int `json:"similarity,omitempty"`
}

// UnmarshalJSON admite el nombre con que jig manda el origen de un renombre (`from`) y quita la nota de que el
// contenido no cambió de un alta o una baja, que solo la lleva un archivo vacío.
func (f *FileDiff) UnmarshalJSON(b []byte) error {
	type plain FileDiff
	aux := struct {
		*plain
		From string `json:"from"`
	}{plain: (*plain)(f)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if f.OldPath == "" {
		f.OldPath = aux.From
	}
	if f.NoteCode == "" {
		f.NoteCode = note313(f.Note)
	}
	if (f.Op == "add" || f.Op == "delete") && f.Diff == "" && !f.Binary && f.Added+f.Removed == 0 && f.SameContent() {
		f.Note, f.NoteCode = "", ""
	}
	return nil
}

// DiffLabel dice qué cambio o rango describe el diff.
type DiffLabel struct {
	Kind   string `json:"kind"`
	Tx     uint64 `json:"tx"`
	Motive string `json:"motive"`
}

// Diff es la respuesta de `diff`.
type Diff struct {
	Added       int        `json:"added"`
	Removed     int        `json:"removed"`
	CapBytes    int        `json:"cap_bytes"`
	Files       []FileDiff `json:"files"`
	Hidden      int        `json:"hidden"`
	Label       DiffLabel  `json:"label"`
	Matching    int        `json:"matching"`
	Shown       int        `json:"shown"`
	StatOnly    bool       `json:"stat_only"`
	RenameLimit bool       `json:"rename_limited"`
	Next        *int       `json:"next"`
	From        int        `json:"from"`
	FilesTotal  *int       `json:"files_total"` // solo al pedir `limit` (StatHead) a un jig que lo entiende
}

// CatInfo describe un archivo (o enlace) del tronco; `Blob` es la ruta local de su contenido.
type CatInfo struct {
	Tx         uint64 `json:"tx"`
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Executable bool   `json:"executable"`
	Mode       string `json:"mode"`
	Size       int64  `json:"size"`
	Hash       string `json:"hash"`
	Blob       string `json:"blob"`
	Target     string `json:"target,omitempty"`
}

// Folder es una carpeta de trabajo del enjambre.
type Folder struct {
	Agent       *string  `json:"agent"`
	BaseTx      uint64   `json:"base_tx"`
	BusySinceMs int64    `json:"busy_since_ms"`
	DraftTotal  int      `json:"draft_total"`
	Folder      string   `json:"folder"`
	LastPhotoMs int64    `json:"last_photo_ms"`
	Model       *string  `json:"model"`
	Paths       []string `json:"paths"`
	Photos      int      `json:"photos"`
	Slot        int      `json:"slot"`
	State       string   `json:"state"`
	Task        *string  `json:"task"`
	// P14: la carpeta de un subagente trae la de su padre y lo que se le encargó dentro de la tarea; su `agent` es el
	// `agent_path` (`sesión/subagente`). `folders` no trae `agent_parent` ni `session` (ver PETICIONES-A-JIG.md, S1).
	ParentFolder *string `json:"parent_folder"`
	AgentParent  *string `json:"agent_parent"`
	Subtask      *string `json:"subtask"`
	// P13 (ver Record.Responsible).
	Responsible *Responsibility `json:"responsible"`
	Presence
}

// VerifiedID es el responsable que jig comprobó con un token; vacío si no hay o solo está declarado.
func (r *Responsibility) VerifiedID() string {
	if r == nil || !r.Verified {
		return ""
	}
	return r.ID
}

// Responsibility es el responsable de un agente según jig. ID es opaco para jig: jighub pone «user:<uuid>» u «org:<uuid>».
type Responsibility struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Display  string `json:"display"`
	Verified bool   `json:"verified"`
}

// Trunk es el estado del tronco que acompaña a `folders`.
type Trunk struct {
	Tip        uint64          `json:"tip"`
	Green      *uint64         `json:"green"`
	GreenFull  *uint64         `json:"green_full"`
	GreenScope *string         `json:"green_scope"`
	Incident   json.RawMessage `json:"incident"`
	Unfull     int             `json:"unfull"`
	Unverified int             `json:"unverified"`
	Verifying  bool            `json:"verifying"`
}

// UnmarshalJSON admite que `folders` dé en `trunk` solo el nombre del tronco: pasa en un proyecto sin verificación, y entonces
// no hay estado de pruebas que leer.
func (t *Trunk) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		*t = Trunk{}
		return nil
	}
	type plain Trunk
	return json.Unmarshal(b, (*plain)(t))
}

// Folders es la respuesta de `folders`.
type Folders struct {
	Project string   `json:"project"`
	Folders []Folder `json:"folders"`
	Tip     uint64   `json:"tip"`
	Trunk   Trunk    `json:"trunk"`
}

// Busy cuenta las carpetas ocupadas (agentes trabajando); las que perdieron la señal no cuentan.
func (f Folders) Busy() int {
	n := 0
	for _, x := range f.Folders {
		if x.State == "busy" && !x.Expired {
			n++
		}
	}
	return n
}

// GreenMark es un @verde con su alcance.
type GreenMark struct {
	Tx     uint64 `json:"tx"`
	Scope  string `json:"scope"`
	TimeMs int64  `json:"time_ms"`
}

// Revert es una reversión automática del verificador.
type Revert struct {
	IncidentID *int64   `json:"incident_id"` // el incidente que la pidió; nil si revirtió sin abrir ninguno
	Agent      string   `json:"agent"`
	Folder     string   `json:"folder"`
	Kind       string   `json:"kind"`
	Motive     string   `json:"motive"`
	Recover    string   `json:"recover"`
	Report     string   `json:"report"`
	RevertTx   uint64   `json:"revert_tx"`
	Summary    string   `json:"summary"`
	Tests      []string `json:"tests"`
	TimeMs     int64    `json:"time_ms"`
	Tx         uint64   `json:"tx"`
}

// VerifyStatus es la respuesta de `verify_status`.
type VerifyStatus struct {
	Enabled    bool            `json:"enabled"`
	Mode       string          `json:"mode"`
	Green      *GreenMark      `json:"green"`
	GreenFull  *GreenMark      `json:"green_full"`
	Incident   json.RawMessage `json:"incident"`
	Running    json.RawMessage `json:"running"`
	Held       []Held          `json:"held"`
	Reverts    []Revert        `json:"reverts"`
	Tip        uint64          `json:"tip"`
	Unfull     int             `json:"unfull"`
	Unverified int             `json:"unverified"`
	// CanRun: algo puede probar este proyecto ahora (el servidor o una máquina conectada). nil si jigd no lo dice.
	CanRun   *bool     `json:"can_run"`
	Untested *Untested `json:"untested"`
	Blocked  *Blocked  `json:"blocked"`
}

// Held es un cambio del que el verificador sospecha sin que un segundo ejecutor lo confirme: no lo revierte y decide una
// persona. No abre incidente. Said es lo que dijo jig; StillRed, que ningún verde llega todavía al cambio.
type Held struct {
	Tx    uint64   `json:"tx"`
	Agent string   `json:"agent"`
	Tests []string `json:"tests"`
	Said  []string `json:"said"`
	// SaidCode es el motivo de cada línea de Said (Says); null en las que son solo para leer.
	SaidCode []*string `json:"said_code,omitempty"`
	StillRed bool      `json:"still_red"`
	Green    *uint64   `json:"green"`
	TimeMs   int64     `json:"time_ms"`
	// Solo si se revirtió y un cambio posterior volvió a traer parte: quién lo revirtió, quién lo trajo y qué rutas (hasta 5).
	RevertedBy uint64   `json:"reverted_by,omitempty"`
	BackBy     uint64   `json:"back_by,omitempty"`
	BackPaths  []string `json:"back_paths,omitempty"`
}

// HasIncident dice si hay un incidente abierto.
func (v VerifyStatus) HasIncident() bool { return len(v.Incident) > 0 && string(v.Incident) != "null" }
