package mcpsrv

// El ensayo de `write_files` con patch y dry_run: qué cambiaría el parche. Rutas, zonas y líneas son texto ajeno.

import (
	"strings"

	"jighub/internal/md"
)

// patchPreviewOut es lo que la API contesta a un `dry_run`.
type patchPreviewOut struct {
	DryRun  bool   `json:"dry_run"`
	BaseTx  uint64 `json:"base_tx"`
	Via     string `json:"via"`
	Preview []struct {
		Path    string `json:"path"`
		OldPath string `json:"old_path"`
		Op      string `json:"op"`
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
		Diff    string `json:"diff"`
	} `json:"preview"`
	Conflicts []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	} `json:"conflicts"`
	Zones []string `json:"zones"`
}

func (t *text) patchPreview(v patchPreviewOut) {
	how := "entraría directo al tronco"
	if v.Via != "land" {
		how = "quedaría como propuesta"
	}
	t.line("Ensayo, no se escribió nada: sobre @%d, %d archivo(s); %s. Para aplicarlo repite con base=%d y sin dry_run.", v.BaseTx, len(v.Preview), how, v.BaseTx)
	t.open()
	left := patchPage
	for _, f := range v.Preview {
		name := t.path(f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			name = t.path(f.OldPath) + " -> " + name
		}
		t.line("%s %s (+%d -%d)", t.inline(f.Op, 20), name, f.Added, f.Removed)
		body := f.Diff
		if !t.raw {
			clean, removed := md.CopyableText(body)
			body, t.removed = clean, t.removed || removed
		}
		if body == "" || len(body) > left {
			if body != "" {
				t.line("(el diff no cabe aquí: ya está en tu parche)")
			}
			continue
		}
		left -= len(body)
		t.line("%s", strings.TrimSuffix(body, "\n"))
	}
	for _, c := range v.Conflicts {
		t.line("Choca: %s: %s", t.path(c.Path), t.inline(c.Why, 200))
	}
	if len(v.Zones) > 0 {
		t.line("Quedaría retenido por las zonas protegidas: %s", t.inline(strings.Join(v.Zones, ", "), 300))
	}
	t.close()
}
