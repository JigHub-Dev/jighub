package mcpsrv

// Buscar y reemplazar en un proyecto. Todo lo decide /api/v1 (internal/api/reemplazar.go).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type replaceTextInput struct {
	Project      string   `json:"project" jsonschema:"org/proyecto"`
	Find         string   `json:"find" jsonschema:"lo que se busca, de una línea; tal cual salvo que mode diga otra cosa"`
	Mode         string   `json:"mode,omitempty" jsonschema:"wildcard (* dentro de una línea) o regex; con ellos with admite $1…$9"`
	With         string   `json:"with" jsonschema:"texto nuevo; vacío lo quita"`
	IgnoreCase   bool     `json:"ignore_case,omitempty" jsonschema:"sin distinguir mayúsculas"`
	Word         bool     `json:"word,omitempty" jsonschema:"solo como palabra entera"`
	Paths        []string `json:"paths,omitempty" jsonschema:"solo estas rutas: src/**, *.go, docs/"`
	Exclude      []string `json:"exclude,omitempty" jsonschema:"rutas que se dejan"`
	Files        []string `json:"files,omitempty" jsonschema:"solo estas rutas exactas, elegidas de la vista previa"`
	Apply        bool     `json:"apply,omitempty" jsonschema:"escribirlo; sin él solo se mira"`
	Base         uint64   `json:"base,omitempty" jsonschema:"el @N de la vista previa; obligatorio con apply"`
	Motive       string   `json:"motive,omitempty" jsonschema:"por qué, en una línea"`
	Propose      bool     `json:"propose,omitempty" jsonschema:"dejarlo como propuesta aunque puedas entrar"`
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas que parecen guardar secretos y la persona confirmó"`
	textInput
}

// replaceShown es cuánto diff se enseña en una vista previa.
const replaceShown = 12_000

func registerReplace(srv *mcp.Server, s *session) {
	registerReplaceMany(srv, s) // reemplazar_lote.go
	add(srv, "replace_text", "Buscar y reemplazar en un proyecto", "Reemplaza un texto en todo un proyecto como un solo cambio. Primero llámala sin apply: dice qué archivos y líneas cambiarían y el @N. Luego repite con apply=true y base=ese @N; si algo se movió, no escribe. Sin permiso de entrar, o con propose, queda como propuesta.", false, s.replaceText)
}

func (s *session) replaceText(ctx context.Context, in replaceTextInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Find == "" {
		return "", errors.New("falta «find», el texto que buscar")
	}
	if in.Apply {
		return s.replaceApply(ctx, base, in)
	}
	q := url.Values{"find": {in.Find}, "with": {in.With}}
	if in.Mode != "" {
		q.Set("mode", in.Mode)
	}
	if in.IgnoreCase {
		q.Set("ignore_case", "true")
	}
	if in.Word {
		q.Set("word", "true")
	}
	if in.Propose {
		q.Set("propose", "true")
	}
	if in.Base > 0 {
		q.Set("base_tx", strconv.FormatUint(in.Base, 10))
	}
	q["path"], q["exclude"], q["file"] = in.Paths, in.Exclude, in.Files
	var out struct {
		BaseTx  uint64 `json:"base_tx"`
		Matches int    `json:"matches"`
		Files   []struct {
			Path    string `json:"path"`
			Matches int    `json:"matches"`
			Diff    string `json:"diff"`
			Secret  string `json:"secret"`
		} `json:"files"`
		Skipped []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
		} `json:"skipped"`
		MoreSkipped int    `json:"more_skipped"`
		Incomplete  string `json:"incomplete"`
		AsProposal  bool   `json:"as_proposal"`
	}
	if err := s.get(ctx, base+"/replace?"+q.Encode(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line(s.dice("No se escribió nada. En %s @%d cambiarían %d coincidencias en %d archivos."), in.Project, out.BaseTx, out.Matches, len(out.Files))
	if out.Incomplete != "" {
		t.line(s.dice("INCOMPLETO, así no se puede aplicar: %s"), oneLine(out.Incomplete, 400))
	}
	// Las rutas y el diff son contenido del repositorio: texto ajeno.
	if len(out.Files)+len(out.Skipped) > 0 {
		t.foreign(func() {
			for _, f := range out.Files {
				l := fmt.Sprintf("%s (%d)", t.path(f.Path), f.Matches)
				if f.Secret != "" {
					l += " · parece guardar un secreto (" + t.inline(f.Secret, 100) + "): pide allow_secrets"
				}
				t.line("%s", l)
			}
			for _, x := range out.Skipped {
				t.line(s.dice("no cambia %s: %s"), t.path(x.Path), t.inline(x.Why, 300))
			}
			shown := 0
			for _, f := range out.Files {
				if f.Diff == "" {
					continue
				}
				if shown+len(f.Diff) > replaceShown {
					t.line("%s", s.dice("\n(Hay más diffs: pide la vista previa con files o paths.)"))
					break
				}
				shown += len(f.Diff)
				t.line("\n--- %s", t.path(f.Path))
				t.code(f.Diff, replaceShown)
			}
		})
	}
	if out.MoreSkipped > 0 {
		t.line(s.dice("y %d más que tampoco se cambian"), out.MoreSkipped)
	}
	if len(out.Files) > 0 && out.Incomplete == "" {
		next := fmt.Sprintf("\nPara escribirlo: apply=true y base=%d.", out.BaseTx)
		if out.AsProposal {
			next += " Quedará como propuesta."
		}
		t.line("%s", next)
	}
	return t.finish(), nil
}

func (s *session) replaceApply(ctx context.Context, base string, in replaceTextInput) (string, error) {
	if in.Base == 0 {
		return "", errors.New("con apply va «base», el @N de la vista previa (llama primero sin apply)")
	}
	body := map[string]any{"base_tx": in.Base, "find": in.Find, "with": in.With}
	if in.Mode != "" {
		body["mode"] = in.Mode
	}
	if in.IgnoreCase {
		body["ignore_case"] = true
	}
	if in.Word {
		body["word"] = true
	}
	if in.Propose {
		body["propose"] = true
	}
	if len(in.Paths) > 0 {
		body["paths"] = in.Paths
	}
	if len(in.Exclude) > 0 {
		body["exclude"] = in.Exclude
	}
	if len(in.Files) > 0 {
		body["files"] = in.Files
	}
	if in.Motive != "" {
		body["motive"] = in.Motive
	}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	var out struct {
		Tx       uint64 `json:"tx"`
		Files    int    `json:"files"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		writeNotices
	}
	if err := s.post(ctx, base+"/replace", body, &out); err != nil {
		return "", writeFailure(ctx, err)
	}
	switch {
	case out.Proposal > 0:
		return out.after(ctx, fmt.Sprintf("No entró al tronco: quedó como propuesta %s#%d (%d archivos).\n%s", in.Project, out.Proposal, out.Files, proposalFollow(out.Proposal))), nil
	case out.Pending:
		return out.after(ctx, strings.TrimSpace(fmt.Sprintf("No entró todavía: espera la aprobación %s. %s", oneLine(out.Approval, 40), oneLine(out.Next, 800)))), nil
	}
	return out.after(ctx, fmt.Sprintf("Hecho en %s @%d: %d archivos.", in.Project, out.Tx, out.Files)), nil
}
