package jigd

// El registro de una corrida fallida, como lo enseñan la API (`…/verification/why`) y la página de un cambio. Lo imprimió el
// código probado: es texto no fiable, y quien lo enseña decide quién lo ve (solo los miembros).

import (
	"context"
	"strings"
	"time"
)

const (
	// RunLogShown es cuánto del final del registro se enseña (jig guarda hasta RunLogKept).
	RunLogShown = 8 << 10
	RunLogKept  = 64 << 10
	runLogSlack = 5
)

// RunLog es el final del registro de una corrida.
type RunLog struct {
	RunID      uint64
	Tip        uint64
	FinishedAt time.Time
	// Text es el final de lo que imprimió la corrida; Truncated, que falta el principio.
	Text      string
	Truncated bool
}

// LogTail deja el final de un registro, entero por líneas y en UTF-8 válido; cut dice si falta el principio.
func LogTail(s string, limit int) (tail string, cut bool) {
	if len(s) > limit {
		s, cut = s[len(s)-limit:], true
		if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
			s = s[i+1:]
		}
	}
	return strings.ToValidUTF8(s, "\uFFFD"), cut
}

// RunLog es el final (hasta limit) del registro de la corrida runID; nil si jig ya no lo guarda.
func (c *Client) RunLog(ctx context.Context, project string, runID uint64, limit int) (*RunLog, error) {
	runs, err := c.RunsOutputFrom(ctx, project, runLogSlack, runID+1)
	if err != nil {
		return nil, err
	}
	for _, run := range runs.Runs {
		if run.RunID != runID || run.Output == nil || *run.Output == "" {
			continue
		}
		text, cut := LogTail(*run.Output, limit)
		return &RunLog{RunID: run.RunID, Tip: run.Tip, FinishedAt: time.UnixMilli(run.FinishedMs).UTC(), Text: text,
			Truncated: cut || len(*run.Output) >= RunLogKept}, nil
	}
	return nil, nil
}
