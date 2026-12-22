package projectexport

// El zip: nombres saneados y sin repetir, tope de tamaño y lo que se recortó.

import (
	"archive/zip"
	"encoding/json"
	"io"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// cleanName deja una ruta relativa que no se sale de donde se descomprima: sin tramos vacíos ni hechos solo de puntos y
// espacios («..», que algunos descompresores recortan), sin barras invertidas ni caracteres de control. ok es false si no hay
// forma de dejarla así.
func cleanName(name string) (string, bool) {
	parts := strings.Split(strings.ToValidUTF8(name, "_"), "/")
	for i, part := range parts {
		if strings.TrimRight(part, ". ") == "" {
			return "", false
		}
		parts[i] = strings.Map(func(r rune) rune {
			if r == '\\' || unicode.IsControl(r) {
				return '_'
			}
			return r
		}, part)
	}
	return strings.Join(parts, "/"), true
}

// counter corta el zip en el tope.
type counter struct {
	w    io.Writer
	n    int64
	max  int64
	over bool
}

func (c *counter) Write(p []byte) (int, error) {
	if c.n+int64(len(p)) > c.max {
		c.over = true
		return 0, errTooBig
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type bundle struct {
	zw   *zip.Writer
	cw   *counter
	used map[string]bool
	at   time.Time
}

func newBundle(w io.Writer, max int64, at time.Time) *bundle {
	cw := &counter{w: w, max: max}
	return &bundle{zw: zip.NewWriter(cw), cw: cw, used: map[string]bool{}, at: at}
}

// create abre una entrada. El nombre se sanea y, si ya se usó, lleva un número. ok es false si no sirve: no se escribe nada.
func (b *bundle) create(name string, method uint16, exec bool) (w io.Writer, actual string, ok bool, err error) {
	name, ok = cleanName(name)
	if !ok {
		return nil, "", false, nil
	}
	actual = name
	for i := 2; b.used[actual]; i++ {
		ext := path.Ext(name)
		actual = strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(i) + ")" + ext
	}
	b.used[actual] = true
	h := &zip.FileHeader{Name: actual, Method: method, Modified: b.at}
	if exec {
		h.SetMode(0o755)
	}
	w, err = b.zw.CreateHeader(h)
	return w, actual, true, err
}

func (b *bundle) text(name, content string) error {
	w, _, ok, err := b.create(name, zip.Deflate, false)
	if err != nil || !ok {
		return err
	}
	_, err = io.WriteString(w, content)
	return err
}

func (b *bundle) json(name string, v any) error {
	w, _, ok, err := b.create(name, zip.Deflate, false)
	if err != nil || !ok {
		return err
	}
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

// lines abre un JSONL; el Encoder escribe un valor por línea.
func (b *bundle) lines(name string) (*json.Encoder, error) {
	w, _, ok, err := b.create(name, zip.Deflate, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		w = io.Discard
	}
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	return e, nil
}
