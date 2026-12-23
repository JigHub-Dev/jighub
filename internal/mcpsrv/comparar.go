package mcpsrv

// Comparar dos proyectos, o un derivado con su original, desde MCP. Todo lo decide /api/v1.

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type compareProjectsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto: lo que se mira"`
	With    string `json:"with,omitempty" jsonschema:"contra qué proyecto, org/proyecto; sin él, el original si project es un derivado"`
	At      uint64 `json:"at,omitempty" jsonschema:"el @N de project; sin él, su punta"`
	WithAt  uint64 `json:"with_at,omitempty" jsonschema:"el @N de with; sin él, su punta"`
	// Los troncos de versión de cada lado.
	Trunk     string `json:"trunk,omitempty" jsonschema:"el tronco de versión de project; sin él, principal"`
	WithTrunk string `json:"with_trunk,omitempty" jsonschema:"el tronco de versión de with (puede ser el mismo proyecto); sin él, principal"`
	Path      string `json:"path,omitempty" jsonschema:"un archivo, para ver su diff"`
	Cells     bool   `json:"cells,omitempty" jsonschema:"true con path .csv, .tsv, .ipynb, .md, .geojson, .topojson o .stl: por filas, celdas o bloques"`
	Summary   bool   `json:"summary,omitempty" jsonschema:"para revisar un derivado sin leer el diff: por archivo, definiciones añadidas, quitadas y cambiadas y señales de riesgo (sin path)"`
	textFromInput
	trimInput
	restInput // corte.go
}

func registerComparisons(srv *mcp.Server, s *session) {
	add(srv, "compare_projects", "Comparar dos proyectos", "Archivos distintos entre dos proyectos (o con el original de un derivado); con path, el diff; con summary, definiciones y riesgos.", true, s.compareProjects)
}

type comparisonSheet struct {
	Project   string   `json:"project"`
	At        uint64   `json:"at"`
	With      string   `json:"with"`
	WithAt    uint64   `json:"with_at"`
	Trunk     string   `json:"trunk"`
	WithTrunk string   `json:"with_trunk"`
	Added     *int     `json:"added"`
	Removed   *int     `json:"removed"`
	Changed   *int     `json:"changed"`
	Renamed   *int     `json:"renamed"`
	Edited    *int     `json:"renamed_edited"`
	Truncated []string `json:"truncated"`
	Files     []struct {
		Path    string `json:"path"`
		OldPath string `json:"old_path"`
		Op      string `json:"op"`
		Diff    string `json:"diff"`
		Added   int    `json:"added"`
		Remove  int    `json:"removed"`
		Note    string `json:"note"`
		Hidden  int    `json:"hidden_lines"`
		Only    bool   `json:"space_only"`
	} `json:"files"`
	Propose *struct {
		Project string `json:"project"`
		Source  string `json:"source"`
		URL     string `json:"url"`
	} `json:"propose"`
}

// comparisonShown son los archivos que se escriben en una respuesta.
const comparisonShown = 300

func (s *session) compareProjects(ctx context.Context, in compareProjectsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if with := strings.TrimSpace(in.With); with != "" {
		if _, err := projectPath(with); err != nil {
			return "", err
		}
		q.Set("with", with)
	}
	if in.At > 0 {
		q.Set("at", strconv.FormatUint(in.At, 10))
	}
	if in.WithAt > 0 {
		q.Set("with_at", strconv.FormatUint(in.WithAt, 10))
	}
	for k, v := range map[string]string{"trunk": in.Trunk, "with_trunk": in.WithTrunk} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	if in.Summary { // resumen_revision.go
		if in.Path != "" || in.Cells || in.TextFrom != "" || in.IgnoreSpace || in.Context != nil {
			return "", errors.New("summary va sin path, cells, text_from, ignore_space ni context")
		}
		what := strings.TrimSpace(in.Project) + " contra " + cmp.Or(strings.TrimSpace(in.With), "su original")
		return s.reviewSummary(ctx, base+"/comparison/review-summary?"+q.Encode(), what, textInput{})
	}
	from := 0
	if in.TextFrom != "" {
		id, n, err := splitTextFrom(in.TextFrom)
		if err != nil {
			return "", err
		}
		from = n
		if !in.Cells { // el «cuál» es el archivo
			in.Path = id
		}
	}
	t := newText(ctx, textInput{})
	if in.Cells {
		if in.Path == "" {
			return "", errors.New("con cells va path, un archivo .csv, .tsv, .ipynb o .md")
		}
		q.Set("path", in.Path)
		q.Set("cells", "true")
		q.Set("format", "text")
		var res struct {
			Text string `json:"text"`
		}
		if err := s.get(ctx, base+"/comparison?"+q.Encode(), &res); err != nil {
			return "", err
		}
		t.open()
		t.line("Por celdas, %s:", t.path(in.Path))
		t.longCode(res.Text, from, diffLimit, "cells")
		t.close()
		return t.finish(), nil
	}
	if in.Path != "" {
		q.Set("path", in.Path)
		in.set(q) // diff_espacios.go
	} else {
		q.Set("stat", "true")
	}
	var v comparisonSheet
	if err := s.get(ctx, base+"/comparison?"+q.Encode(), &v); err != nil {
		return "", err
	}
	t.line("%s en %s@%d, contra %s en %s@%d.", t.inline(v.Project, 200), t.inline(v.Trunk, 64), v.At, t.inline(v.With, 200), t.inline(v.WithTrunk, 64), v.WithAt)
	if v.Added != nil && v.Removed != nil && v.Changed != nil {
		t.line("Archivos: %d añadidos, %d quitados, %d cambiados.", *v.Added, *v.Removed, *v.Changed)
	}
	if v.Renamed != nil && *v.Renamed > 0 {
		t.line("Movidos sin cambios: %d.", *v.Renamed)
	}
	if v.Edited != nil && *v.Edited > 0 {
		t.line("Movidos y además cambiados: %d.", *v.Edited)
	}
	for _, why := range v.Truncated {
		t.line("Recortado: %s", t.inline(why, 400))
	}
	switch {
	case len(v.Files) == 0 && in.Path != "":
		t.line("Ese archivo es igual en los dos.")
	case len(v.Files) == 0 && len(v.Truncated) == 0:
		t.line("Los dos tienen los mismos archivos.")
	}
	if len(v.Files) > 0 {
		t.open()
		for i, f := range v.Files {
			if i == comparisonShown {
				t.line("  … y %d archivos más", len(v.Files)-i)
				break
			}
			if f.OldPath != "" {
				t.line("  %s %s -> %s", f.Op, t.path(f.OldPath), t.path(f.Path))
			} else {
				t.line("  %s %s", f.Op, t.path(f.Path))
			}
			if in.Path != "" {
				if f.Note != "" {
					t.line("  %s", t.inline(f.Note, 300))
				}
				if note := spaceNote(f.Hidden, f.Only); note != "" {
					t.line("  %s", note)
				}
				if f.Diff != "" {
					t.line("  +%d -%d", f.Added, f.Remove)
					t.longCode(f.Diff, from, diffLimit, t.path(f.Path))
				}
			}
		}
		t.close()
	}
	if v.Propose != nil {
		t.line("Para proponer lo tuyo a %s: propose_change con source.project=%s.", t.inline(v.Propose.Project, 200), t.inline(v.Propose.Source, 200))
	}
	return t.finish(), nil
}
