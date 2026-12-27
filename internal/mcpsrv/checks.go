package mcpsrv

// Los checks de un cambio @N desde MCP: verlos, ver su historial y reportar el resultado de una comprobación. Todo lo decide
// /api/v1.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checksInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"para seguir la lista"`
	textInput
}

type checkHistoryInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	Name    string `json:"name" jsonschema:"nombre del check, por ejemplo ci/build"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"para seguir la lista"`
	textInput
}

type reportCheckInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	Name    string `json:"name" jsonschema:"nombre del check, por ejemplo ci/build; repetirlo lo actualiza"`
	State   string `json:"state" jsonschema:"pending, success, failure o error"`
	Summary string `json:"summary,omitempty" jsonschema:"una línea de 280 caracteres como mucho"`
	URL     string `json:"url,omitempty" jsonschema:"enlace https al detalle"`
}

func registerChecks(srv *mcp.Server, s *session) {
	add(srv, "list_checks", "Ver los checks de un cambio", "Las comprobaciones reportadas sobre un @N: nombre, estado, resumen, enlace y quién las reportó. No bloquean nada.", true, s.listChecks)
	add(srv, "check_history", "Historial de un check", "Los reportes guardados de un check sobre un @N, del primero al último.", true, s.checkHistory)
	add(srv, "report_check", "Reportar un check", "Reporta el resultado de una comprobación que corriste sobre un @N; con el mismo nombre actualiza el anterior. Reporta success solo si de verdad pasó. Pide project.checks.", false, s.reportCheck)
}

func checksPath(project string, change uint64) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	return base + "/changes/" + strconv.FormatUint(change, 10) + "/checks", nil
}

func withCursor(path, cursor string) string {
	if cursor == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + url.Values{"cursor": {cursor}}.Encode()
}

func (s *session) listChecks(ctx context.Context, in checksInput) (string, error) {
	path, err := checksPath(in.Project, in.Change)
	if err != nil {
		return "", err
	}
	var pg page[struct {
		Name       string    `json:"name"`
		State      string    `json:"state"`
		Summary    string    `json:"summary"`
		URL        string    `json:"url"`
		ReportedBy person    `json:"reported_by"`
		UpdatedAt  time.Time `json:"updated_at"`
	}]
	if err := s.get(ctx, withCursor(path, in.Cursor), &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("@%d no tiene checks.", in.Change)
		return t.finish(), nil
	}
	t.line("Checks de @%d en %s:", in.Change, in.Project)
	t.open()
	for _, c := range pg.Data {
		t.line("%s · %s · %s · %s", t.inline(c.Name, 80), enClaraF(c.State), t.who(c.ReportedBy), day(c.UpdatedAt))
		if c.Summary != "" {
			t.line("  %s", t.inline(c.Summary, 280))
		}
		if c.URL != "" {
			t.line("  %s", t.inline(c.URL, 500))
		}
	}
	t.close()
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) checkHistory(ctx context.Context, in checkHistoryInput) (string, error) {
	path, err := checksPath(in.Project, in.Change)
	if err != nil {
		return "", err
	}
	name, err := segment(in.Name, "name")
	if err != nil {
		return "", err
	}
	var pg page[struct {
		State      string    `json:"state"`
		Summary    string    `json:"summary"`
		URL        string    `json:"url"`
		ReportedBy string    `json:"reported_by"`
		At         time.Time `json:"at"`
	}]
	if err := s.get(ctx, withCursor(path+"/"+name+"/history", in.Cursor), &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("Sin reportes.")
		return t.finish(), nil
	}
	t.open()
	for _, e := range pg.Data {
		t.line("%s · %s · %s", day(e.At), enClaraF(e.State), t.inline(e.ReportedBy, 80))
		if e.Summary != "" {
			t.line("  %s", t.inline(e.Summary, 280))
		}
		if e.URL != "" {
			t.line("  %s", t.inline(e.URL, 500))
		}
	}
	t.close()
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) reportCheck(ctx context.Context, in reportCheckInput) (string, error) {
	path, err := checksPath(in.Project, in.Change)
	if err != nil {
		return "", err
	}
	var c struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		WebURL string `json:"web_url"`
	}
	if err := s.post(ctx, path, map[string]any{"name": in.Name, "state": in.State, "summary": in.Summary, "url": in.URL}, &c); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Reportado en @%d: %s · %s"), in.Change, t.inline(c.Name, 80), enClaraF(c.State))
	if c.WebURL != "" {
		t.line("%s", t.inline(c.WebURL, 300))
	}
	t.line(s.dice("list_checks (change=%d) enseña todos los de ese cambio."), in.Change)
	return t.finish(), nil
}
