package mcpsrv

// Archivos vistos de una propuesta o de un @N: GET y PUT …/proposals/{n}/viewed y …/changes/{tx}/viewed. Sirven para que un
// agente que revisa por partes sepa qué le falta por leer, también después de una versión nueva.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type viewedFilesInput struct {
	textInput
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Number    int    `json:"number,omitempty" jsonschema:"número de la propuesta"`
	Change    uint64 `json:"change,omitempty" jsonschema:"en vez de number, los archivos de un cambio @N del tronco"`
	Mine      bool   `json:"mine,omitempty" jsonschema:"solo los archivos de los que respondes según CODEOWNERS"`
	restInput        // corte.go
}

type markViewedInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Number  int      `json:"number,omitempty" jsonschema:"número de la propuesta"`
	Change  uint64   `json:"change,omitempty" jsonschema:"en vez de number, un cambio @N del tronco"`
	Paths   []string `json:"paths,omitempty" jsonschema:"archivos a marcar"`
	All     bool     `json:"all,omitempty" jsonschema:"todos los de la versión, sin nombrarlos"`
	Viewed  *bool    `json:"viewed,omitempty" jsonschema:"false los desmarca; sin mandarlo, se marcan"`
	Version int      `json:"version,omitempty" jsonschema:"la versión que leíste; sin mandarla, la actual"`
}

type viewedFilesOut struct {
	Version int `json:"version"`
	Viewed  int `json:"viewed"`
	Total   int `json:"total"`
	Files   []struct {
		Path   string `json:"path"`
		Viewed bool   `json:"viewed"`
	} `json:"files"`
}

func registerViewedFiles(srv *mcp.Server, s *session) {
	add(srv, "list_viewed_files", "Archivos que ya viste", "Archivos de una propuesta o @N y cuáles marcaste vistos; mine, los de CODEOWNERS tuyos.", true, s.listViewedFiles)
	add(srv, "mark_files_viewed", "Marcar archivos como vistos", "Marca o desmarca como vistos archivos de una propuesta (number) o de un cambio @N (change). Es solo tuyo: no avisa a nadie ni cuenta como revisión. Pide project.comment.", false, s.markFilesViewed)
}

// viewedTarget es la propuesta o el @N de los que se miran los archivos (uno de los dos).
func viewedTarget(project string, number int, change uint64) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	switch {
	case number > 0 && change > 0:
		return "", errors.New("di «number» (una propuesta) o «change» (un @N), no los dos")
	case change > 0:
		return base + "/changes/" + strconv.FormatUint(change, 10), nil
	case number > 0:
		return base + "/proposals/" + strconv.Itoa(number), nil
	}
	return "", errors.New("falta «number», la propuesta, o «change», el @N")
}

// viewedCount es la primera línea: de un @N no hay versión.
func viewedCount(change uint64, d viewedFilesOut) string {
	of := "Versión " + strconv.Itoa(d.Version)
	if change > 0 {
		of = "@" + strconv.FormatUint(change, 10)
	}
	return of + ": vistos " + strconv.Itoa(d.Viewed) + " de " + strconv.Itoa(d.Total) + " archivos."
}

func (s *session) listViewedFiles(ctx context.Context, in viewedFilesInput) (string, error) {
	path, err := viewedTarget(in.Project, in.Number, in.Change)
	if err != nil {
		return "", err
	}
	var d viewedFilesOut
	if err := s.get(ctx, path+"/viewed", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.Mine {
		var owned struct {
			Codeowners bool     `json:"has_codeowners"`
			Files      []string `json:"files"`
		}
		if err := s.get(ctx, path+"/my-files", &owned); err != nil {
			return "", err
		}
		if !owned.Codeowners {
			t.line("El proyecto no tiene CODEOWNERS.")
			return t.finish(), nil
		}
		t.line("Según CODEOWNERS respondes de %d archivos; salen solo esos.", len(owned.Files))
		kept := d.Files[:0]
		for _, f := range d.Files {
			if slices.Contains(owned.Files, f.Path) {
				kept = append(kept, f)
			}
		}
		d.Files = kept
	}
	t.line("%s", viewedCount(in.Change, d))
	if len(d.Files) > 0 {
		t.open()
		for _, f := range d.Files {
			mark := "sin ver"
			if f.Viewed {
				mark = "visto"
			}
			t.line("- %s: %s", mark, t.path(f.Path))
		}
	}
	return t.finish(), nil
}

func (s *session) markFilesViewed(ctx context.Context, in markViewedInput) (string, error) {
	path, err := viewedTarget(in.Project, in.Number, in.Change)
	if err != nil {
		return "", err
	}
	if len(in.Paths) == 0 && !in.All {
		return "", errors.New("manda «paths» o «all»")
	}
	body := map[string]any{"all": in.All}
	if in.Change == 0 {
		body["version"] = in.Version
	}
	if len(in.Paths) > 0 {
		body["paths"] = in.Paths
	}
	if in.Viewed != nil {
		body["viewed"] = *in.Viewed
	}
	var d viewedFilesOut
	if err := s.call(ctx, http.MethodPut, path+"/viewed", body, &d); err != nil {
		return "", err
	}
	return viewedCount(in.Change, d), nil
}
