package issues

// La nota de cierre de un incidente pasa a las notas del enjambre (docs/diseno/NOTAS-DEL-ENJAMBRE.md): quien escribe sobre un
// incidente ya cerrado cuenta qué pasó, y eso es lo que le sirve al siguiente. Solo la primera de cada incidente y solo si
// alguien la escribe: jighub no inventa ninguna.

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/conv"
	"jighub/internal/jigd"
)

// KeepIncidentClosingNote deja en las notas del proyecto lo que w escribió en un incidente cerrado, en una línea recortada,
// con su firma y la caducidad de siempre, salvo que ese incidente ya dejara una. Quien llama comprobó que el incidente está
// cerrado y que w puede escribir notas (miembro con project.land). kept dice si quedó. El tronco del incidente es el de ctx
// (jigd.WithTrunk): cada tronco numera los suyos y la línea lo dice.
func (s *Service) KeepIncidentClosingNote(ctx context.Context, p conv.Project, w SwarmWriter, incident int64, body string) (kept bool, err error) {
	prefix := "Cierre del incidente #" + strconv.FormatInt(incident, 10)
	if trunk := jigd.TrunkOf(ctx); trunk != "" {
		prefix += " del tronco " + trunk
	}
	prefix += ": "
	line, _ := VisibleLine(body)
	if line == "" {
		return false, nil
	}
	before, err := s.SwarmNotes(ctx, p, SwarmNoteFilter{Search: prefix, All: true})
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(before, func(n SwarmNote) bool { return strings.HasPrefix(n.Text, prefix) }) {
		return false, nil
	}
	// Con margen: al guardarla se vuelve a limpiar.
	if room := SwarmNoteMaxText - 10 - utf8.RuneCountInString(prefix); utf8.RuneCountInString(line) > room {
		line = string([]rune(line)[:room]) + "…"
	}
	_, kept, err = s.AddSwarmNote(ctx, p, w, SwarmNoteInput{Text: prefix + line})
	return kept, err
}
