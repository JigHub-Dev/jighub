package mcpsrv

// undo_request: deshacer un pedido entero. Es POST …/undos y sus subrutas, con sus permisos; aquí se pide siempre el ensayo antes.

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/enclaro"
)

type undoRequestInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Issue   int    `json:"issue,omitempty" jsonschema:"número del pedido: él y sus sub-issues (issue o task, uno)"`
	Task    string `json:"task,omitempty" jsonschema:"tarea de jig cuyos cambios se deshacen"`
	Action  string `json:"action,omitempty" jsonschema:"vacío: ver o deshacer; status: cómo va; continue: seguir uno a medias; redo: rehacer lo deshecho"`
	ID      string `json:"id,omitempty" jsonschema:"el id del deshacer, para status, continue y redo"`
	Omit    string `json:"omit,omitempty" jsonschema:"cambios del pedido que se dejan como están: «@12 @15»"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"false (por defecto): solo dice qué pasaría; true: deshace"`
	Reason  string `json:"reason,omitempty" jsonschema:"con confirm: por qué, en una línea; queda para siempre en la historia"`
	Seen    string `json:"seen,omitempty" jsonschema:"con confirm: el «seen» que dio la vista previa"`
	// AllowMassDelete: ver move_files.
	AllowMassDelete bool `json:"allow_mass_delete,omitempty" jsonschema:"con confirm: confirma un borrado que jig frenó por grande (mass_delete)"`
	textInput
	idemInput
}

type undoRequestAnswer struct {
	ID     string `json:"id"`
	Source struct {
		Kind string `json:"kind"`
		Ref  string `json:"ref"`
	} `json:"source"`
	State  string `json:"state"`
	Total  int    `json:"total"`
	Undone int    `json:"undone"`
	Left   int    `json:"left"`
	Files  int    `json:"files"`
	Retry  bool   `json:"retry"`
	// Changes son como los de revert_changes.
	Changes []revertChangesStep `json:"changes"`
	Why     map[string]string   `json:"why"`
	Steps   []struct {
		Tx    uint64 `json:"tx"`
		State string `json:"state"`
		NewTx uint64 `json:"new_tx"`
	} `json:"steps"`
	Others []struct {
		Tx     uint64   `json:"tx"`
		Agent  string   `json:"agent"`
		Motive string   `json:"motive"`
		Paths  []string `json:"paths"`
	} `json:"others"`
	Outside []struct {
		Project string   `json:"project"`
		Txs     []uint64 `json:"txs"`
	} `json:"outside"`
	Omitted   []uint64 `json:"omitted"`
	Shared    []uint64 `json:"shared"`
	Meanwhile []uint64 `json:"meanwhile"`
	Blocker   string   `json:"blocker"`
	Seen      string   `json:"seen"`
	Stopped   *struct {
		Tx  uint64 `json:"tx"`
		Why string `json:"why"`
	} `json:"stopped"`
}

// undoTxs escribe los @N como los lee «omit».
func undoTxs(txs []uint64) string {
	out := make([]string, len(txs))
	for i, tx := range txs {
		out[i] = "@" + strconv.FormatUint(tx, 10)
	}
	return strings.Join(out, " ")
}

// undoListMax es cuántos cambios se detallan: un pedido de cientos no cabe en la respuesta.
const undoListMax = 40

var undoStateNames = map[string]string{
	"preview": "vista previa", "running": "en marcha", "waiting": "PARADO: espera una aprobación", "stopped": "PARADO a medias",
	"done": "hecho entero", "redone": "rehecho",
}

var undoWhyNames = map[string]string{"fixes": "lo arregla", "task": "su tarea de jig lo nombra", "redo": "deshecho", "auto": "de la misma conversación"}

