package mcpsrv

// El mismo reemplazo en varios proyectos de una organización, y en qué quedó. Todo lo decide /api/v1
// (internal/api/reemplazar_lote.go).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type replaceManyTarget struct {
	Project string `json:"project" jsonschema:"nombre del proyecto dentro de la organización"`
	Base    uint64 `json:"base" jsonschema:"el @N de su vista previa"`
}

type replaceManyInput struct {
	Org        string              `json:"org" jsonschema:"la organización"`
	Find       string              `json:"find" jsonschema:"lo que se busca, de una línea"`
	Mode       string              `json:"mode,omitempty" jsonschema:"wildcard o regex, como en replace_text"`
	With       string              `json:"with" jsonschema:"texto nuevo; vacío lo quita"`
	IgnoreCase bool                `json:"ignore_case,omitempty" jsonschema:"sin distinguir mayúsculas"`
	Word       bool                `json:"word,omitempty" jsonschema:"solo como palabra entera"`
	Paths      []string            `json:"paths,omitempty" jsonschema:"solo estas rutas en cada proyecto"`
	Exclude    []string            `json:"exclude,omitempty" jsonschema:"rutas que se dejan"`
	Projects   []string            `json:"projects,omitempty" jsonschema:"sin apply: los proyectos que mirar (hasta 20)"`
	Apply      bool                `json:"apply,omitempty" jsonschema:"abrir las propuestas; sin él solo se mira"`
	Targets    []replaceManyTarget `json:"targets,omitempty" jsonschema:"con apply: cada proyecto con el @N de su vista previa"`
	Motive     string              `json:"motive,omitempty" jsonschema:"título de las propuestas"`
	Key        string              `json:"key,omitempty" jsonschema:"para repetir un lote: lo ya propuesto no se repite"`
}

type replaceBatchInput struct {
	Org   string `json:"org" jsonschema:"la organización"`
	Batch string `json:"batch,omitempty" jsonschema:"un lote; sin él, la lista"`
}

type replaceManyItem struct {
	Project       string `json:"project"`
	State         string `json:"state"`
	BaseTx        uint64 `json:"base_tx"`
	Files         int    `json:"files"`
	Matches       int    `json:"matches"`
	Proposal      int    `json:"proposal"`
	ProposalState string `json:"proposal_state"`
	Detail        string `json:"detail"`
}

func registerReplaceMany(srv *mcp.Server, s *session) {
	add(srv, "replace_in_projects", "Reemplazar en varios proyectos", "Reemplaza un texto en varios proyectos de una organización en los que puedes escribir: una propuesta por proyecto, nunca directo al tronco. Primero sin apply, con projects: dice qué cambiaría en cada uno y su @N. Luego apply=true con targets=[{project, base}].", false, s.replaceInProjects)
	add(srv, "replace_batches", "Lotes de reemplazo", "En qué quedaron los reemplazos en varios proyectos: sin batch, los lotes de la organización; con batch, cada proyecto y el estado de su propuesta.", true, s.replaceBatches)
}

