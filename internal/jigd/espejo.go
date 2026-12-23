package jigd

import "context"

// GitMirrorInfo es lo que contesta `git_mirror`: dónde está el espejo git desnudo que jigd guarda del tronco y hasta dónde llega.
type GitMirrorInfo struct {
	Path         *string `json:"path"`
	HeadCommit   *string `json:"head_commit"`
	ExportedUpTo uint64  `json:"exported_up_to"`
	Tip          uint64  `json:"tip"`
	Lag          uint64  `json:"lag"`
}

// GitMirror lee el espejo git de jigd. Con `sync` lo pone al día antes (así sabe jighub hasta dónde llega).
func (c *Client) GitMirror(ctx context.Context, project string, sync bool) (GitMirrorInfo, error) {
	var out GitMirrorInfo
	err := c.Call(ctx, "git_mirror", map[string]any{"project": project, "sync": sync}, &out)
	return out, err
}