func (s *session) undoRequest(ctx context.Context, in undoRequestInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/undos"
	if in.Confirm && (strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.Seen) == "") {
		return "", errors.New("con confirm van «reason» y «seen»: pide primero la vista previa (sin confirm) y léela")
	}
	body := map[string]any{"dry_run": !in.Confirm}
	if in.Confirm {
		body["motive"], body["seen"] = in.Reason, strings.TrimSpace(in.Seen)
		if in.AllowMassDelete {
			body["allow_mass_delete"] = true
		}
	}
	needID := func() (string, error) {
		if id := strings.TrimSpace(in.ID); id != "" {
			return base + "/" + url.PathEscape(id), nil
		}
		return "", errors.New("con action va «id»: el que dio la vista previa o el deshacer")
	}
	var d undoRequestAnswer
	switch in.Action {
	case "":
		body["issue"], body["task"] = in.Issue, in.Task
		for _, f := range strings.FieldsFunc(in.Omit, func(r rune) bool { return r == ' ' || r == ',' }) {
			n, err := strconv.ParseUint(strings.TrimPrefix(f, "@"), 10, 64)
			if err != nil {
				return "", errors.New("«omit» son @N separados por espacios, sin rangos")
			}
			omit, _ := body["omit"].([]uint64)
			body["omit"] = append(omit, n)
		}
		err = s.post(ctx, base, body, &d)
	case "status", "continue", "redo":
		one, idErr := needID()
		if idErr != nil {
			return "", idErr
		}
		switch in.Action {
		case "status":
			err = s.get(ctx, one, &d)
		case "continue":
			err = s.post(ctx, one+"/continue", map[string]any{}, &d)
		default:
			err = s.post(ctx, one+"/redo", body, &d)
		}
	default:
		return "", errors.New("«action» es status, continue o redo, o vacío")
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	preview := d.State == "preview"
	t.line("%s. Cambios: %d, deshechos: %d, por deshacer: %d%s.", undoStateNames[d.State], d.Total, d.Undone, d.Left, map[bool]string{true: ", archivos: " + strconv.Itoa(d.Files)}[d.Files > 0])
	if d.ID != "" {
		t.line("id: %s", d.ID)
	}
	if d.Stopped != nil {
		en := ""
		if d.Stopped.Tx != 0 {
			en = " en @" + strconv.FormatUint(d.Stopped.Tx, 10)
		}
		t.line("Se paró%s: %s", en, t.path(d.Stopped.Why))
	}
	if len(d.Omitted) > 0 {
		t.line("Se dejan como están (omit): %s", undoTxs(d.Omitted))
	}
	t.open()
	shown, braked := 0, 0
	var stuck []uint64 // los que no dejan confirmar
	for _, c := range d.Changes {
		braked += c.MassDeleteFiles
		bad := len(c.Conflicts) > 0 || c.State == "failed" || c.State == "refused"
		if c.State == "refused" || c.State == "revert" && len(c.Conflicts) > 0 {
			stuck = append(stuck, c.Tx)
		}
		if shown >= undoListMax && !bad {
			continue
		}
		shown++
		state := revertStateNames[c.State]
		if c.State == "revert" && len(c.Conflicts) > 0 {
			state = "CHOCA"
		}
		t.line("@%d [%s] (%s) %s", c.Tx, state, undoWhyNames[d.Why[strconv.FormatUint(c.Tx, 10)]], clip(t.path(c.Motive), changeLine))
		for _, x := range c.Conflicts {
			t.line("  choca en %s: %s", t.path(x.Path), x.Why)
		}
		if c.Reason != "" {
			t.line("  %s", t.path(c.Reason))
		}
	}
	if rest := len(d.Changes) - shown; rest > 0 {
		t.line("… y %d cambios más.", rest)
	}
	if len(d.Changes) == 0 {
		for i, c := range d.Steps {
			if i == undoListMax {
				t.line("… y %d más.", len(d.Steps)-i)
				break
			}
			t.line("@%d [%s] %s", c.Tx, enclaro.M(c.State), map[bool]string{true: "revertido con @" + strconv.FormatUint(c.NewTx, 10)}[c.NewTx > 0])
		}
	}
	if len(d.Others) > 0 {
		t.line("Cambios posteriores de otros en los mismos archivos (se conservan): %d", len(d.Others))
		for i, l := range d.Others {
			if i == undoListMax {
				t.line("  … y %d más.", len(d.Others)-i)
				break
			}
			t.line("  @%d de %s: %s (%s)", l.Tx, t.inline(l.Agent, 80), clip(t.path(l.Motive), changeLine), clip(t.path(strings.Join(l.Paths, ", ")), 200))
		}
	}
	if len(d.Shared) > 0 {
		t.line("Además arreglan issues de fuera del pedido (deshacerlos les alcanza): %d cambios, el primero @%d.", len(d.Shared), d.Shared[0])
	}
	for _, o := range d.Outside {
		t.line("En %s entraron %d cambios del pedido: aquí NO se deshacen.", t.inline(o.Project, 80), len(o.Txs))
	}
	if len(d.Meanwhile) > 0 {
		t.line("Entraron mientras tanto y se conservaron: %d cambios.", len(d.Meanwhile))
	}
	t.close()
	if preview && d.ID != "" {
		t.line("Hay un deshacer a medias: action=\"continue\" e id=%q sigue con lo confirmado; confirmar esta vista lo retoma.", d.ID)
	}
	switch {
	case preview && d.Blocker != "":
		t.line("No se puede confirmar: %s", t.path(d.Blocker))
		// Dejar fuera lo que choca solo sirve si queda algo más que deshacer, y rehacer no deja nada fuera.
		if len(stuck) > 0 && d.Left > len(stuck) && d.Source.Kind != "redo" {
			t.line("Para verlo sin eso: repite con omit=%q.", undoTxs(append(slices.Clone(d.Omitted), stuck...)))
		}
	case preview && braked > 0:
		t.line("Borra %d archivos y jig lo frena por grande. Si es a propósito: repite con confirm=true, reason, seen=%q y allow_mass_delete=true.", braked, d.Seen)
	case preview:
		verb := "deshacer"
		if d.Source.Kind == "redo" {
			verb = "rehacer"
		}
		t.line("Para %s: repite con confirm=true, reason y seen=%q.", verb, d.Seen)
	case d.Retry:
		t.line("Solo faltó tiempo: sigue con action=\"continue\" e id=%q.", d.ID)
	case d.State == "done" && d.Source.Kind != "redo":
		t.line("Para rehacer lo quitado: action=\"redo\" e id=%q (sin confirm primero).", d.ID)
	case d.State == "stopped" || d.State == "waiting":
		t.line("No está hecho. Sigue con action=\"continue\" e id=%q; si dice preview_changed, pide otra vista previa.", d.ID)
	}
	return t.finish(), nil
}
