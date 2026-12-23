package mcpsrv

// stale_docs: la documentación que nombra archivos cambiados después de escribirla. Es GET …/stale-docs, con sus permisos.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type staleDocsInput struct {
	textInput
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Since     uint64 `json:"since,omitempty" jsonschema:"solo cambios posteriores a este @N; para lo que dejó atrás tu cambio @N, N-1"`
	restInput        // corte.go
}

func registerStaleDocs(srv *mcp.Server, s *session) {
	add(srv, "stale_docs", "Documentación que quedó atrás", "Páginas de la wiki y .md del repositorio que nombran archivos cambiados o borrados después de escribirlos. Úsala tras entrar un cambio. Es una pista: compruébalo leyendo.", true, s.staleDocs)
}

func (s *session) staleDocs(ctx context.Context, in staleDocsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/stale-docs"
	if in.Since > 0 {
		path += "?since=" + strconv.FormatUint(in.Since, 10)
	}
	var d struct {
		Tx    uint64 `json:"tx"`
		Stale []struct {
			Kind      string `json:"kind"`
			Page      string `json:"page"`
			Path      string `json:"path"`
			UpdatedTx uint64 `json:"updated_tx"`
			UpdatedAt string `json:"updated_at"`
			Changed   []struct {
				Path    string `json:"path"`
				Tx      uint64 `json:"tx"`
				Deleted bool   `json:"deleted"`
			} `json:"changed"`
			More int `json:"more"`
		} `json:"stale"`
		Pages      int  `json:"pages"`
		PagesTotal int  `json:"pages_total"`
		Files      int  `json:"files"`
		FilesTotal int  `json:"files_total"`
		Truncated  bool `json:"truncated"`
		Unread     bool `json:"unread"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Stale) == 0 {
		t.line("En @%d nada de lo mirado nombra archivos cambiados después (%d páginas de wiki y %d archivos .md).", d.Tx, d.Pages, d.Files)
	} else {
		t.line("En @%d, documentación que nombra archivos cambiados después (mirado: %d páginas de wiki y %d .md):", d.Tx, d.Pages, d.Files)
		t.open()
		wiki, file := false, false
		for _, x := range d.Stale {
			if x.Kind == "wiki" {
				wiki = true
				t.line("- wiki %s (guardada el %s):", t.path(x.Page), t.inline(x.UpdatedAt, 10))
			} else {
				file = true
				t.line("- %s (escrito en @%d):", t.path(x.Path), x.UpdatedTx)
			}
			for _, c := range x.Changed {
				gone := ""
				if c.Deleted {
					gone = " (borrado o movido)"
				}
				t.line("    %s @%d%s", t.path(c.Path), c.Tx, gone)
			}
			if x.More > 0 {
				t.line("    y %d rutas más", x.More)
			}
		}
		t.close()
		if wiki {
			t.line("Una página: wiki_read con raw=true y page; se corrige con wiki_write y edits.")
		}
		if file {
			t.line("Un archivo: read_file; se corrige con write_files y edits. Qué cambió en una ruta: compare_changes o get_change_patch con su @N.")
		}
	}
	if d.Truncated {
		t.line("Quedó sin mirar o sin dar una parte (topes: 8 MiB de wiki, 300 archivos o 4 MiB de .md, 100 documentos): con since=@N se acota lo que sale.")
	}
	if d.Unread {
		t.line("Algún archivo no se pudo leer ahora: vuelve a intentarlo.")
	}
	return t.finish(), nil
}
