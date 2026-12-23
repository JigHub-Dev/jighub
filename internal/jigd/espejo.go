package jigd

import (
	"context"
	"path/filepath"

	"github.com/google/uuid"
)

// Espejo entrante (docs/ESPEJO-ENTRANTE.md). `git_push` entra, como un `land` por confirmación, las confirmaciones `base..sha` de un
// repositorio git que está en el disco de jigd. Es de la clase `admin` (por red, `project:<nombre>:admin`) y jighub solo la envía a
// petición de una persona que activó el espejo del proyecto, o por el intervalo que esa persona fijó. `git_mirror` es de lectura.
func init() { writeOps["git_push"] = true }

// gitPushArgs es todo lo que va en un `git_push` de jighub.
var gitPushArgs = []string{"project", "gitdir", "sha", "base"}

// folderOps son las operaciones que leen una carpeta de jighub desde jigd, con los argumentos que cada una puede llevar.
var folderOps = map[string][]string{"git_import": gitImportArgs, "git_push": gitPushArgs}

// MirrorRepoDir es el clon de un espejo: la carpeta la elige jighub y no lleva nada de nadie.
func MirrorRepoDir(workDir string, id uuid.UUID) string {
	return filepath.Join(workDir, "espejos", id.String()+".git")
}

type mirrorKey struct{}

// WithMirror dice de qué espejo es el `git_push` que se va a pedir: por red el emisor lo comprueba antes de firmar.
func WithMirror(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, mirrorKey{}, id)
}

// GitMirrorInfo es lo que contesta `git_mirror`: dónde está el espejo git desnudo que jigd guarda del tronco y hasta dónde llega.
type GitMirrorInfo struct {
	Path         *string `json:"path"`
	HeadCommit   *string `json:"head_commit"`
	ExportedUpTo uint64  `json:"exported_up_to"`
	Tip          uint64  `json:"tip"`
	Lag          uint64  `json:"lag"`
}

// GitMirror lee el espejo git de jigd. Con `sync` lo pone al día antes (así sabe jighub cuál es la cabeza que `git_push` va a exigir).
func (c *Client) GitMirror(ctx context.Context, project string, sync bool) (GitMirrorInfo, error) {
	var out GitMirrorInfo
	err := c.Call(ctx, "git_mirror", map[string]any{"project": project, "sync": sync}, &out)
	return out, err
}

// GitPushed es lo que contesta `git_push`.
type GitPushed struct {
	Commits  int    `json:"commits"`
	Tx       uint64 `json:"tx"`
	Head     string `json:"head"`
	SameHead bool   `json:"same_head"`
	Entered  []struct {
		Commit string  `json:"commit"`
		Tx     *uint64 `json:"tx"`
	} `json:"entered"`
}

// GitPush entra como `@N` las confirmaciones de primer padre `base..sha` del repositorio `gitdir` (ruta absoluta en el disco de jigd).
// `base` tiene que ser la cabeza del espejo git de jigd y estar en `gitdir`.
func (c *Client) GitPush(ctx context.Context, project, gitdir, sha, base string) (GitPushed, error) {
	var out GitPushed
	err := c.Call(ctx, "git_push", map[string]any{"project": project, "gitdir": gitdir, "sha": sha, "base": base}, &out)
	return out, err
}
