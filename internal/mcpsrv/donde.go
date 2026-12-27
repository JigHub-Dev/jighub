package mcpsrv

// where_is_change: dónde está ya un @N de principal, como `jh cambio donde`. change_missing: qué le falta, como
// `jh cambio falta`. Lo decide /api/v1.

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/declarado"
	"jighub/internal/enclaro"
)

type shippedInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N de principal"`
	textInput
}

type shippedIn struct {
	Tag string `json:"tag"`
}

func registerShipped(srv *mcp.Server, s *session) {
	add(srv, "where_is_change", "Dónde está ya un cambio", "De un @N de principal: desde qué versión publicada va incluido, qué troncos de versión lo tienen y, a miembros, en qué entornos está. Para saber si un arreglo ya llegó a quien lo necesita.", true, s.whereIsChange)
	registerWeakened(srv, s) // pruebas_debilitadas.go
	add(srv, "change_missing", "Qué le falta a un cambio", "De un @N entrado, qué falta: verificación, comprobaciones, reparos, hilos, revisiones y entornos. Úsala tras entrar.", true, s.changeMissing)
}

func (s *session) changeMissing(ctx context.Context, in shippedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("«change» es el N del cambio @N")
	}
	var d struct {
		Verification string `json:"verification"`
		Reviewed     bool   `json:"reviewed"`
		Release      string `json:"release"`
		Environments []struct {
			Environment string `json:"environment"`
			Has         bool   `json:"has"`
		} `json:"environments"`
		Missing          []string `json:"missing"`
		Incomplete       []string `json:"incomplete"`
		declarado.Campos          // solo en un cambio subido con jig
	}
	n := strconv.FormatUint(in.Change, 10)
	if err := s.get(ctx, base+"/changes/"+n+"/missing", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("@%s: %s, %s.", n, t.inline(enclaro.Verificacion(d.Verification), 40), map[bool]string{true: "revisado por una persona", false: "sin visto bueno de una persona (no bloquea)"}[d.Reviewed])
	if d.Verification == "declared" {
		t.line("Declarado: %s. Este servidor no lo ha probado.", declarado.Aviso)
	}
	if f := d.Faltan(); len(f) > 0 {
		t.line("Del origen falta: %s.", strings.Join(f, ", "))
	}
	t.open() // nombres de comprobaciones, cuentas, versiones y entornos
	if d.Release != "" {
		t.line("Primera versión que lo incluye: %s", t.inline(d.Release, 100))
	}
	for _, e := range d.Environments {
		if e.Has {
			t.line("Desplegado en %s", t.inline(e.Environment, 80))
		}
	}
	for _, m := range d.Missing {
		t.line("- %s", t.inline(m, 600))
	}
	t.close()
	if len(d.Missing) == 0 {
		t.line("Nada pendiente.")
	}
	if d.Verification == "reverted" {
		t.line("Por qué se revirtió, con el registro: why_red con change=%s.", n)
	}
	if len(d.Incomplete) > 0 {
		t.line("No se pudo leer: %s.", t.inline(strings.Join(d.Incomplete, ", "), 300))
	}
	return t.finish(), nil
}

func (s *session) whereIsChange(ctx context.Context, in shippedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("«change» es el N del cambio @N")
	}
	var d struct {
		Reverted bool       `json:"reverted"`
		First    *shippedIn `json:"first"`
		Stable   *shippedIn `json:"stable"`
		Trunks   []struct {
			Trunk    string `json:"trunk"`
			Has      bool   `json:"has"`
			As       uint64 `json:"as"`
			BornFrom uint64 `json:"born_from"`
			CameFrom bool   `json:"came_from"`
		} `json:"trunks"`
		Environments []struct {
			Environment string `json:"environment"`
			Reverted    bool   `json:"reverted"`
			StillOn     bool   `json:"still_on"`
		} `json:"environments"`
		Incomplete bool `json:"incomplete"`
	}
	n := strconv.FormatUint(in.Change, 10)
	if err := s.get(ctx, base+"/changes/"+n+"/releases", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Reverted {
		t.line("@%s está revertido hoy.", n)
	}
	t.open()
	switch {
	case d.First == nil:
		t.line("Ninguna versión publicada lo incluye todavía.")
	case d.Stable == nil:
		t.line("Desde %s (preliminar).", t.path(d.First.Tag))
	case d.Stable.Tag == d.First.Tag:
		t.line("Desde %s.", t.path(d.First.Tag))
	default:
		t.line("Desde %s (preliminar); estable desde %s.", t.path(d.First.Tag), t.path(d.Stable.Tag))
	}
	for _, v := range d.Trunks {
		how := "no lo tiene (graft_change lo lleva)"
		switch {
		case v.As > 0:
			how = "lo tiene como @" + strconv.FormatUint(v.As, 10)
		case v.CameFrom:
			how = "de ahí llegó a principal"
		case v.BornFrom > 0:
			how = "lo trae desde que nació"
		}
		t.line("Tronco %s: %s.", t.path(v.Trunk), how)
	}
	for _, e := range d.Environments {
		how := "puesto"
		switch {
		case e.Reverted:
			how = "ya con la reversión"
		case e.StillOn:
			how = "revertido en el tronco, pero allí sigue puesto"
		}
		t.line("Entorno %s: %s.", t.path(e.Environment), how)
	}
	t.close()
	if d.Incomplete {
		t.line("No se pudo leer todo: vuelve a mirar en un momento.")
	}
	return t.finish(), nil
}
