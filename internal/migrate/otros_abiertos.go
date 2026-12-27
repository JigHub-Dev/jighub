package migrate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/issueimport"
	"jighub/internal/proposals"
)

// Los merge requests abiertos de GitLab y los pull requests abiertos de Gitea, Forgejo y Bitbucket, con lo que cambian.

var (
	_ OpenPulls = (*GitHub)(nil)
	_ OpenPulls = (*GitLab)(nil)
	_ OpenPulls = (*Gitea)(nil)
	_ OpenPulls = (*Bitbucket)(nil)
)

// shortSHARE es un commit como lo abrevia Bitbucket en un pull request.
var shortSHARE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

const (
	whyTooBig   = "cambia demasiado para traerlo"            // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	whyOtherRef = "apunta a una rama que no es la principal" // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	whyNoCommit = "el origen ya no tiene sus commits"        // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	whySpecial  = "trae un enlace simbólico o un submódulo"  // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	whyNoRead   = "el origen no deja leer sus cambios"       // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)

	// maxTreePages son las páginas de 1000 archivos que se leen del árbol de Gitea para saber el permiso de cada uno.
	maxTreePages = 20
)

// unreadable decide qué hacer con un error al leer los cambios de uno: el que pesa demasiado o ya no está se queda como issue
// (no para la migración); los demás siguen su camino.
func unreadable(err error) (PullChanges, error) {
	var pe *PermanentError
	switch {
	case errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget):
		return PullChanges{Why: whyTooBig}, nil
	case errors.Is(err, issueimport.ErrNotFound), errors.As(err, &pe) && pe.Code == CodeNotFound:
		return PullChanges{Why: whyNoRead}, nil
	}
	return PullChanges{}, wrap(err)
}

// openBlob es el contenido de un archivo como lo dan las dos API.
type openBlob struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	Size     int    `json:"size"`
}

// openFiles junta lo que cambia un pull request abierto, con los topes de maxOpenFile y maxOpenBytes.
type openFiles struct {
	files []proposals.FileInput
	size  int
}

func (o *openFiles) remove(path string) {
	o.files = append(o.files, proposals.FileInput{Path: path, Delete: true})
}

// add añade el archivo; why dice por qué no cabe.
func (o *openFiles) add(path string, content []byte, executable bool) (why string) {
	if o.size += len(content); len(content) > maxOpenFile || o.size > maxOpenBytes {
		return whyTooBig
	}
	o.files = append(o.files, proposals.FileInput{Path: path, Content: content, Executable: executable, SetMode: true})
	return ""
}

// write es add de lo que llega en base64.
func (o *openFiles) write(origin, path string, b openBlob, executable bool) (why string, err error) {
	if b.Size > maxOpenFile || b.Encoding != "base64" {
		return whyTooBig, nil
	}
	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(b.Content, "\n", ""))
	if err != nil {
		return "", issueimport.Unreadable(origin, err)
	}
	return o.add(path, content, executable), nil
}

// Viewer implementa OpenPulls.
func (g *GitLab) Viewer(ctx context.Context) (string, error) {
	v, err := g.gl.Viewer(ctx)
	return v, wrap(err)
}

// OpenPullRequests implementa OpenPulls.
func (g *GitLab) OpenPullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.mergeRequests(ctx, "opened", fn)
}

