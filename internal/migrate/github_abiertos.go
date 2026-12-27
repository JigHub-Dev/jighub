package migrate

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"

	"jighub/internal/issueimport"
	"jighub/internal/proposals"
)

// Lo que se admite de un pull request abierto: GitHub no lista más de 300 archivos al comparar, y sus contenidos van a memoria.
const (
	maxOpenFiles = 300
	maxOpenFile  = 5 << 20
	maxOpenBytes = 20 << 20
)

// Viewer implementa OpenPulls.
func (g *GitHub) Viewer(ctx context.Context) (string, error) {
	var out struct {
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
	}
	if err := g.gh.GraphQL(ctx, "query{viewer{login}}", nil, &out); err != nil {
		return "", wrap(err)
	}
	return out.Viewer.Login, nil
}

// OpenPullRequests implementa OpenPulls.
func (g *GitHub) OpenPullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.pulls(ctx, "open", fn)
}

// PullChanges implementa OpenPulls: la comparación, el árbol (los permisos de cada archivo) y un blob por archivo.
func (g *GitHub) PullChanges(ctx context.Context, p PullRequest) (PullChanges, error) {
	if g.defaultBranch == "" {
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := g.gh.GetJSON(ctx, "", nil, &repo); err != nil {
			return PullChanges{}, wrap(err)
		}
		g.defaultBranch = repo.DefaultBranch
	}
	if g.defaultBranch != "" && p.BaseRef != g.defaultBranch {
		return PullChanges{Why: "apunta a una rama que no es la principal"}, nil // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if !isSHA(p.BaseSHA) || !isSHA(p.HeadSHA) {
		return PullChanges{Why: "el origen ya no tiene sus commits"}, nil // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	var cmp struct {
		MergeBase struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
		Files []struct {
			Name     string `json:"filename"`
			Previous string `json:"previous_filename"`
			Status   string `json:"status"`
			SHA      string `json:"sha"`
		} `json:"files"`
	}
	tooBig := PullChanges{Why: "cambia demasiado para traerlo"} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	err := g.gh.GetJSON(ctx, "/compare/"+p.BaseSHA+"..."+p.HeadSHA, url.Values{"per_page": {"1"}}, &cmp)
	if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
		return tooBig, nil
	}
	if err != nil {
		return PullChanges{}, wrap(err)
	}
	if len(cmp.Files) == 0 || len(cmp.Files) >= maxOpenFiles {
		return tooBig, nil
	}
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	err = g.gh.GetJSON(ctx, "/git/trees/"+p.HeadSHA, url.Values{"recursive": {"1"}}, &tree)
	if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
		return tooBig, nil
	}
	if err != nil {
		return PullChanges{}, wrap(err)
	}
	if tree.Truncated { // sin el permiso de cada archivo, un enlace entraría como archivo corriente
		return tooBig, nil
	}
	modes := map[string]string{}
	for _, e := range tree.Tree {
		modes[e.Path] = e.Mode
	}
	out := PullChanges{MergeBase: issueimport.Clip(cmp.MergeBase.SHA, 64)}
	size := 0
	for _, f := range cmp.Files {
		switch f.Status {
		case "unchanged":
			continue
		case "removed":
			out.Files = append(out.Files, proposals.FileInput{Path: f.Name, Delete: true})
			continue
		case "renamed":
			out.Files = append(out.Files, proposals.FileInput{Path: f.Previous, Delete: true})
		}
		mode := modes[f.Name]
		if (mode != "100644" && mode != "100755") || !isSHA(f.SHA) {
			return PullChanges{Why: "trae un enlace simbólico o un submódulo"}, nil // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		var blob struct {
			Content  string `json:"content"`
			Encoding string `json:"encoding"`
			Size     int    `json:"size"`
		}
		err := g.gh.GetJSON(ctx, "/git/blobs/"+f.SHA, nil, &blob)
		if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
			return tooBig, nil
		}
		if err != nil {
			return PullChanges{}, wrap(err)
		}
		if size += blob.Size; blob.Size > maxOpenFile || size > maxOpenBytes || blob.Encoding != "base64" {
			return tooBig, nil
		}
		content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
		if err != nil {
			return PullChanges{}, issueimport.Unreadable("GitHub", err)
		}
		out.Files = append(out.Files, proposals.FileInput{Path: f.Name, Content: content, Executable: mode == "100755", SetMode: true})
	}
	return out, nil
}

// isSHA dice si s es un identificador de git entero, que se puede poner en una dirección.
func isSHA(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}
