package mcpsrv

// project_space y project_space_cleanup: qué ocupa un proyecto (GET …/space) y cuánto liberaría borrar lo antiguo de las
// ejecuciones (GET …/space/cleanup), para quien lo administra. Solo leen: borrar para siempre es de una persona, en la web.

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/quota"
)

type projectSpaceInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerSpaceTools(srv *mcp.Server, s *session) {
	add(srv, "project_space", "Qué ocupa un proyecto", "El disco que gasta un proyecto, desglosado: código, versiones, paquetes, ejecuciones, propuestas y demás. Para quien lo administra.", true, s.projectSpace)
	add(srv, "project_space_cleanup", "Proponer qué borrar para liberar espacio", "Cuánto liberaría borrar las ejecuciones de tareas antiguas, o solo sus archivos. No borra: da el enlace para que lo haga una persona que administra.", true, s.projectSpaceCleanup)
}

func (s *session) projectSpace(ctx context.Context, in projectSpaceInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Total int64 `json:"total_bytes"`
		Parts []struct {
			Key   string `json:"key"`
			Name  string `json:"name"`
			Note  string `json:"note"`
			Bytes int64  `json:"bytes"`
		} `json:"parts"`
		Stale           bool   `json:"stale"`
		CodeNotMeasured bool   `json:"code_not_measured"`
		URL             string `json:"url"`
	}
	if err := s.get(ctx, base+"/space", &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Ocupa %d bytes (%s).", d.Total, quota.Size(d.Total))
	for _, x := range d.Parts {
		t.line("- %s (%s): %s. %s", x.Name, x.Key, quota.Size(x.Bytes), x.Note)
	}
	if d.Stale {
		t.line("jig no contestó: el código es el de la última medida.")
	}
	if d.CodeNotMeasured {
		t.line("El código no se pudo medir y no va en el total.")
	}
	t.line("En la web: %s", d.URL)
	return t.finish(), nil
}

type projectSpaceCleanupInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Days      *int   `json:"days,omitempty" jsonschema:"las pedidas hace más de estos días, de 0 a 365; por omisión 30"`
	FilesOnly bool   `json:"files_only,omitempty" jsonschema:"true: solo sus archivos; el registro se queda"`
}

func (s *session) projectSpaceCleanup(ctx context.Context, in projectSpaceCleanupInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Days != nil {
		q.Set("days", strconv.Itoa(*in.Days))
	}
	if in.FilesOnly {
		q.Set("files_only", "true")
	}
	var d struct {
		Days  int    `json:"days"`
		Runs  int    `json:"runs"`
		Files int    `json:"files"`
		Frees int64  `json:"frees_bytes"`
		Batch int    `json:"batch"`
		URL   string `json:"confirm_url"`
	}
	if err := s.get(ctx, base+"/space/cleanup?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Con más de %d días: %d ejecuciones terminadas y %d archivos; se liberarían %s.", d.Days, d.Runs, d.Files, quota.Size(d.Frees))
	if d.Runs > d.Batch {
		t.line("Se borran de %d en %d.", d.Batch, d.Batch)
	}
	t.line("Nada se ha borrado. Lo decide y lo borra una persona que administra: %s", d.URL)
	return t.finish(), nil
}