// PullChanges implementa OpenPulls: el merge request (su commit común), la lista de sus archivos y el contenido de cada uno.
func (g *GitLab) PullChanges(ctx context.Context, p PullRequest) (PullChanges, error) {
	in, err := g.projectInfo(ctx)
	if err != nil {
		return PullChanges{}, err
	}
	if in.DefaultBranch != "" && p.BaseRef != in.DefaultBranch {
		return PullChanges{Why: whyOtherRef}, nil
	}
	rest := "/merge_requests/" + strconv.Itoa(p.Number)
	var mr struct {
		Count string `json:"changes_count"` // «1000+» si GitLab cortó la lista
		Refs  *struct {
			Base string `json:"base_sha"`
			Head string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	if err := g.gl.GetJSON(ctx, rest, nil, &mr); err != nil {
		return unreadable(err)
	}
	if mr.Refs == nil || !isSHA(mr.Refs.Base) || !isSHA(mr.Refs.Head) {
		return PullChanges{Why: whyNoCommit}, nil
	}
	count, countErr := strconv.Atoi(mr.Count)
	if strings.HasSuffix(mr.Count, "+") || count >= maxOpenFiles {
		return PullChanges{Why: whyTooBig}, nil
	}
	type file struct {
		New     string `json:"new_path"`
		Old     string `json:"old_path"`
		Mode    string `json:"b_mode"`
		Renamed bool   `json:"renamed_file"`
		Deleted bool   `json:"deleted_file"`
	}
	var files []file
	if err := glEach(ctx, g, rest+"/diffs", url.Values{}, func(f file) error {
		if len(files) >= maxOpenFiles {
			return issueimport.ErrLimit
		}
		files = append(files, f)
		return nil
	}); err != nil {
		return unreadable(err)
	}
	// Con menos archivos de los que cuenta, faltaría parte del cambio.
	if len(files) == 0 || countErr == nil && len(files) < count {
		return PullChanges{Why: whyTooBig}, nil
	}
	var out openFiles
	for _, f := range files {
		if f.Deleted {
			out.remove(f.Old)
			continue
		}
		if f.Renamed {
			out.remove(f.Old)
		}
		if f.Mode != "100644" && f.Mode != "100755" {
			return PullChanges{Why: whySpecial}, nil
		}
		var b openBlob
		if err := g.gl.GetJSON(ctx, "/repository/files/"+url.PathEscape(f.New), url.Values{"ref": {mr.Refs.Head}}, &b); err != nil {
			return unreadable(err)
		}
		why, err := out.write("GitLab", f.New, b, f.Mode == "100755")
		if why != "" || err != nil {
			return PullChanges{Why: why}, err
		}
	}
	return PullChanges{MergeBase: mr.Refs.Base, Files: out.files}, nil
}

// Viewer implementa OpenPulls.
func (g *Gitea) Viewer(ctx context.Context) (string, error) {
	v, err := g.gt.Viewer(ctx)
	return v, wrap(err)
}

// OpenPullRequests implementa OpenPulls.
func (g *Gitea) OpenPullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.pulls(ctx, "open", fn)
}

// PullChanges implementa OpenPulls: la lista de archivos, el árbol (el permiso y el blob de cada uno) y un blob por archivo.
func (g *Gitea) PullChanges(ctx context.Context, p PullRequest) (PullChanges, error) {
	in, err := g.repository(ctx)
	if err != nil {
		return PullChanges{}, err
	}
	if in.DefaultBranch != "" && p.BaseRef != in.DefaultBranch {
		return PullChanges{Why: whyOtherRef}, nil
	}
	if !isSHA(p.BaseSHA) || !isSHA(p.HeadSHA) {
		return PullChanges{Why: whyNoCommit}, nil
	}
	type file struct {
		Name     string `json:"filename"`
		Previous string `json:"previous_filename"`
		Status   string `json:"status"`
	}
	var files []file
	if err := gtEach(ctx, g, "/pulls/"+strconv.Itoa(p.Number)+"/files", nil, func(f file) error {
		if len(files) >= maxOpenFiles {
			return issueimport.ErrLimit
		}
		files = append(files, f)
		return nil
	}); err != nil {
		return unreadable(err)
	}
	if len(files) == 0 || len(files) >= maxOpenFiles {
		return PullChanges{Why: whyTooBig}, nil
	}
	type entry struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		SHA  string `json:"sha"`
	}
	wanted := map[string]entry{}
	for _, f := range files {
		wanted[f.Name] = entry{}
	}
	for page := 1; ; page++ {
		if page > maxTreePages {
			return PullChanges{Why: whyTooBig}, nil
		}
		var tree struct {
			Tree      []entry `json:"tree"`
			Truncated bool    `json:"truncated"`
		}
		q := url.Values{"recursive": {"true"}, "per_page": {"1000"}, "page": {strconv.Itoa(page)}}
		if err := g.gt.GetJSON(ctx, "/git/trees/"+p.HeadSHA, q, &tree); err != nil {
			return unreadable(err)
		}
		for _, e := range tree.Tree {
			if _, ok := wanted[e.Path]; ok {
				wanted[e.Path] = e
			}
		}
		if !tree.Truncated || len(tree.Tree) == 0 {
			break
		}
	}
	var out openFiles
	for _, f := range files {
		switch f.Status {
		case "unchanged":
			continue
		case "deleted", "removed":
			out.remove(f.Name)
			continue
		case "renamed":
			out.remove(f.Previous)
		}
		e := wanted[f.Name]
		if (e.Mode != "100644" && e.Mode != "100755") || !isSHA(e.SHA) {
			return PullChanges{Why: whySpecial}, nil
		}
		var b openBlob
		if err := g.gt.GetJSON(ctx, "/git/blobs/"+e.SHA, nil, &b); err != nil {
			return unreadable(err)
		}
		why, err := out.write("Gitea/Forgejo", f.Name, b, e.Mode == "100755")
		if why != "" || err != nil {
			return PullChanges{Why: why}, err
		}
	}
	return PullChanges{MergeBase: p.BaseSHA, Files: out.files}, nil
}

