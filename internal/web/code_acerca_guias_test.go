package web

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"testing"
)

func TestGuiasDeAgentes(t *testing.T) {
	got := guiasDeAgentes([]vcodigo.Entry{
		{Name: "AGENTS.md", Path: "AGENTS.md"},
		{Name: "claude.md", Path: "claude.md"},
		{Name: "README.md", Path: "README.md"},
		{Name: "GEMINI.md", Path: "GEMINI.md", Symlink: true},
		{Name: "agents.md", Path: "agents.md", Dir: true},
	}, vbase.CodeLinks{Base: "/a/b", Tx: 3, AtTip: true})
	if len(got) != 2 || got[0].Nombre != "AGENTS.md" || got[1].Nombre != "claude.md" || got[0].Href == "" {
		t.Fatalf("%+v", got)
	}
}
