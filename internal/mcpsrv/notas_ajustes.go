package mcpsrv

// Cómo se agrupan las notas generadas de las versiones: GET y PUT …/release-note-settings. Quién puede lo decide la API.

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noteSection struct {
	Title  string   `json:"title" jsonschema:"título de la sección"`
	Labels []string `json:"labels" jsonschema:"etiquetas que llevan un cambio a ella"`
}

type noteSettingsInput struct {
	textInput
	Project  string        `json:"project" jsonschema:"org/proyecto"`
	Sections []noteSection `json:"sections,omitempty" jsonschema:"todas las secciones, en orden: sustituyen las que hay"`
	Exclude  []string      `json:"exclude,omitempty" jsonschema:"etiquetas que dejan un cambio fuera de las notas; una lista vacía, ninguna"`
	Reset    bool          `json:"reset,omitempty" jsonschema:"volver a los ajustes de fábrica"`
	ETag     string        `json:"etag,omitempty" jsonschema:"al cambiar: el etag que dio al leer; si los ajustes ya son otros, no se escribe"`
}

type noteSettingsOut struct {
	Sections []noteSection `json:"sections"`
	Exclude  []string      `json:"exclude"`
	Default  bool          `json:"default"`
}

func registerReleaseNoteSettings(srv *mcp.Server, s *session) {
	add(srv, "release_note_settings", "Cómo se agrupan las notas de versión", "Secciones y etiquetas excluidas de las notas generadas; reset las de fábrica. Cambiar pide project.settings.", false, s.releaseNoteSettings)
}

func (s *session) releaseNoteSettings(ctx context.Context, in noteSettingsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/release-note-settings"
	change := in.Sections != nil || in.Exclude != nil
	if in.Reset && change {
		return "", errors.New("«reset» va solo")
	}
	var d noteSettingsOut
	read, reread := "", "release_note_settings sin cambios"
	switch {
	case in.Reset:
		err = staleError(s.call(ifMatch(ctx, in.ETag), http.MethodPut, path, map[string]any{"sections": []noteSection{}, "exclude": []string{}}, &d), reread)
	case change:
		// La API cambia las dos listas a la vez: lo que no se manda se lee y se deja como está.
		var now noteSettingsOut
		// Lo que se manda sale de esta lectura: sin etag de quien llama, la condición es la de ella.
		mark, err := s.getTagged(ctx, path, &now)
		if err != nil {
			return "", err
		}
		sections, exclude := in.Sections, in.Exclude
		if sections == nil && !now.Default { // las de fábrica se quedan de fábrica: se mandan vacías
			sections = now.Sections
		}
		if exclude == nil {
			exclude = now.Exclude
		}
		if sections == nil {
			sections = []noteSection{}
		}
		if exclude == nil {
			exclude = []string{}
		}
		err = staleError(s.call(ifMatch(ctx, cmp.Or(in.ETag, mark)), http.MethodPut, path, map[string]any{"sections": sections, "exclude": exclude}, &d), reread)
		if err != nil {
			return "", err
		}
	default:
		read, err = s.getTagged(ctx, path, &d)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if read != "" {
		t.line("etag: %s", read)
	}
	if d.Default {
		t.line("%s", s.dice("Secciones de fábrica:"))
	} else {
		t.line("%s", s.dice("Secciones:"))
	}
	t.open()
	for _, x := range d.Sections {
		t.line("- %s: %s", t.inline(x.Title, 200), t.inline(strings.Join(x.Labels, ", "), 500))
	}
	if len(d.Exclude) > 0 {
		t.line(s.dice("Fuera de las notas: %s"), t.inline(strings.Join(d.Exclude, ", "), 1000))
	}
	t.close()
	return t.finish(), nil
}
