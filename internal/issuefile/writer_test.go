package issuefile

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestElEscritorCortaEnSusTopes(t *testing.T) {
	small := DefaultLimits
	small.LineBytes, small.TotalBytes = 100, 150

	w := NewWriter(io.Discard, small)
	if err := w.Entry(IssuesName); err != nil {
		t.Fatal(err)
	}
	if err := w.Line(Issue{Title: strings.Repeat("a", 200)}); !errors.Is(err, ErrTooBig) {
		t.Errorf("una línea larga: %v", err)
	}

	w = NewWriter(io.Discard, small)
	if err := w.Entry(LabelsName); err != nil {
		t.Fatal(err)
	}
	var err error
	for range 10 {
		if err = w.Line(Label{Name: "una etiqueta", Color: "#000000"}); err != nil {
			break
		}
	}
	if !errors.Is(err, ErrTooBig) {
		t.Errorf("el total descomprimido: %v", err)
	}

	small = DefaultLimits
	small.ArchiveBytes = 16
	w = NewWriter(io.Discard, small)
	if err := w.Entry(LabelsName); err == nil {
		err = w.Line(Label{Name: "x"})
		if err == nil {
			err = w.Close(Manifest{})
		}
		if !errors.Is(err, ErrTooBig) {
			t.Errorf("el zip: %v", err)
		}
	}
}

func TestElManifiestoVaAlFinalYSinEscaparHTML(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, DefaultLimits)
	if err := w.Entry(IssuesName); err != nil {
		t.Fatal(err)
	}
	if err := w.Line(Issue{Number: 1, Title: "a < b"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(Manifest{Format: Format, Version: Version}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != IssuesName || zr.File[1].Name != ManifestName {
		t.Fatalf("archivos: %v", zr.File)
	}
	f, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"titulo":"a < b"`)) || bytes.Count(b, []byte("\n")) != 1 {
		t.Errorf("línea: %s", b)
	}
}