// Viewer implementa OpenPulls.
func (b *Bitbucket) Viewer(ctx context.Context) (string, error) {
	v, err := b.bb.Viewer(ctx)
	return v, wrap(err)
}

// OpenPullRequests implementa OpenPulls.
func (b *Bitbucket) OpenPullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return b.pulls(ctx, []string{"OPEN"}, fn)
}

// PullChanges implementa OpenPulls: el commit común, la lista de archivos y, de cada uno, su ficha (el tipo) y su contenido.
func (b *Bitbucket) PullChanges(ctx context.Context, p PullRequest) (PullChanges, error) {
	in, err := b.bb.Repository(ctx)
	if err != nil {
		return PullChanges{}, wrap(err)
	}
	if in.MainBranch != nil && in.MainBranch.Name != "" && p.BaseRef != bbPlain(in.MainBranch.Name, "") {
		return PullChanges{Why: whyOtherRef}, nil
	}
	if !shortSHARE.MatchString(p.BaseSHA) || !shortSHARE.MatchString(p.HeadSHA) {
		return PullChanges{Why: whyNoCommit}, nil
	}
	var base struct {
		Hash string `json:"hash"`
	}
	if err := b.bb.GetJSON(ctx, "/merge-base/"+p.HeadSHA+".."+p.BaseSHA, nil, &base); err != nil {
		return unreadable(err)
	}
	if !isSHA(base.Hash) {
		return PullChanges{Why: whyNoCommit}, nil
	}
	type side struct {
		Path string `json:"path"`
	}
	type file struct {
		Status string `json:"status"`
		Old    *side  `json:"old"`
		New    *side  `json:"new"`
	}
	var files []file
	err = b.bb.Items(ctx, "/pullrequests/"+strconv.Itoa(p.Number)+"/diffstat", nil, 0, func(raw json.RawMessage) error {
		var f file
		if err := json.Unmarshal(raw, &f); err != nil {
			return issueimport.Unreadable("Bitbucket", err)
		}
		if len(files) >= maxOpenFiles {
			return issueimport.ErrLimit
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return unreadable(err)
	}
	if len(files) == 0 || len(files) >= maxOpenFiles {
		return PullChanges{Why: whyTooBig}, nil
	}
	var out openFiles
	for _, f := range files {
		if f.Old != nil && (f.New == nil || f.Status == "renamed" && f.Old.Path != f.New.Path) {
			out.remove(f.Old.Path)
		}
		if f.New == nil {
			continue
		}
		// Un tramo «..» en la dirección saldría del repositorio.
		if slices.ContainsFunc(strings.Split(f.New.Path, "/"), func(s string) bool { return s == "" || s == "." || s == ".." }) {
			return PullChanges{Why: whySpecial}, nil
		}
		var meta struct {
			Type       string   `json:"type"`
			Attributes []string `json:"attributes"`
			Size       int      `json:"size"`
		}
		if err := b.bb.GetJSON(ctx, issueimport.SrcPath(p.HeadSHA, f.New.Path), url.Values{"format": {"meta"}}, &meta); err != nil {
			return unreadable(err)
		}
		if meta.Type != "commit_file" || slices.Contains(meta.Attributes, "link") || slices.Contains(meta.Attributes, "subrepository") {
			return PullChanges{Why: whySpecial}, nil
		}
		if meta.Size > maxOpenFile {
			return PullChanges{Why: whyTooBig}, nil
		}
		content, err := b.bb.File(ctx, p.HeadSHA, f.New.Path)
		if err != nil {
			return unreadable(err)
		}
		if why := out.add(f.New.Path, content, slices.Contains(meta.Attributes, "executable")); why != "" {
			return PullChanges{Why: why}, nil
		}
	}
	return PullChanges{MergeBase: base.Hash, Files: out.files}, nil
}
