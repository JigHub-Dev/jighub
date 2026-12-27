package jigd

// Entrar cambios sin carpeta de trabajo (P16, §4.2 del contrato de jig): `land` lleva los archivos en la petición y jig los une en
// tres vías con lo que entró desde `base`; `graft` une en el servidor entre troncos que ya tiene. Los dos son todo o nada: si
// chocan, no se guarda nada.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

func init() {
	for _, op := range []string{"land", "graft", "blob_missing", "blob_put"} {
		writeOps[op] = true
	}
}

// LandFile es un archivo de un `land`: su contenido entero, o su borrado.
type LandFile struct {
	Path    string
	Content []byte
	// Source es el contenido en un archivo del disco (una subida): se lee por partes. Con él, Content va vacío.
	Source *Spooled
	Exec   bool
	// KeepMode no manda `executable`: el archivo conserva el modo que tenía (uno nuevo entra sin él).
	KeepMode bool
	Delete   bool
}

// LandInput son los argumentos de un `land`.
type LandInput struct {
	Project string
	// Trunk es el tronco donde entra; "" es principal.
	Trunk string
	// Base es el @N de ese tronco sobre el que se escribieron los archivos.
	Base  uint64
	Files []LandFile
	// Task es la tarea que queda en la ficha.
	Motive, Task, Agent, Notes, Human string
	// Author es el autor real de un cambio que escribió otra persona (P3.1). Pide el permiso `act_as`: sin él, `Forbidden`.
	Author string
	Links  []LandLink
	// IfUnchangedSince rechaza en vez de unir si alguna de las rutas cambió después de ese @N; 0 no lo pide.
	IfUnchangedSince uint64
	// AllowMassDelete salta el freno de borrado masivo: solo cuando la persona lo confirmó.
	AllowMassDelete bool
	// ClobberGuard pide a jig (v304) frenar un cambio que quita casi todo lo de un archivo: se pone donde la persona puede
	// confirmarlo. Sin él, o en un jig anterior, entra como siempre.
	ClobberGuard bool
	// Replace son las rutas donde se confirmó reemplazar casi todo lo que había (ver ClobberOf).
	Replace []string
	// Gate, si no es nil, se consulta antes de cada trozo de `blob_put`: un error corta el envío sin entrar nada.
	Gate func() error
}

// LandLink es un enlace del cambio (`follows`, `fixes`, `relates`) hacia otro @N.
type LandLink struct {
	Kind string `json:"kind"`
	To   uint64 `json:"to"`
}

// Landed es lo que devuelve `land`.
type Landed struct {
	Landed        bool   `json:"landed"`
	Tx            uint64 `json:"tx"`
	Parent        uint64 `json:"parent"`
	NothingToLand bool   `json:"nothing_to_land"`
	// AlreadyInTrunk dice que lo enviado ya estaba en el tronco (en Tx); Land lo cuenta también como NothingToLand.
	AlreadyInTrunk bool            `json:"already_in_trunk"`
	Pending        json.RawMessage `json:"pending"`
	// Approval es el id de la aprobación (`A3`) que retiene el cambio cuando Pending: con él se sabe cuándo entra.
	Approval string          `json:"approval"`
	Warnings json.RawMessage `json:"warnings"`
	// CheckSkipped dice por qué entró sin `check`: host_only, server_exec_off o no_check_declared. Vacío si se corrió o si
	// jig es anterior a @234 y no lo dice.
	CheckSkipped string `json:"check_skipped"`
}

// IsPending dice si una zona protegida retuvo el cambio para aprobación.
func (l Landed) IsPending() bool { return held(l.Pending) }

func held(pending json.RawMessage) bool {
	s := string(pending)
	return s != "" && s != "null" && s != "false"
}

// CapLandFilesBase es la capacidad que `ping` anuncia cuando `land` con `files` une contra `base`. Un jigd sin ella ignora `base`
// y escribe sobre la punta, así que pisaría lo que hubiera entrado mientras tanto.
const CapLandFilesBase = "land_files_base"

