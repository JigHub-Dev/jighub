package issuefile

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// zipOf arma un zip con esas entradas, en ese orden.
func zipOf(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func good() [][2]string {
	return [][2]string{
		{LabelsName, `{"nombre":"fallo","color":"ff0000"}` + "\n"}, {MilestonesName, ""}, {IssuesName, ""}, {CommentsName, ""},
		{EventsName, ""}, {ChangesName, ""}, {ManifestName, `{"formato":"jighub-issues","version":1}` + "\n"},
	}
}

func open(b []byte, max Limits) (*Archive, error) {
	return Open(bytes.NewReader(b), int64(len(b)), max)
}

func TestLoEscritoSeLee(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, DefaultLimits)
	for _, name := range names[1:] {
		if err := w.Entry(name); err != nil {
			t.Fatal(err)
		}
		if name == LabelsName {
			if err := w.Line(Label{Name: "fallo"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(Manifest{Format: Format, Version: Version, LastNumber: 7}); err != nil {
		t.Fatal(err)
	}
	a, err := open(buf.Bytes(), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	m, err := a.Manifest()
	if err != nil || m.LastNumber != 7 {
		t.Fatalf("%+v %v", m, err)
	}
	var got []string
	if err := Each(a, LabelsName, 10, func(l Label) error { got = append(got, l.Name); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "fallo" {
		t.Errorf("etiquetas: %v", got)
	}
}

func TestUnZipHostilNoEntra(t *testing.T) {
	with := func(i int, e [2]string) []byte {
		l := good()
		l[i] = e
		return zipOf(t, l)
	}
	for name, b := range map[string][]byte{
		"una ruta que sube":  with(1, [2]string{"../../etc/passwd", "x"}),
		"un nombre repetido": with(1, [2]string{LabelsName, ""}),
		"una entrada de más": zipOf(t, append(good(), [2]string{"otro.txt", ""})),
		"una de menos":       zipOf(t, good()[1:]),
		"datos al final":     append(zipOf(t, good()), "basura"...),
		"datos delante":      append([]byte("MZ......"), zipOf(t, good())...),
		"no es un zip":       []byte(strings.Repeat("a", 100)),
		"vacío":              {},
	} {
		if _, err := open(b, DefaultLimits); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	small := DefaultLimits
	small.TotalBytes = 10
	if _, err := open(zipOf(t, good()), small); !errors.Is(err, ErrInvalid) {
		t.Errorf("descomprimido de más: %v", err)
	}
}

func TestLasLineasTienenTopeYForma(t *testing.T) {
	small := DefaultLimits
	small.LineBytes = 64
	for name, line := range map[string]string{
		"larga":             `{"nombre":"` + strings.Repeat("a", 200) + `"}`,
		"campo desconocido": `{"nombre":"a","id":"1"}`,
		"dos valores":       `{"nombre":"a"}{"nombre":"b"}`,
		"no es JSON":        `<html>`,
		"en blanco":         "\n",
	} {
		l := good()
		l[0] = [2]string{LabelsName, line + "\n"}
		a, err := open(zipOf(t, l), small)
		if err != nil {
			t.Fatal(err)
		}
		if err := Each(a, LabelsName, 10, func(Label) error { return nil }); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l := good()
	l[0] = [2]string{LabelsName, strings.Repeat(`{"nombre":"a"}`+"\n", 3)}
	a, err := open(zipOf(t, l), small)
	if err != nil {
		t.Fatal(err)
	}
	if err := Each(a, LabelsName, 2, func(Label) error { return nil }); !errors.Is(err, ErrInvalid) {
		t.Errorf("líneas de más: %v", err)
	}
}

// Un final con los valores que mandan a archive/zip a por un registro zip64 no pasa.
func TestElFinalNoPuedePedirZip64(t *testing.T) {
	for _, at := range []int{10, 12, 16} { // registros, tamaño y posición del índice
		b := zipOf(t, good())
		end := b[len(b)-endLen:]
		end[at], end[at+1] = 0xff, 0xff
		if at == 16 {
			end[at+2], end[at+3] = 0xff, 0xff
		}
		if _, err := open(b, DefaultLimits); !errors.Is(err, ErrInvalid) {
			t.Errorf("campo %d: %v", at, err)
		}
	}
}

// Las imágenes van en entradas con dos identificadores; lo demás que se les parezca no entra, y tienen sus topes.
func TestLasImagenes(t *testing.T) {
	const c, i = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	name := ImagesDir + c + "_" + i
	a, err := open(zipOf(t, append(good(), [2]string{name, "bytes"})), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	list := a.Images()
	if len(list) != 1 || list[0].Comment != c || list[0].ID.String() != i {
		t.Fatalf("imágenes: %+v", list)
	}
	if b, err := a.ReadImage(list[0]); err != nil || string(b) != "bytes" {
		t.Errorf("leer: %q %v", b, err)
	}

	one, heavy := DefaultLimits, DefaultLimits
	one.Images = 0
	heavy.ImageBytes = 2
	for what, x := range map[string]struct {
		entry string
		max   Limits
	}{
		"una ruta":          {ImagesDir + "../../etc/passwd", DefaultLimits},
		"sin comentario":    {ImagesDir + i, DefaultLimits},
		"más de las que se": {name, one},
		"demasiado pesada":  {name, heavy},
	} {
		if _, err := open(zipOf(t, append(good(), [2]string{x.entry, "bytes"})), x.max); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", what, err)
		}
	}
	twice := append(good(), [2]string{name, "a"}, [2]string{ImagesDir + i + "_" + i, "b"})
	if _, err := open(zipOf(t, twice), DefaultLimits); !errors.Is(err, ErrInvalid) {
		t.Errorf("la misma imagen dos veces: %v", err)
	}
}

func TestLosAdjuntosViajanConSuNombre(t *testing.T) {
	c, i := uuid.MustParse("11111111-1111-1111-1111-111111111111"), uuid.MustParse("33333333-3333-3333-3333-333333333333")
	var buf bytes.Buffer
	w := NewWriter(&buf, DefaultLimits)
	for _, name := range []string{LabelsName, MilestonesName, IssuesName, CommentsName, EventsName, ChangesName} {
		if err := w.Entry(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.File(c, i, "informe año.pdf", []byte("pdf")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{Format: Format, Version: Version}); err != nil {
		t.Fatal(err)
	}
	a, err := open(buf.Bytes(), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	list := a.Files()
	if len(list) != 1 || list[0].Comment != c.String() || list[0].ID != i || list[0].Name != "informe año.pdf" || len(a.Images()) != 0 {
		t.Fatalf("adjuntos: %+v", list)
	}
	if b, err := a.ReadFile(list[0]); err != nil || string(b) != "pdf" {
		t.Errorf("leer: %q %v", b, err)
	}
	none := DefaultLimits
	none.Files = 0
	if _, err := open(buf.Bytes(), none); !errors.Is(err, ErrInvalid) {
		t.Errorf("más de los que se admiten: %v", err)
	}
}
