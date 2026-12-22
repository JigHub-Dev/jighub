package api

import (
	"context"
	"errors"
	"path"
	"strings"

	"jighub/internal/issues"
	"jighub/internal/md"
)

// El texto de otra persona sale tal cual. `hidden_text` avisa de que lleva algo que la web no enseña (un comentario HTML, un
// carácter invisible), donde puede ir escondida una orden para un agente. /mcp entrega por defecto solo lo visible.

// hiddenMarkdown compara el markdown con el HTML que pinta la web.
func hiddenMarkdown(raw, page string) bool { return issues.HiddenInPage(raw, page) }

// hiddenMarkdownText es hiddenMarkdown para quien solo tiene el markdown. Sin poder pintarlo, avisa.
func hiddenMarkdownText(ctx context.Context, raw string) bool {
	return issues.HiddenInMarkdown(ctx, raw)
}

// hiddenLines es la comprobación de los títulos y demás textos que la web enseña sin formato.
func hiddenLines(texts ...string) bool {
	for _, s := range texts {
		if _, removed := issues.VisibleLine(s); removed {
			return true
		}
	}
	return false
}

// hiddenDocument es la de un README o unas notas de versión, que la web pinta con su HTML. Sin poder pintarlo, avisa.
func hiddenDocument(ctx context.Context, raw string) bool {
	if raw == "" {
		return false
	}
	page, err := md.RenderReadme([]byte(raw), md.HTMLOptions{Ctx: ctx})
	if err != nil && !errors.Is(err, md.ErrNoColor) {
		page = ""
	}
	return issues.HiddenInDocument(raw, page)
}

// hiddenReadme solo mira los README: el resto de los archivos es código, que la web enseña entero.
func hiddenReadme(ctx context.Context, file string, data []byte) bool {
	name := strings.ToLower(path.Base(file))
	if !strings.HasPrefix(name, "readme") {
		return false
	}
	switch path.Ext(name) {
	case ".md", ".markdown":
		return hiddenDocument(ctx, string(data))
	}
	_, removed := md.CopyableText(string(data))
	return removed
}
