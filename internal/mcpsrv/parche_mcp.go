package mcpsrv

// get_change_patch: el parche de un @N, o de todo lo de @from a @to (GET …/changes/{tx}/patch y …/compare/patch), como
// `jh cambio parche`. El parche es texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/md"
)

// patchMax es lo que se lee del parche de una vez; patchPage, lo que cabe en una respuesta.
const (
	patchMax  = 4 << 20
	patchPage = 30_000
)

type changePatchInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"el @N; con from, hasta cuál"`
	From    uint64 `json:"from,omitempty" jsonschema:"para todo lo de este @N (sin incluirlo) a change"`
	Path    string `json:"path,omitempty" jsonschema:"solo ese archivo o carpeta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"un tronco; sin él, principal"`
	Offset  int    `json:"offset,omitempty" jsonschema:"desde qué byte seguir, si la respuesta anterior dijo que hay más"`
	textInput
}

func registerChangePatch(srv *mcp.Server, s *session) {
	add(srv, "get_change_patch", "Parche de un cambio", "Parche unificado de un @N o de @from a @change, para llevarlo a otro sitio. Para leer, compare_changes.", true, s.getChangePatch)
}

func (s *session) getChangePatch(ctx context.Context, in changePatchInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 || (in.From > 0 && in.From >= in.Change) {
		return "", errors.New("di «change» (el @N); «from», si va, es menor")
	}
	v := url.Values{}
	if p := strings.TrimSpace(in.Path); p != "" {
		v.Set("path", p)
	}
	if t := strings.TrimSpace(in.Trunk); t != "" {
		v.Set("trunk", t)
	}
	path := base + "/changes/" + strconv.FormatUint(in.Change, 10) + "/patch"
	if in.From > 0 {
		path = base + "/compare/patch"
		v.Set("from", strconv.FormatUint(in.From, 10))
		v.Set("to", strconv.FormatUint(in.Change, 10))
	}
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	data, _, size, err := s.download(ctx, path, patchMax)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if size > patchMax {
		t.line("El parche pesa %d bytes y aquí caben %d: pide una carpeta con path, o bájalo con «jh cambio parche».", size, patchMax)
		return t.finish(), nil
	}
	from := min(max(in.Offset, 0), len(data))
	to := len(data)
	if to-from > patchPage {
		to = from + patchPage
		if k := strings.LastIndexByte(string(data[from:to]), '\n'); k > 0 { // corta entre líneas
			to = from + k + 1
		}
	}
	if from == to {
		t.line("No hay nada que enseñar: el parche está vacío o ya se leyó entero.")
		return t.finish(), nil
	}
	// Sin sangrar ni recortar: el parche se tiene que poder aplicar tal cual.
	body := string(data[from:to])
	if !t.raw {
		clean, removed := md.CopyableText(body)
		body, t.removed = clean, t.removed || removed
	}
	t.open()
	t.line("%s", strings.TrimSuffix(body, "\n"))
	t.close()
	if to < len(data) {
		t.line("Hay más: sigue con offset=%d.", to)
	}
	return t.finish(), nil
}
