package escritura

// Apuntar un cambio en la lista de «solo formato» (blame.IgnoreFile) o quitarlo, para no escribir la lista a mano
// (docs/diseno/AUTORIA-SIN-FORMATO.md). Aquí se calcula el archivo; entra como cualquier otro envío.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/blame"
	"jighub/internal/jigd"
)

// FormatMotive es el motivo con el que entra la lista.
func FormatMotive(tx uint64, on bool) string {
	if on {
		return "Marcar " + atTx(tx) + " como cambio de solo formato"
	}
	return "Quitar " + atTx(tx) + " de los cambios de solo formato"
}

// listedTx es el @N de una línea de la lista (0 si no tiene), como lo lee blame.ParseIgnore.
func listedTx(line string) uint64 {
	line, _, _ = strings.Cut(line, "#")
	f := strings.Fields(line)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimPrefix(f[0], "@"), 10, 64)
	return n
}

// markList devuelve la lista con @tx puesto (on) o quitado; false si ya estaba así. Lo demás queda como estaba.
func markList(data []byte, tx uint64, on bool) ([]byte, bool) {
	lines := strings.SplitAfter(string(data), "\n")
	var b strings.Builder
	found := false
	for _, l := range lines {
		if listedTx(l) == tx {
			found = true
			if !on {
				continue
			}
		}
		b.WriteString(l)
	}
	if on == found {
		return data, false
	}
	if on {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(atTx(tx) + "\n")
	}
	return []byte(b.String()), true
}

// FormatList es el cambio a la lista, escrito sobre @tip, que apunta (o quita) @tx. Lo que no se puede es un *Refusal.
func FormatList(ctx context.Context, jd History, project string, tip, tx uint64, on bool) (Change, error) {
	if tx == 0 || tx > tip {
		return Change{}, refuse(http.StatusNotFound, "not_found", "Ese cambio no existe: el tronco va en %s.", atTx(tip))
	}
	data, _, err := jd.ReadFile(ctx, project, tip, blame.IgnoreFile, blame.MaxIgnoreBytes)
	switch {
	case jigd.IsNotFound(err):
		data = nil
	case err != nil:
		return Change{}, err
	}
	next, changed := markList(data, tx, on)
	switch {
	case !changed && on:
		return Change{}, refuse(http.StatusConflict, "already_listed", "%s ya está en la lista de solo formato.", atTx(tx))
	case !changed:
		return Change{}, refuse(http.StatusConflict, "not_listed", "%s no está en la lista de solo formato.", atTx(tx))
	case len(next) > blame.MaxIgnoreBytes:
		return Change{}, refuse(http.StatusUnprocessableEntity, "too_large", "La lista %s ya no admite más: quita líneas viejas.", blame.IgnoreFile)
	}
	return Change{Path: blame.IgnoreFile, Content: next}, nil
}
