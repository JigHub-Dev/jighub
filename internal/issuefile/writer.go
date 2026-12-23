package issuefile

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/google/uuid"
)

// ErrTooBig es que el proyecto no cabe en el formato.
var ErrTooBig = errors.New("el archivo pasa de lo que admite una exportación")

type tooBig struct{ what string }

func (e *tooBig) Error() string { return "El proyecto no cabe en una exportación: " + e.what + "." }
func (e *tooBig) Unwrap() error { return ErrTooBig }

// TooBig es el rechazo por pasar un tope, con cuál.
func TooBig(format string, a ...any) error { return &tooBig{fmt.Sprintf(format, a...)} }

// Writer escribe el zip según llegan las cosas: nada se junta en memoria. Los archivos se abren de uno en uno con Entry y se
// llenan con Line.
type Writer struct {
	zw    *zip.Writer
	max   Limits
	entry io.Writer
	total int64
	line  bytes.Buffer
	// images e imageBytes son las imágenes ya escritas y lo que pesan.
	images     int
	imageBytes int64
	files      int
	fileBytes  int64
}

// capped corta el zip en su tope.
type capped struct {
	w    io.Writer
	left int64
}

func (c *capped) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		return 0, TooBig("el archivo comprimido pasa del tope")
	}
	n, err := c.w.Write(p)
	c.left -= int64(n)
	return n, err
}

// NewWriter escribe en out con los topes max.
func NewWriter(out io.Writer, max Limits) *Writer {
	return &Writer{zw: zip.NewWriter(&capped{w: out, left: max.ArchiveBytes}), max: max}
}

// Entry abre el archivo name; lo que siga va en él.
func (w *Writer) Entry(name string) error {
	e, err := w.zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now().UTC()})
	w.entry = e
	return err
}

// encode deja v en una línea de w.line.
func (w *Writer) encode(v any) error {
	w.line.Reset()
	enc := json.NewEncoder(&w.line)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (w *Writer) put() error {
	if w.total += int64(w.line.Len()); w.total > w.max.TotalBytes {
		return TooBig("descomprimido pasa de %d MiB", w.max.TotalBytes>>20)
	}
	_, err := w.entry.Write(w.line.Bytes())
	return err
}

// Line escribe v como una línea JSON del archivo abierto.
func (w *Writer) Line(v any) error {
	if w.entry == nil {
		return errors.New("issuefile: no hay archivo abierto")
	}
	if err := w.encode(v); err != nil {
		return err
	}
	if w.line.Len() > w.max.LineBytes {
		return TooBig("una sola entrada pasa de %d KiB", w.max.LineBytes>>10)
	}
	return w.put()
}

// Image escribe la imagen id que publicó el comentario comment. Va en su propia entrada, sin comprimir (ya lo está); después
// no se puede seguir escribiendo líneas sin abrir otro archivo con Entry.
func (w *Writer) Image(comment, id uuid.UUID, data []byte) error {
	if w.images++; w.images > w.max.Images {
		return TooBig("hay más de %d imágenes", w.max.Images)
	}
	if int64(len(data)) > w.max.ImageBytes {
		return TooBig("una imagen pasa de %d MiB", w.max.ImageBytes>>20)
	}
	if w.imageBytes += int64(len(data)); w.imageBytes > w.max.ImagesBytes {
		return TooBig("las imágenes pasan de %d MiB", w.max.ImagesBytes>>20)
	}
	if w.total += int64(len(data)); w.total > w.max.TotalBytes {
		return TooBig("descomprimido pasa de %d MiB", w.max.TotalBytes>>20)
	}
	e, err := w.zw.CreateHeader(&zip.FileHeader{Name: imageName(comment, id), Method: zip.Store, Modified: time.Now().UTC()})
	w.entry = nil
	if err != nil {
		return err
	}
	_, err = e.Write(data)
	return err
}

func imageName(comment, id uuid.UUID) string { return ImagesDir + comment.String() + "_" + id.String() }

// File escribe el adjunto id que publicó el comentario comment, con su nombre de descarga. Como Image, en su propia entrada.
func (w *Writer) File(comment, id uuid.UUID, name string, data []byte) error {
	if w.files++; w.files > w.max.Files {
		return TooBig("hay más de %d archivos", w.max.Files)
	}
	if int64(len(data)) > w.max.FileBytes {
		return TooBig("un archivo pasa de %d MiB", w.max.FileBytes>>20)
	}
	if w.fileBytes += int64(len(data)); w.fileBytes > w.max.FilesBytes {
		return TooBig("los archivos pasan de %d MiB", w.max.FilesBytes>>20)
	}
	if w.total += int64(len(data)); w.total > w.max.TotalBytes {
		return TooBig("descomprimido pasa de %d MiB", w.max.TotalBytes>>20)
	}
	if len(name) > maxNameBytes {
		name = ""
	}
	e, err := w.zw.CreateHeader(&zip.FileHeader{Name: FilesDir + comment.String() + "_" + id.String(), Comment: name, Method: zip.Deflate, Modified: time.Now().UTC()})
	w.entry = nil
	if err != nil {
		return err
	}
	_, err = e.Write(data)
	return err
}

// Close escribe el manifiesto, que va el último porque lleva los conteos, y cierra el zip.
func (w *Writer) Close(m Manifest) error {
	if err := w.Entry(ManifestName); err != nil {
		return err
	}
	if err := w.encode(m); err != nil {
		return err
	}
	if w.line.Len() > w.max.ManifestBytes {
		return TooBig("el manifiesto pasa del tope")
	}
	if err := w.put(); err != nil {
		return err
	}
	return w.zw.Close()
}

// ChangeMark es la huella de un cambio del tronco: su número, su clase, quién lo entró y cuándo. No lleva el motivo ni nada de
// lo que escribió nadie.
func ChangeMark(tx int64, kind, agent string, landedAt time.Time) string {
	h := sha256.Sum256([]byte(strconv.FormatInt(tx, 10) + "\x00" + kind + "\x00" + agent + "\x00" + strconv.FormatInt(landedAt.Unix(), 10)))
	return hex.EncodeToString(h[:16])
}
