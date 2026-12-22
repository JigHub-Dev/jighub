package jigd

import (
	"context"
	"errors"
)

// Espejo entrante (docs/ESPEJO-ENTRANTE.md). `git_push` entra, como un `land` por confirmación, las confirmaciones `base..sha` de un
// repositorio git que está en el disco de jigd. Es de la clase `admin` (por red, `project:<nombre>:admin`) y jighub solo la envía a
// petición de una persona que activó el espejo del proyecto, o por el intervalo que esa persona fijó. `git_mirror` es de lectura.
func init() { writeOps["git_push"] = true }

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

// AcceptsGitPush dice si ese jigd va a aceptar `git_push`. Por el socket, siempre. Por la red, uno que solo aloja (`host_only`)
// rechaza lo que toca su disco fuera del almacén, y `ping` no lo anuncia: se pregunta con lo que documenta su protocolo, que toda
// petición con `folder` contesta `no_server_folders`. Donde sí se admite, `ping` pasa por alto el argumento y no hace nada.
func (c *Client) AcceptsGitPush(ctx context.Context) (bool, error) {
	if !c.ByNetwork() {
		return true, nil
	}
	// Con `call` y no `Call`: que conteste que no es lo esperado y no cuenta como fallo de jigd en las métricas.
	err := c.call(WithTrunk(ctx, ""), "ping", map[string]any{"folder": "jighub-sonda"}, nil)
	var e *Error
	if errors.As(err, &e) && e.Code == "Unsupported" {
		return false, nil
	}
	return err == nil, err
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