// requireCapability pregunta a jigd si entiende cap antes de mandarle algo que uno viejo haría mal sin avisar.
func (c *Client) requireCapability(ctx context.Context, op, cap, lack string) error {
	caps, err := c.capabilities(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(caps, cap) {
		return outdatedErr(op, lack)
	}
	return nil
}

// Land entra los archivos como un @N nuevo. Puede tardar: el servidor compila antes de contestar.
func (c *Client) Land(ctx context.Context, in LandInput) (Landed, error) {
	if strings.ContainsRune(in.Motive+in.Task+in.Notes, 0) {
		return Landed{}, &Error{Op: "land", Code: "InvalidArgument", Message: NulRefused}
	}
	caps, err := c.capabilities(ctx)
	if err != nil {
		return Landed{}, err
	}
	if !slices.Contains(caps, CapLandFilesBase) {
		return Landed{}, outdatedErr("land", "su «land» no une contra la base de la edición") // idioma: no (error del protocolo con jigd)
	}
	ctx = WithTrunk(ctx, in.Trunk)
	if c.Guard != nil {
		if err := c.Guard.CheckLand(ctx, in); err != nil {
			return Landed{}, err
		}
	}
	release, err := c.hold(ctx, in.Project)
	if err != nil {
		return Landed{}, err
	}
	defer release()
	files, big, err := wireFiles(in.Files, slices.Contains(caps, CapBlobPut))
	if err != nil {
		return Landed{}, err
	}
	if err := c.uploadBlobs(ctx, in.Project, big, in.Gate); err != nil {
		return Landed{}, err
	}
	args := map[string]any{"project": in.Project, "base": fmt.Sprintf("@%d", in.Base), "files": files, "motive": in.Motive, "task": in.Task, "agent": in.Agent}
	if in.Notes != "" {
		args["notes"] = in.Notes
	}
	if in.Human != "" {
		args["human"] = in.Human
	}
	if in.Author != "" {
		args["author"] = in.Author
	}
	if len(in.Links) > 0 {
		args["links"] = in.Links
	}
	if in.IfUnchangedSince > 0 {
		args["if_unchanged_since"] = fmt.Sprintf("@%d", in.IfUnchangedSince)
	}
	if in.AllowMassDelete {
		args["allow_mass_delete"] = true
	}
	if in.ClobberGuard {
		args["clobber_guard"] = true
	}
	if len(in.Replace) > 0 {
		args["replace"] = in.Replace
	}
	var out Landed
	err = c.Call(ctx, "land", args, &out)
	if unknownBlob(err) { // lo subido caducó antes de nombrarlo: se sube otra vez y se repite una sola vez
		if err := c.uploadBlobs(ctx, in.Project, big, in.Gate); err != nil {
			return Landed{}, err
		}
		err = c.Call(ctx, "land", args, &out)
	}
	out.NothingToLand = out.NothingToLand || out.AlreadyInTrunk
	return out, err
}

// Conflict es un archivo que choca. «Mine» es lo que se quería entrar (el origen, en un `graft`) y «theirs» lo que ya hay en el
// destino; un hash vacío dice que ese lado no tiene el archivo. Txs son los @N del destino que lo tocaron desde que se separaron.
type Conflict struct {
	Path       string   `json:"path"`
	BaseHash   string   `json:"base_hash"`
	MineHash   string   `json:"mine_hash"`
	TheirsHash string   `json:"theirs_hash"`
	Txs        []uint64 `json:"txs"`
	// Rule es la regla con la que jig quiso unir el archivo; «file», el archivo entero.
	Rule string `json:"rule"`
	// Note es lo que jig explica de este choque: en la primera línea qué pasó, y debajo la orden que lo cierra en una carpeta.
	Note string `json:"note"`
}

// Reason es qué pasó según jig, cuando las huellas no bastan para saberlo (un archivo que cada lado renombró a un sitio);
// vacío si no lo explica. Sin la orden de `jig resolve`: quien une desde aquí no tiene carpeta donde correrla.
func (c Conflict) Reason() string {
	if c.Rule != "file" {
		return ""
	}
	what, _, _ := strings.Cut(strings.TrimSpace(c.Note), "\n")
	return strings.TrimSpace(what)
}

// MergeConflict es el detalle de un `Conflict` de `land` o `graft`.
type MergeConflict struct {
	Tip uint64 `json:"tip"`
	// ClashesAt es el cambio del origen (`tronco@N`) en el que paró un `graft`.
	ClashesAt string     `json:"clashes_at"`
	Conflicts []Conflict `json:"conflicts"`
}

// ConflictOf lee el detalle de un choque; false si err no es un `Conflict` que diga en qué archivos.
func ConflictOf(err error) (MergeConflict, bool) {
	var e *Error
	var d MergeConflict
	if !errors.As(err, &e) || e.Code != "Conflict" || json.Unmarshal(e.Details, &d) != nil {
		return MergeConflict{}, false
	}
	return d, len(d.Conflicts) > 0
}

// GraftInput son los argumentos de `graft`: lleva `source` (`tronco@N` o `tronco@A..tronco@B`) al tronco Trunk.
type GraftInput struct {
	Project string
	// Trunk es el destino; "" es principal.
	Trunk  string
	Source string
	Motive string
	Agent  string
	Squash bool
	// Again repite un injerto que jig ya tiene anotado en el destino (`jig graft --again`).
	Again bool
	// Author es el autor real del cambio (autoría delegada, igual que en `land`): pide `act_as`.
	Author string
	// Notes son las notas largas de la ficha, como en `land`.
	Notes string
	// Task y Human quedan en la ficha como la tarea y la persona declarada. Por red, la persona la pone el token.
	Task, Human string
}

func (in GraftInput) args() map[string]any {
	args := map[string]any{"project": in.Project, "source": in.Source, "motive": in.Motive}
	if in.Agent != "" {
		args["agent"] = in.Agent
	}
	if in.Squash {
		args["squash"] = true
	}
	if in.Again {
		args["again"] = true
	}
	if in.Author != "" {
		args["author"] = in.Author
	}
	if in.Notes != "" {
		args["notes"] = in.Notes
	}
	if in.Task != "" {
		args["task"] = in.Task
	}
	if in.Human != "" {
		args["human"] = in.Human
	}
	return args
}

// Grafted es lo que devuelve `graft`: el @N del último paso que entró (uno solo con squash), o la retención.
type Grafted struct {
	Landed        bool            `json:"landed"`
	Tx            uint64          `json:"tx"`
	NothingToLand bool            `json:"nothing_to_land"`
	Pending       json.RawMessage `json:"pending"`
	Approval      string          `json:"approval"`
	CheckSkipped  string          `json:"check_skipped"` // como en Landed
}

// IsPending dice si una zona protegida retuvo el injerto para aprobación.
func (g Grafted) IsPending() bool { return held(g.Pending) }

// Graft une en el servidor, todo o nada. Un choque es `Conflict` (ver ConflictOf).
func (c *Client) Graft(ctx context.Context, in GraftInput) (Grafted, error) {
	var out Grafted
	if c.Guard != nil {
		if err := c.Guard.CheckGraft(ctx, in); err != nil {
			return out, err
		}
	}
	ctx = WithTrunk(ctx, in.Trunk)
	release, err := c.hold(ctx, in.Project)
	if err != nil {
		return out, err
	}
	defer release()
	err = c.Call(ctx, "graft", in.args(), &out)
	return out, err
}

// hold es Hold para el tronco de ctx: lo que va a otro tronco todavía no entró en el proyecto.
func (c *Client) hold(ctx context.Context, project string) (func(), error) {
	if c.Hold == nil || TrunkOf(ctx) != "" {
		return func() {}, nil
	}
	return c.Hold(ctx, project)
}

// Rehearsal es lo que devuelve `graft` con `dry_run`: si entraría limpio y, si no, en qué archivos choca.
type Rehearsal struct {
	DryRun bool `json:"dry_run"`
	Clean  bool `json:"clean"`
	// NothingToLand dice que el destino ya tiene lo que se quería entrar.
	NothingToLand bool `json:"nothing_to_land"`
	// Zones son las zonas protegidas que retendrían el cambio.
	Zones []string `json:"zones"`
	MergeConflict
}

// GraftRehearsal pregunta qué haría `graft` sin escribir nada.
func (c *Client) GraftRehearsal(ctx context.Context, in GraftInput) (Rehearsal, error) {
	args := in.args()
	args["dry_run"] = true
	var out Rehearsal
	if err := c.Call(WithTrunk(ctx, in.Trunk), "graft", args, &out); err != nil {
		return out, err
	}
	if !out.DryRun {
		return out, errors.New("jigd no contestó como a un ensayo de injerto") // idioma: no (error del protocolo con jigd)
	}
	return out, nil
}
