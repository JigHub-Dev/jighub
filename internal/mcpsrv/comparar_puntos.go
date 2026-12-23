package mcpsrv

// Qué cambió entre dos puntos del tronco de un proyecto: GET …/compare.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type compareChangesInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	From    any    `json:"from" jsonschema:"@N o marcador (verde, v1.0), que no se incluye"`
	To      any    `json:"to" jsonschema:"@N o marcador (verde, v1.0), posterior a from si los dos son del mismo tronco"`
	Path    string `json:"path,omitempty" jsonschema:"un archivo o carpeta, para ver su diff; sin él, la lista de archivos con sus líneas"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de una versión; sin él, principal"`
	// DiffFrom sigue un diff que no cupo (diff_trozos.go).
	DiffFrom int `json:"diff_from,omitempty" jsonschema:"con path: para seguir un diff cortado, la línea que dio la respuesta anterior"`
	// FromTrunk y ToTrunk comparan entre troncos: dos versiones cortadas cada una en el suyo.
	FromTrunk string `json:"from_trunk,omitempty" jsonschema:"tronco de from, si es distinto del de to (principal o el de una versión)"`
	ToTrunk   string `json:"to_trunk,omitempty" jsonschema:"tronco de to, si es distinto del de from"`
	Summary   bool   `json:"summary,omitempty" jsonschema:"por archivo, definiciones añadidas, quitadas y cambiadas y señales de riesgo (sin path; vale entre troncos)"`
	trimInput
	restInput // corte.go
}

func registerCompareChanges(srv *mcp.Server, s *session) {
	add(srv, "compare_changes", "Qué cambió entre dos @N", "Archivos que cambiaron en el tronco entre @from y @to; con path, el diff. Para ponerte al día desde tu base o, con from_trunk y to_trunk, comparar dos troncos.", true, s.compareChanges)
}

