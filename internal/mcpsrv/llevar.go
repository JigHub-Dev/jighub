package mcpsrv

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// graft_change: llevar un @N de principal al tronco de una versión. Sin trunk es GET …/changes/{tx}/graft; con trunk, el POST de la
// misma ruta, con sus permisos. Nombres de tronco, propósitos y motivos de choque son texto ajeno.

type graftInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N de principal"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de destino; sin él, la lista de troncos a los que puede ir"`
	Motive  string `json:"motive,omitempty" jsonschema:"por qué se lleva, en una línea; obligatorio sin dry_run y queda en la historia para siempre"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"true: dice si entraría o dónde choca, sin escribir"`
	Again   bool   `json:"again,omitempty" jsonschema:"true: repetir lo que entró en ese tronco y allí se deshizo"`
	textInput
	idemInput
}

type graftVersion struct {
	Tag   string `json:"tag"`
	Draft bool   `json:"draft"`
}

// bornOn nombra el tronco del que nació otro; vacío es principal.
func bornOn(t *text, trunk string) string {
	if trunk == "" {
		return "principal"
	}
	return t.path(trunk)
}

func versionNames(t *text, in []graftVersion) string {
	names := make([]string, 0, len(in))
	for _, v := range in {
		name := t.path(v.Tag)
		if v.Draft {
			name += " (en preparación)"
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

func (s *session) graftChange(ctx context.Context, in graftInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("«change» es el N del cambio @N")
	}
	n := "@" + strconv.FormatUint(in.Change, 10)
	route := base + "/changes/" + strconv.FormatUint(in.Change, 10) + "/graft"
	trunk := strings.TrimSpace(in.Trunk)
	if trunk == "" {
		return s.graftTargets(ctx, route, n, in)
	}
	if !in.DryRun && strings.TrimSpace(in.Motive) == "" {
		return "", errors.New("falta motive: por qué se lleva, en una línea. Para mirar sin escribir usa dry_run")
	}
	var d struct {
		Tx              uint64 `json:"tx"`
		Already         bool   `json:"already"`
		PendingApproval bool   `json:"pending_approval"`
		Approval        string `json:"approval"`
		BornFrom        uint64 `json:"born_from"`
		BornTrunk       string `json:"born_trunk"`
		CameFrom        bool   `json:"came_from"`
		Undone          bool   `json:"undone"`
		Nothing         bool   `json:"nothing_to_graft"`
		Clean           bool   `json:"clean"`
		Conflicts       []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
		} `json:"conflicts"`
		Zones   []string `json:"zones"`
		Blocked string   `json:"blocked"`
		Next    string   `json:"next"`
	}
	body := map[string]any{"trunk": trunk, "motive": in.Motive, "dry_run": in.DryRun}
	if in.Again {
		body["again"] = true
	}
	if err := s.post(ctx, route, body, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	name := t.path(trunk)
	k := name + "@" + strconv.FormatUint(d.Tx, 10)
	switch {
	case d.Undone:
		t.line("%s entró en %s como %s y allí se deshizo. Para repetirlo, la misma llamada con again=true, solo si te lo pidieron.", n, name, k)
	case d.CameFrom:
		t.line("%s llegó a principal desde %s. No hay nada que llevar.", n, name)
	case d.BornFrom > 0:
		t.line("%s nació de %s@%d, que ya incluye %s. No hay nada que llevar.", name, bornOn(t, d.BornTrunk), d.BornFrom, n)
	case d.PendingApproval:
		t.line("%s espera la aprobación %s en %s por una zona protegida y aún no entró. La decide en la web de jighub (Aprobaciones) una persona con permiso que no haya puesto nada en el cambio; un agente no puede aprobarla.", n, t.inline(d.Approval, 20), name)
	case d.Already:
		t.line("%s ya está en %s como %s. No se aplicó otra vez.", n, name, k)
	case d.Nothing:
		t.line("%s ya tiene lo que hace %s. No hay nada que llevar.", name, n)
	case in.DryRun && !d.Clean:
		t.line("%s choca con %s. No se escribió nada. Archivos:", n, name)
		t.open()
		for _, c := range d.Conflicts {
			t.line("%s: %s", t.path(c.Path), t.inline(c.Why, 200))
		}
		t.close()
		t.line("Para resolverlo desde una máquina:\n%s", d.Next)
	case in.DryRun:
		t.line("%s entra en %s sin chocar. No se escribió nada.", n, name)
		if len(d.Zones) > 0 {
			t.line("Toca una zona protegida (%s): quedaría esperando aprobación.", t.inline(strings.Join(d.Zones, ", "), 200))
		}
		if d.Blocked != "" {
			t.line("Ahora no se puede: %s", t.inline(d.Blocked, 300))
		}
	default:
		t.line("%s entró en %s como %s.", n, name, k)
	}
	return t.finish(), nil
}

func (s *session) graftTargets(ctx context.Context, route, n string, in graftInput) (string, error) {
	var d struct {
		RevertedBy uint64 `json:"reverted_by"`
		Targets    []struct {
			Trunk     string         `json:"trunk"`
			Purpose   string         `json:"purpose"`
			Versions  []graftVersion `json:"versions"`
			As        uint64         `json:"as"`
			BornFrom  uint64         `json:"born_from"`
			BornTrunk string         `json:"born_trunk"`
			CameFrom  bool           `json:"came_from"`
			Undone    bool           `json:"undone"`
		} `json:"targets"`
		Without []graftVersion `json:"versions_without_trunk"`
	}
	if err := s.get(ctx, route, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.RevertedBy > 0 {
		t.line("Aviso: %s se deshizo en principal con @%d. Lo que se lleva es el cambio, no su reversión.", n, d.RevertedBy)
	}
	switch {
	case len(d.Targets) == 0:
		t.line("No hay un tronco de versión abierto al que llevar %s.", n)
	default:
		t.line("Troncos a los que puede ir %s:", n)
		t.open()
		for _, g := range d.Targets {
			line := t.path(g.Trunk)
			if v := versionNames(t, g.Versions); v != "" {
				line += " [" + v + "]"
			}
			switch {
			case g.Undone:
				line += ": entró como @" + strconv.FormatUint(g.As, 10) + " y allí se deshizo"
			case g.As > 0:
				line += ": ya está, como @" + strconv.FormatUint(g.As, 10)
			case g.CameFrom:
				line += ": el cambio salió de aquí"
			case g.BornFrom > 0:
				line += ": ya lo trae desde que nació de " + bornOn(t, g.BornTrunk) + "@" + strconv.FormatUint(g.BornFrom, 10)
			}
			if g.Purpose != "" {
				line += ". " + t.inline(g.Purpose, 200)
			}
			t.line("%s", line)
		}
		t.close()
	}
	if len(d.Without) > 0 {
		t.line("Versiones sin este cambio y sin tronco abierto: %s.", versionNames(t, d.Without))
	}
	return t.finish(), nil
}
