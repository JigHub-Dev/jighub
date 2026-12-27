package web

import (
	"net/url"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/web/vistas/vcuentas"
)

// Atajos de /dispositivo para el programa de terminal: cada botón marca casillas que la pantalla ya ofrece, para que no haya
// que buscarlas una a una. No aprueban nada: la persona ve lo marcado, puede cambiarlo y aprueba aparte. Solo llevan lo de
// proponer: nunca entrar al tronco (la sesión no lo acota a un proyecto), aprobar, ajustar ni invitar.
type terminalShortcut struct {
	perms []authz.Action
	all   bool // «Todos los que puedes ver»: el derivado todavía no existe cuando se aprueba
}

var terminalShortcuts = map[string]terminalShortcut{
	vcuentas.ShortcutPropose: {perms: []authz.Action{authz.ProjectComment, authz.ProjectPropose}},
	vcuentas.ShortcutFork:    {perms: []authz.Action{authz.ProjectComment, authz.ProjectPropose, authz.ProjectCreate}, all: true},
}

// markTyped marca el proyecto escrito junto a los atajos, solo entre los que la pantalla ya ofrece; false si no es ninguno.
// Vale «organización/nombre» o la dirección de la página del proyecto.
func markTyped(typed string, options []vcuentas.ProjectOption) bool {
	typed = strings.TrimSpace(typed)
	if u, err := url.Parse(typed); err == nil && u.Host != "" {
		if parts := strings.Split(strings.Trim(u.Path, "/"), "/"); len(parts) > 1 {
			typed = parts[0] + "/" + parts[1]
		}
	}
	typed = strings.Trim(typed, "/")
	i := slices.IndexFunc(options, func(o vcuentas.ProjectOption) bool { return strings.EqualFold(o.Label, typed) })
	if i >= 0 {
		options[i].Checked = true
	}
	return i >= 0
}

// checkedFirst sube lo marcado al principio de la lista, que tiene su propio desplazamiento.
func checkedFirst(options []vcuentas.ProjectOption) {
	slices.SortStableFunc(options, func(a, b vcuentas.ProjectOption) int {
		switch {
		case a.Checked == b.Checked:
			return 0
		case a.Checked:
			return -1
		}
		return 1
	})
}
