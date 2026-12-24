package mcpsrv

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// revert_changes: revertir varios @N de principal o de un tronco de versión. Es POST …/reverts, con sus permisos, zonas y topes; aquí se pide siempre el
// ensayo antes (confirmar exige su «seen») y se pasa a texto. Motivos, rutas y agentes son texto ajeno.

type revertChangesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Changes string `json:"changes" jsonschema:"los @N y rangos a revertir: «@12 @15 @20..@23», hasta 20"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"false (por defecto): solo dice qué pasaría; true: revierte"`
	Reason  string `json:"reason,omitempty" jsonschema:"con confirm: por qué se revierten, en una línea; queda para siempre en la historia"`
	Seen    string `json:"seen,omitempty" jsonschema:"con confirm: el «seen» que dio la vista previa"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de versión de esos @N; sin él, principal"`
	// AllowMassDelete: ver move_files.
	AllowMassDelete bool `json:"allow_mass_delete,omitempty" jsonschema:"con confirm: confirma un borrado que jig frenó por grande (mass_delete)"`
	textInput
	idemInput
}

type revertChangesStep struct {
	Tx       uint64 `json:"tx"`
	State    string `json:"state"`
	Motive   string `json:"motive"`
	NewTx    uint64 `json:"new_tx"`
	Approval string `json:"approval"`
	Files    []struct {
		Path string `json:"path"`
	} `json:"files"`
	Later []struct {
		Tx     uint64   `json:"tx"`
		Motive string   `json:"motive"`
		Paths  []string `json:"paths"`
	} `json:"later"`
	Shared    []uint64 `json:"shared"`
	Conflicts []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	} `json:"conflicts"`
	Unknown  []string `json:"unknown"`
	Zones    []string `json:"zones"`
	Next     string   `json:"next"`
	WaitsFor uint64   `json:"waits_for"`
	By       uint64   `json:"by"`
	Reason   string   `json:"reason"`
	// MassDeleteFiles: ver revertStep en la API.
	MassDeleteFiles int `json:"mass_delete_files"`
}

var revertStateNames = map[string]string{
	"revert": "se revertiría", "already": "ya estaba revertido", "cancels": "se anula con otro del lote", "pending": "esperando aprobación",
	"refused": "no se puede revertir", "reverted": "revertido", "failed": "NO entró", "waiting": "sin intentar: depende de uno por aprobar",
	"not_tried": "sin intentar",
}

func (s *session) revertChanges(ctx context.Context, in revertChangesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Confirm && (strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.Seen) == "") {
		return "", errors.New("con confirm van «reason» y «seen»: pide primero la vista previa (sin confirm) y léela")
	}
	body := map[string]any{"changes": in.Changes, "dry_run": !in.Confirm}
	if in.Confirm {
		body["motive"], body["seen"] = in.Reason, strings.TrimSpace(in.Seen)
		if in.AllowMassDelete {
			body["allow_mass_delete"] = true
		}
	}
	if trunk := strings.TrimSpace(in.Trunk); trunk != "" {
		body["trunk"] = trunk
	}
	var d struct {
		Changes     []revertChangesStep `json:"changes"`
		Blocker     string              `json:"blocker"`
		Seen        string              `json:"seen"`
		Reverted    int                 `json:"reverted"`
		Pending     int                 `json:"pending"`
		NotReverted int                 `json:"not_reverted"`
	}
	if err := s.post(ctx, base+"/reverts", body, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Confirm {
		t.line("Revertidos: %d. Esperando aprobación: %d. Sin revertir: %d.", d.Reverted, d.Pending, d.NotReverted)
	} else {
		t.line("Vista previa, no se escribió nada. Se revierten uno a uno, del más nuevo al más viejo.")
	}
	t.open()
	braked := 0
	for _, c := range d.Changes {
		state := revertStateNames[c.State]
		switch {
		case c.State == "revert" && len(c.Conflicts) > 0:
			state = "CHOCA"
		case c.State == "revert" && c.WaitsFor != 0:
			state = "esperaría a @" + strconv.FormatUint(c.WaitsFor, 10)
		}
		t.line("@%d [%s] %s", c.Tx, state, clip(t.path(c.Motive), changeLine))
		if c.NewTx != 0 {
			t.line("  entró como @%d", c.NewTx)
		}
		if c.By != 0 {
			t.line("  por o junto a @%d", c.By)
		}
		if c.Approval != "" {
			t.line("  aprobación %s", t.path(c.Approval))
		}
		if c.Reason != "" {
			t.line("  %s", t.path(c.Reason))
		}
		if c.MassDeleteFiles > 0 {
			braked += c.MassDeleteFiles
			t.line("  borra %d archivos y jig lo frena por grande", c.MassDeleteFiles)
		}
		if len(c.Files) > 0 {
			paths := make([]string, len(c.Files))
			for i, f := range c.Files {
				paths[i] = f.Path
			}
			t.line("  archivos: %s", clip(t.path(strings.Join(paths, ", ")), 600))
		}
		for _, x := range c.Conflicts {
			t.line("  choca en %s: %s", t.path(x.Path), x.Why)
		}
		if len(c.Unknown) > 0 {
			t.line("  no se sabe si chocará (hasta revertir los de encima): %s", t.path(strings.Join(c.Unknown, ", ")))
		}
		if len(c.Zones) > 0 {
			t.line("  zona protegida: %s", t.path(strings.Join(c.Zones, ", ")))
		}
		if c.Next != "" {
			t.line("  %s", t.inline(c.Next, 800))
		}
		if c.State == "revert" {
			for _, l := range c.Later {
				t.line("  posterior sin elegir: @%d %s (%s)", l.Tx, clip(t.path(l.Motive), changeLine), clip(t.path(strings.Join(l.Paths, ", ")), 300))
			}
		}
	}
	t.close()
	switch {
	case in.Confirm && d.NotReverted > 0:
		t.line("Repetir con los mismos changes no revierte dos veces: pide otra vista previa y confirma lo que quede.")
	case in.Confirm:
	case d.Blocker != "":
		t.line("No se puede confirmar: %s", t.path(d.Blocker))
	case braked > 0:
		t.line("Borra %d archivos y jig lo frena por grande. Si es a propósito: repite con confirm=true, reason, seen=%q y allow_mass_delete=true.", braked, d.Seen)
	default:
		t.line("Para revertir: repite con confirm=true, reason y seen=%q.", d.Seen)
	}
	if in.Confirm && d.NotReverted > 0 && d.Reverted+d.Pending == 0 {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}
