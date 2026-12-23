package api

// `ignore_space=true` y `context=` en los diffs que se leen (el de un @N, comparar dos puntos y el de una propuesta), para que
// quien revisa gaste menos. Lo recortado es para leer, no para aplicar; no cambia qué se marca como visto ni lo que se aprueba.

import (
	"net/http"
	"strconv"

	"jighub/internal/difftext"
	"jighub/internal/proposals"
)

var (
	pIgnoreSpace = Param{Name: "ignore_space", In: "query", Type: "boolean", Desc: "`true`: lo que solo difiere en espacios sale como sin cambios (`git diff -w`); `hidden_lines` dice cuántas líneas y `space_only` marca lo que no tiene más cambios, que va sin diff. El resultado es para leer, no para aplicar."}
	pContext     = Param{Name: "context", In: "query", Type: "integer", Desc: "Líneas sin cambios alrededor de cada cambio, de 0 a 3 (sin él, 3). El resultado es para leer, no para aplicar."}
)

type diffTrim struct {
	space   bool
	context int
}

// trimOf lee cómo pide el diff quien llama; con falso ya contestó.
func trimOf(w http.ResponseWriter, r *http.Request) (diffTrim, bool) {
	t := diffTrim{space: r.URL.Query().Get("ignore_space") == "true", context: difftext.FullContext}
	if raw := r.URL.Query().Get("context"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > difftext.FullContext {
			fail(w, http.StatusBadRequest, "invalid_request", "context es un número de 0 a 3.")
			return t, false
		}
		t.context = n
	}
	return t, true
}

// file recorta el diff de un archivo. only: tenía cambios y todos eran de espacios.
func (t diffTrim) file(diff string) (out string, hidden int, only bool) {
	out, hidden = difftext.Trim(diff, t.space, t.context)
	return out, hidden, hidden > 0 && out == ""
}

// apply recorta los diffs de una respuesta.
func (t diffTrim) apply(out *diffJSON) {
	for i := range out.Files {
		f := &out.Files[i]
		f.Diff, f.HiddenLines, f.SpaceOnly = t.file(f.Diff)
		out.HiddenLines += f.HiddenLines
	}
}

// patch es proposals.Patch con cada archivo recortado; el que solo cambió en espacios se lista diciéndolo, sin diff.
func (t diffTrim) patch(cs []proposals.Change) (body []byte, hidden int, spaceOnly []string, err error) {
	if !t.space && t.context == difftext.FullContext {
		body, err = proposals.Patch(cs)
		return body, 0, nil, err
	}
	for _, c := range cs {
		diff, n, only := t.file(c.Diff)
		c.Diff = diff
		if only { // sin esto, un diff vacío se escribiría como un archivo que no se pudo comparar
			c.DiffOmitted = true
		}
		one, err := proposals.Patch([]proposals.Change{c})
		if err != nil {
			return nil, 0, nil, err
		}
		body = append(body, one...)
		if only {
			body = append(body, "# jighub: solo cambió en espacios: sin diff.\n"...)
			spaceOnly = append(spaceOnly, c.Path)
		}
		hidden += n
	}
	return body, hidden, spaceOnly, nil
}