func (s *session) compareChanges(ctx context.Context, in compareChangesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	side := func(own string) string { return cmp.Or(own, in.Trunk, "principal") }
	fromTrunk, toTrunk := side(in.FromTrunk), side(in.ToTrunk)
	from, err := refArg(in.From)
	if err != nil {
		return "", err
	}
	to, err := refArg(in.To)
	if err != nil {
		return "", err
	}
	// El orden solo se mira entre dos números; de un marcador lo sabe el servidor.
	a, errA := strconv.ParseUint(from, 10, 64)
	b, errB := strconv.ParseUint(to, 10, 64)
	if from == "" || to == "" || (fromTrunk == toTrunk && errA == nil && errB == nil && a >= b) {
		return "", errors.New("«from» y «to» son números de cambio o marcadores, con from anterior a to en el mismo tronco")
	}
	if in.Summary { // resumen_revision.go
		if in.Path != "" || in.DiffFrom > 0 || in.IgnoreSpace || in.Context != nil {
			return "", errors.New("summary va sin path, diff_from, ignore_space ni context")
		}
		q, what := url.Values{"from": {from}, "to": {to}}, "@"+from+"..@"+to
		switch {
		case fromTrunk != toTrunk:
			q.Set("from_trunk", fromTrunk)
			q.Set("to_trunk", toTrunk)
			what = fromTrunk + "@" + from + ".." + toTrunk + "@" + to
		case fromTrunk != "principal":
			q.Set("trunk", fromTrunk)
		}
		return s.reviewSummary(ctx, base+"/compare/review-summary?"+q.Encode(), what, in.textInput)
	}
	// Cómo se dice cada punto: `@N` si todo es del mismo tronco, `tronco@N` entre troncos.
	at := func(trunk, n string) string {
		if fromTrunk == toTrunk {
			trunk = ""
		}
		return trunk + "@" + n
	}
	q := url.Values{"from": {from}, "to": {to}}
	if in.Path == "" {
		q.Set("stat", "true")
	} else {
		q.Set("path", strings.Trim(in.Path, "/"))
		in.trimInput.set(q)
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.FromTrunk != "" {
		q.Set("from_trunk", in.FromTrunk)
	}
	if in.ToTrunk != "" {
		q.Set("to_trunk", in.ToTrunk)
	}
	var v struct {
		Files []struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Op      string `json:"op"`
			Added   int    `json:"added"`
			Removed int    `json:"removed"`
			Note    string `json:"note"`
			Diff    string `json:"diff"`
			Hidden  int    `json:"hidden_lines"`
			Only    bool   `json:"space_only"`
		} `json:"files"`
		Added   int `json:"added"`
		Removed int `json:"removed"`
		History *struct {
			Base struct {
				Trunk string `json:"trunk"`
				Tx    uint64 `json:"tx"`
			} `json:"base"`
			OnlyTo        []lineChange `json:"only_to"`
			OnlyToTotal   int          `json:"only_to_total"`
			OnlyFrom      []lineChange `json:"only_from"`
			OnlyFromTotal int          `json:"only_from_total"`
		} `json:"history"`
	}
	if err := s.get(ctx, base+"/compare?"+q.Encode(), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Path == "" {
		t.line("De %s a %s: %d archivos, +%d -%d.", t.inline(at(fromTrunk, from), 100), t.inline(at(toTrunk, to), 100), len(v.Files), v.Added, v.Removed)
	}
	var parts []diffPart // con path va el diff, por trozos; sin él, la lista
	if in.Path == "" {
		t.open()
	}
	shown := 0
	for _, f := range v.Files {
		if dir := strings.Trim(in.Path, "/") + "/"; in.Path != "" && f.Path != in.Path && f.OldPath != in.Path &&
			!strings.HasPrefix(f.Path, dir) && !strings.HasPrefix(f.OldPath, dir) {
			continue
		}
		if shown == comparisonShown {
			t.line("  … y más archivos (van %d): acota con path=CARPETA para ver los demás.", comparisonShown)
			break
		}
		shown++
		row := fmt.Sprintf("  %s %s +%d -%d", f.Op, t.path(f.Path), f.Added, f.Removed)
		if f.OldPath != "" {
			row = fmt.Sprintf("  %s %s -> %s +%d -%d", f.Op, t.path(f.OldPath), t.path(f.Path), f.Added, f.Removed)
		}
		if in.Path == "" {
			t.line("%s", row)
			continue
		}
		if f.Note != "" {
			row += " " + t.inline(f.Note, 300)
		}
		if n := spaceNote(f.Hidden, f.Only); n != "" {
			row += " " + n
		}
		parts = append(parts, diffPart{row, f.Diff})
	}
	if in.Path == "" {
		t.close()
	} else {
		t.diffPage(parts, in.DiffFrom)
	}
	if h := v.History; h != nil && in.Path == "" {
		t.line("Las dos líneas se separan en %s@%d.", t.path(h.Base.Trunk), h.Base.Tx)
		lineChanges(t, at(toTrunk, to), h.OnlyTo, h.OnlyToTotal)
		lineChanges(t, at(fromTrunk, from), h.OnlyFrom, h.OnlyFromTotal)
	}
	if in.Path != "" && shown == 0 {
		t.line("Ahí no cambió nada entre %s y %s.", t.inline(at(fromTrunk, from), 100), t.inline(at(toTrunk, to), 100))
	}
	return t.finish(), nil
}

// lineChange es un cambio que solo tiene un lado de una comparación entre troncos.
type lineChange struct {
	Trunk  string `json:"trunk"`
	Tx     uint64 `json:"tx"`
	Agent  string `json:"agent"`
	Motive string `json:"motive"`
	SameAs string `json:"same_as"`
}

const lineChangesShown = 30

func lineChanges(t *text, side string, list []lineChange, total int) {
	if total == 0 {
		return
	}
	t.line("Solo en %s (%d):", t.inline(side, 100), total)
	t.open()
	for _, c := range list[:min(len(list), lineChangesShown)] {
		same := ""
		if c.SameAs != "" {
			same = " (lo mismo que " + t.inline(c.SameAs, 80) + " al otro lado)"
		}
		t.line("  %s@%d %s: %s%s", t.path(c.Trunk), c.Tx, t.inline(c.Agent, 60), t.inline(c.Motive, 200), same)
	}
	if total > lineChangesShown {
		t.line("  … y %d más", total-min(len(list), lineChangesShown))
	}
	t.close()
}
