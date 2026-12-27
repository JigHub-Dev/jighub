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
	"jighub/internal/textos"
)

// FormatMotive es el motivo con el que entra la lista.
func FormatMotive(tx uint64, on bool) string {
	if on {
		return "Marcar " + atTx(tx) + " como cambio de solo formato" // idioma: no (motivo que se guarda en jig)
	}
	return "Quitar " + atTx(tx) + " de los cambios de solo formato" // idioma: no (motivo que se guarda en jig)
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
		return Change{}, refuseSaid(http.StatusNotFound, "not_found", says1(textos.RevisionUnionFormatoNoExiste, atTx(tip)))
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
		return Change{}, refuseSaid(http.StatusConflict, "already_listed", says1(textos.RevisionUnionFormatoYaEsta, atTx(tx)))
	case !changed:
		return Change{}, refuseSaid(http.StatusConflict, "not_listed", says1(textos.RevisionUnionFormatoNoEsta, atTx(tx)))
	case len(next) > blame.MaxIgnoreBytes:
		return Change{}, refuseSaid(http.StatusUnprocessableEntity, "too_large", says1(textos.RevisionUnionFormatoLlena, blame.IgnoreFile))
	}
	return Change{Path: blame.IgnoreFile, Content: next}, nil
}