func (s *session) replaceInProjects(ctx context.Context, in replaceManyInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	if in.Find == "" {
		return "", errors.New("falta «find», el texto que buscar")
	}
	var b strings.Builder
	if !in.Apply {
		if len(in.Projects) == 0 {
			return "", errors.New("falta «projects», los proyectos que mirar")
		}
		q := url.Values{"find": {in.Find}, "with": {in.With}, "project": in.Projects, "path": in.Paths, "exclude": in.Exclude}
		if in.Mode != "" {
			q.Set("mode", in.Mode)
		}
		if in.IgnoreCase {
			q.Set("ignore_case", "true")
		}
		if in.Word {
			q.Set("word", "true")
		}
		var out struct {
			Results []replaceManyItem `json:"results"`
		}
		if err := s.get(ctx, base+"/replace?"+q.Encode(), &out); err != nil {
			return "", err
		}
		b.WriteString("No se escribió nada.")
		for _, x := range out.Results {
			fmt.Fprintf(&b, "\n%s", oneLine(x.Project, 100))
			if x.BaseTx > 0 {
				fmt.Fprintf(&b, " @%d: %d coincidencias en %d archivos", x.BaseTx, x.Matches, x.Files)
			}
			if x.Detail != "" {
				fmt.Fprintf(&b, " · %s", oneLine(x.Detail, 400))
			}
		}
		b.WriteString("\nPara abrir las propuestas: apply=true y targets con los proyectos que tienen coincidencias y su @N.")
		return b.String(), nil
	}
	if len(in.Targets) == 0 {
		return "", errors.New("con apply van «targets», cada proyecto con su @N (llama primero sin apply)")
	}
	projects := make([]map[string]any, len(in.Targets))
	for i, t := range in.Targets {
		projects[i] = map[string]any{"project": t.Project, "base_tx": t.Base}
	}
	body := map[string]any{"find": in.Find, "with": in.With, "projects": projects}
	if in.Mode != "" {
		body["mode"] = in.Mode
	}
	if in.IgnoreCase {
		body["ignore_case"] = true
	}
	if in.Word {
		body["word"] = true
	}
	if len(in.Paths) > 0 {
		body["paths"] = in.Paths
	}
	if len(in.Exclude) > 0 {
		body["exclude"] = in.Exclude
	}
	if in.Motive != "" {
		body["motive"] = in.Motive
	}
	if in.Key != "" {
		body["key"] = in.Key
	}
	var out struct {
		Batch   string            `json:"batch"`
		Key     string            `json:"key"`
		Pending int               `json:"pending"`
		Results []replaceManyItem `json:"results"`
	}
	if err := s.post(ctx, base+"/replace", body, &out); err != nil {
		return "", writeFailure(ctx, err)
	}
	fmt.Fprintf(&b, "Lote %s.", oneLine(out.Batch, 40))
	replaceLines(&b, out.Results)
	if out.Pending > 0 {
		fmt.Fprintf(&b, "\nQuedan %d: repite la misma llamada con key=%q.", out.Pending, out.Key)
	}
	return b.String(), nil
}

func replaceLines(b *strings.Builder, items []replaceManyItem) {
	for _, x := range items {
		fmt.Fprintf(b, "\n%s: %s", oneLine(x.Project, 100), oneLine(x.State, 20))
		if x.Proposal > 0 {
			fmt.Fprintf(b, ", propuesta #%d %s", x.Proposal, oneLine(x.ProposalState, 20))
		}
		if x.Detail != "" {
			fmt.Fprintf(b, " · %s", oneLine(x.Detail, 400))
		}
	}
}

func (s *session) replaceBatches(ctx context.Context, in replaceBatchInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if in.Batch != "" {
		var out struct {
			Title   string            `json:"title"`
			Results []replaceManyItem `json:"results"`
		}
		if err := s.get(ctx, base+"/replacements/"+url.PathEscape(in.Batch), &out); err != nil {
			return "", err
		}
		b.WriteString(oneLine(out.Title, 200))
		replaceLines(&b, out.Results)
		return b.String(), nil
	}
	var out struct {
		Batches []struct {
			Batch   string `json:"batch"`
			Title   string `json:"title"`
			Open    int    `json:"open"`
			Merged  int    `json:"merged"`
			Closed  int    `json:"closed"`
			Pending int    `json:"pending"`
			Failed  int    `json:"failed"`
		} `json:"batches"`
	}
	if err := s.get(ctx, base+"/replacements", &out); err != nil {
		return "", err
	}
	if len(out.Batches) == 0 {
		return "No hay lotes de reemplazo que puedas ver.", nil
	}
	for _, x := range out.Batches {
		fmt.Fprintf(&b, "%s · %s · %d abiertas, %d unidas, %d cerradas, %d pendientes, %d fallidas\n", oneLine(x.Batch, 40), oneLine(x.Title, 200), x.Open, x.Merged, x.Closed, x.Pending, x.Failed)
	}
	return b.String(), nil
}
