package mcpsrv

// verification_runs es «jh verificacion corridas» (GET …/verification/runs). trunk_status solo enseña las tres últimas.

import (
	"context"
	"strconv"
	"time"
)

type verificationRunsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
	textInput
}

func (s *session) verificationRuns(ctx context.Context, in verificationRunsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Run      uint64    `json:"run_id"`
		At       time.Time `json:"at"`
		Tip      uint64    `json:"tip"`
		OK       bool      `json:"ok"`
		Scope    string    `json:"scope"`
		Duration int64     `json:"duration_ms"`
		Covers   *struct {
			From uint64 `json:"from"`
			To   uint64 `json:"to"`
		} `json:"covers"`
		Failed *int `json:"failed"`
		Flaky  *int `json:"flaky"`
	}]
	if err := s.get(ctx, withCursor(base+"/verification/runs", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("El verificador aún no ha corrido.")
		return t.finish(), nil
	}
	failed := false
	for _, r := range d.Data {
		res := "pasó"
		if !r.OK {
			res, failed = "falló", true
		}
		if r.Failed != nil && *r.Failed > 0 {
			res += ", pruebas falladas: " + strconv.Itoa(*r.Failed)
		}
		if r.Flaky != nil && *r.Flaky > 0 {
			res += ", inestables: " + strconv.Itoa(*r.Flaky)
		}
		if c := r.Covers; c != nil {
			res += ", cubrió @" + strconv.FormatUint(c.From, 10) + "..@" + strconv.FormatUint(c.To, 10)
		}
		if r.Run > 0 {
			res += " (run=" + strconv.FormatUint(r.Run, 10) + ")"
		}
		t.line("- %s @%d %s en %s: %s", r.At.UTC().Format("2006-01-02 15:04"), r.Tip, t.inline(r.Scope, 20), (time.Duration(r.Duration) * time.Millisecond).Round(time.Second), res)
	}
	d.more(t)
	if failed {
		t.line("Por qué falló, con el registro: why_red (lo que está rojo ahora), why_red con change=N (un @N revertido) o con run=N (una de la lista).")
	}
	return t.finish(), nil
}
