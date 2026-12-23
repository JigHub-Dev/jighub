package mcpsrv

// «Avisarme» en MCP: ver y cambiar qué versiones y marcadores móviles avisan a la persona del token. Los reportes de seguridad
// no tienen herramienta: un agente no lee un fallo sin publicar.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type watchRef struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

type watchSetInput struct {
	Project  string   `json:"project" jsonschema:"org/proyecto"`
	Releases bool     `json:"releases" jsonschema:"avisar de las versiones nuevas"`
	Markers  []string `json:"markers,omitempty" jsonschema:"marcadores móviles que avisan al moverse o borrarse, o patrones como entorno-* (también al crearse uno que encaje); deja exactamente estos"`
}

type watchState struct {
	Releases bool `json:"releases"`
	Markers  []struct {
		Name     string `json:"name"`
		Tx       uint64 `json:"tx"`
		Watching bool   `json:"watching"`
	} `json:"markers"`
}

func registerReleaseWatch(srv *mcp.Server, s *session) {
	registerReleaseWatchList(srv, s)   // vigilancias.go
	registerMyCodeWatches(srv, s)      // avisos_codigo_mios.go
	registerFirstContributions(srv, s) // primeras.go
	add(srv, "release_watch", "Ver mis avisos de versiones", "Si te avisan de las versiones nuevas de un proyecto, qué marcadores móviles hay y cuáles vigilas.", true, s.releaseWatch)
	add(srv, "set_release_watch", "Cambiar mis avisos de versiones", "Deja exactamente lo que mandes: versiones nuevas sí o no, y los marcadores móviles o patrones (entorno-*) que avisan. Para seguir uno más, manda también los que ya vigilas. Pide project.comment.", false, s.setReleaseWatch)
}

func watchText(project string, st watchState) string {
	t := &text{}
	if st.Releases {
		t.line("%s: te avisan de las versiones nuevas.", project)
	} else {
		t.line("%s: no te avisan de las versiones nuevas.", project)
	}
	if len(st.Markers) == 0 {
		t.line("No hay marcadores móviles.")
	}
	for _, m := range st.Markers {
		on := ""
		if m.Watching {
			on = " (vigilado)"
		}
		if m.Tx == 0 { // un patrón, o uno que ya no está
			t.line("- %s%s", t.inline(m.Name, 120), on)
			continue
		}
		t.line("- %s en @%d%s", t.inline(m.Name, 120), m.Tx, on)
	}
	return t.finish()
}

func (s *session) releaseWatch(ctx context.Context, in watchRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var st watchState
	if err := s.get(ctx, base+"/release-watch", &st); err != nil {
		return "", err
	}
	return watchText(in.Project, st), nil
}

func (s *session) setReleaseWatch(ctx context.Context, in watchSetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	markers := in.Markers
	if markers == nil {
		markers = []string{}
	}
	var st watchState
	if err := s.call(ctx, http.MethodPut, base+"/release-watch", map[string]any{"releases": in.Releases, "markers": markers}, &st); err != nil {
		return "", err
	}
	return watchText(in.Project, st), nil
}
