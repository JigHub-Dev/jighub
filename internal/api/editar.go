package api

// `edits` en POST …/commits: cambiar trozos de un archivo sin mandarlo entero. El servidor lo lee en base_tx, aplica los cambios y
// desde ahí es un envío como los demás (mismos permisos, topes, claves y conflictos).

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// commitEdit cambia el texto Old, tal cual, por New.
type commitEdit struct {
	Old string `json:"old"`
	New string `json:"new"`
	All bool   `json:"all,omitempty"` // todas las veces que aparezca; sin él, tiene que aparecer una sola
}

// maxCommitEdits es cuántos cambios de texto admite un envío.
const maxCommitEdits = 200

// editRefusal es por qué un cambio de texto no se puede aplicar.
type editRefusal struct{ code, msg string }

// editPlace es cómo nombrar en un rechazo lo que se está cambiando y cómo volver a leerlo.
type editPlace struct{ in, leaves, reread string }

var (
	editInFile = editPlace{"el archivo", "el archivo", "Vuelve a leerlo (read_file con raw, o «archivo ver») y cópialo"}
	editInPage = editPlace{"la página", "la página", "Vuelve a leerla (wiki_read con raw=true, o «pagina ver») y cópialo"}
)

// applyEdits aplica edits en orden a content sin que el resultado pase de max bytes.
func applyEdits(content string, edits []commitEdit, max int64) (string, *editRefusal) {
	return applyEditsIn(editInFile, content, edits, max)
}

// applyEditsIn es applyEdits nombrando en el rechazo lo que se cambia (un archivo o una página de la wiki).
func applyEditsIn(place editPlace, content string, edits []commitEdit, max int64) (string, *editRefusal) {
	for i, e := range edits {
		n := "El cambio " + strconv.Itoa(i+1)
		if e.Old == "" {
			return "", &editRefusal{"invalid", n + " no dice qué texto buscar (old)."}
		}
		old, repl := e.Old, e.New
		found := strings.Count(content, old)
		// Un archivo con fin de línea de Windows y un texto copiado sin él.
		if found == 0 && !strings.Contains(old, "\r") && strings.Contains(content, "\r\n") {
			old = strings.ReplaceAll(old, "\n", "\r\n")
			repl = strings.ReplaceAll(strings.ReplaceAll(repl, "\r\n", "\n"), "\n", "\r\n")
			found = strings.Count(content, old)
		}
		switch {
		case found == 0:
			return "", &editRefusal{"edit_no_match", n + ": ese texto no está en " + place.in + ". " + place.reread + " tal cual, con su sangría."}
		case found > 1 && !e.All:
			return "", &editRefusal{"edit_ambiguous", n + ": ese texto aparece " + strconv.Itoa(found) + " veces. Añade líneas de alrededor para que sea uno solo, o pon all: true (en jh, --todas)."}
		}
		if int64(len(content))+int64(found)*int64(len(repl)-len(old)) > max {
			return "", &editRefusal{"too_large", n + " deja " + place.leaves + " en más de lo que se puede escribir de una vez (" + strconv.FormatInt(max>>10, 10) + " KiB)."}
		}
		content = strings.ReplaceAll(content, old, repl)
	}
	return content, nil
}

// expandEdits cambia en in cada archivo que lleva edits por su contenido entero. Si todos los archivos van así y no hay base_tx,
// se leen en la punta y esa es la base. Con falso ya contestó.
func (a *API) expandEdits(w http.ResponseWriter, ctx context.Context, p store.Project, in *commitIn, direct bool) bool {
	edits, edited, only := 0, 0, true
	for _, f := range in.Files {
		edits += len(f.Edits)
		if len(f.Edits) > 0 {
			edited++
		} else {
			only = false
		}
	}
	switch {
	case edits == 0:
		return true
	case edits > maxCommitEdits:
		fail(w, http.StatusUnprocessableEntity, "too_many_edits", "Un envío admite hasta "+strconv.Itoa(maxCommitEdits)+" cambios de texto: repártelos o manda el archivo entero.")
		return false
	case in.BaseTx == 0 && !only:
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta base_tx: solo se puede omitir cuando todos los archivos van con edits.")
		return false
	}
	limits, err := a.t.JD.LandLimits(ctx)
	if err != nil {
		a.failJD(w, err)
		return false
	}
	lim := escritura.LimitsFor(limits, direct)
	perFile := min(lim.FileBytes, maxFileBytes)
	// Lo leído y lo que queda tras los cambios.
	if !a.more(w, 2*min(lim.Bytes, int64(edited)*perFile), 0) {
		return false
	}
	tx, total := in.BaseTx, int64(0)
	for i := range in.Files {
		f := &in.Files[i]
		if len(f.Edits) == 0 {
			continue
		}
		if f.Delete || f.Content != nil || f.ContentBase64 != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Cada archivo lleva content, content_base64, delete o edits (uno solo): "+f.Path)
			return false
		}
		if clean, good := cleanPath(f.Path); !good || clean == "" || clean != f.Path {
			fail(w, http.StatusUnprocessableEntity, "invalid_paths", msgBadPath)
			return false
		}
		data, info, err := a.t.JD.ReadFile(ctx, p.JigdProject, tx, f.Path, perFile)
		var big *jigd.ContentTooLarge
		switch {
		case errors.As(err, &big):
			fail(w, http.StatusUnprocessableEntity, "too_large", f.Path+" pesa demasiado para cambiarlo por trozos (hasta "+strconv.FormatInt(perFile>>10, 10)+" KiB): usa una carpeta de jig.")
			return false
		case jigd.IsNotFound(err):
			fail(w, http.StatusUnprocessableEntity, "edit_no_file", f.Path+" no existe: para crearlo manda content.")
			return false
		case err != nil:
			if c, cerr := a.t.JD.Cat(ctx, p.JigdProject, tx, f.Path); cerr == nil && c.Kind != "file" {
				fail(w, http.StatusUnprocessableEntity, "invalid", f.Path+" no es un archivo: edits solo cambia archivos de texto.")
				return false
			}
			a.failJD(w, err)
			return false
		case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
			fail(w, http.StatusUnprocessableEntity, "invalid", f.Path+" es binario: mándalo entero en content_base64.")
			return false
		}
		tx = info.Tx // los siguientes, del mismo árbol
		out, no := applyEdits(string(data), f.Edits, perFile)
		if no != nil {
			fail(w, http.StatusUnprocessableEntity, no.code, f.Path+". "+no.msg)
			return false
		}
		if total += int64(len(out)); total > lim.Bytes {
			fail(w, http.StatusUnprocessableEntity, "too_large", "Entre todos los archivos cambiados pasan de lo que admite un envío: repártelos.")
			return false
		}
		f.Content, f.Edits = &out, nil
	}
	in.BaseTx = tx
	return true
}
