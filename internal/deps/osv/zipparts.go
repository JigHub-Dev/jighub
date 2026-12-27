package osv

// El zip se recorre por tramos de su directorio. archive/zip guarda en memoria todo el directorio que abre, y el de npm son
// cientos de miles de entradas: aquí el directorio se lee seguido y cada tramo se abre como un zip que solo trae esas entradas
// (los datos del original y, detrás, ese trozo de directorio con su propio final). Descomprimir y comprobar las sumas sigue
// siendo cosa de archive/zip.

import (
	"archive/zip"
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
)

// Tamaños fijos del formato zip.
const (
	dirHeader  = 46 // una entrada del directorio, sin nombre ni extras
	dirEnd     = 22 // el final del zip, sin comentario
	locator64  = 20 // dónde está el final largo (zip64)
	dirEnd64   = 56 // el final largo
	entrySig   = "PK\x01\x02"
	dirEndSig  = "PK\x05\x06"
	end64Sig   = "PK\x06\x06"
	locatorSig = "PK\x06\x07"
)

var (
	errDirectory = errors.New("el directorio del zip es demasiado grande") // idioma: no
	errNotZip    = errors.New("zip: no es un zip válido")                  // idioma: no
)

// directory es dónde está el directorio de un zip.
type directory struct {
	start, size int64
	base        int64  // lo que haya delante del zip
	entries     uint64 // las que dice traer
}

func findDirectory(src io.ReaderAt, size int64) (directory, error) {
	var d directory
	tail := make([]byte, min(max(size, 0), dirEnd+math.MaxUint16))
	if _, err := src.ReadAt(tail, size-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return d, err
	}
	at := len(tail) - dirEnd
	for at >= 0 && string(tail[at:at+4]) != dirEndSig {
		at--
	}
	if at < 0 {
		return d, errNotZip
	}
	le := binary.LittleEndian
	end := size - int64(len(tail)-at)
	d.entries = uint64(le.Uint16(tail[at+10:]))
	d.size = int64(le.Uint32(tail[at+12:]))
	offset := int64(le.Uint32(tail[at+16:]))
	long := d.entries == math.MaxUint16 || d.size == math.MaxUint32 || offset == math.MaxUint32
	if long && end >= dirEnd64+locator64 { // zip64: el localizador va justo delante y, delante de él, el final largo
		b := make([]byte, dirEnd64+locator64)
		if _, err := src.ReadAt(b, end-int64(len(b))); err != nil {
			return d, err
		}
		if string(b[:4]) == end64Sig && string(b[dirEnd64:dirEnd64+4]) == locatorSig {
			size64, offset64 := le.Uint64(b[40:]), le.Uint64(b[48:])
			if size64 > uint64(size) || offset64 > uint64(size) {
				return d, errNotZip
			}
			d.entries, d.size, offset = le.Uint64(b[32:]), int64(size64), int64(offset64)
			end -= int64(len(b))
		}
	}
	d.start = end - d.size
	d.base = d.start - offset
	if d.start < 0 || d.base < 0 || d.start >= math.MaxUint32 { // el final de cada tramo se escribe en 32 bits
		return d, errNotZip
	}
	return d, nil
}

// partView es el zip original hasta su directorio y, desde ahí, el tramo de turno con su final.
type partView struct {
	src   io.ReaderAt
	start int64
	tail  []byte
}

func (v *partView) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	if off < v.start {
		m, err := v.src.ReadAt(p[:min(int64(len(p)), v.start-off)], off)
		if err != nil || m == len(p) {
			return m, err
		}
		n, p, off = m, p[m:], v.start
	}
	if off-v.start >= int64(len(v.tail)) {
		return n, io.EOF
	}
	m := copy(p, v.tail[off-v.start:])
	if m < len(p) {
		return n + m, io.EOF
	}
	return n + m, nil
}

// parts llama a each con los archivos del zip, por tramos y en el orden de su directorio. Los de un tramo dejan de valer al
// volver each.
func (s *Syncer) parts(src io.ReaderAt, size int64, each func([]*zip.File) error) error {
	d, err := findDirectory(src, size)
	if err != nil {
		return err
	}
	if d.size > s.lim.dirBytes {
		return errDirectory
	}
	r := bufio.NewReader(io.NewSectionReader(src, d.start, d.size))
	var part []byte
	held, total := 0, 0
	emit := func() error {
		if held == 0 {
			return nil
		}
		le := binary.LittleEndian
		tail := append(part, dirEndSig...)
		tail = le.AppendUint32(tail, 0) // un solo disco
		tail = le.AppendUint16(tail, uint16(held))
		tail = le.AppendUint16(tail, uint16(held))
		tail = le.AppendUint32(tail, uint32(len(part)))
		tail = le.AppendUint32(tail, uint32(d.start-d.base))
		tail = le.AppendUint16(tail, 0) // sin comentario
		zr, err := zip.NewReader(&partView{src: src, start: d.start, tail: tail}, d.start+int64(len(tail)))
		// ErrInsecurePath da igual: ningún nombre del zip se usa como ruta.
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
			return fmt.Errorf("zip: %w", err)
		}
		part, held = part[:0], 0
		return each(zr.File)
	}
	for {
		head, err := r.Peek(dirHeader)
		if len(head) == 0 && errors.Is(err, io.EOF) {
			break
		}
		if err != nil || string(head[:4]) != entrySig {
			return errNotZip
		}
		le := binary.LittleEndian
		length := dirHeader + int(le.Uint16(head[28:])) + int(le.Uint16(head[30:])) + int(le.Uint16(head[32:]))
		if total++; total > s.lim.entries {
			return fmt.Errorf("el zip trae más de %d entradas", s.lim.entries) // idioma: no
		}
		at := len(part)
		part = slices.Grow(part, length)[:at+length]
		if _, err := io.ReadFull(r, part[at:]); err != nil {
			return errNotZip
		}
		if held++; held >= s.lim.partEntries || len(part) >= s.lim.partBytes {
			if err := emit(); err != nil {
				return err
			}
		}
	}
	if err := emit(); err != nil {
		return err
	}
	if uint16(total) != uint16(d.entries) { // como archive/zip: un directorio cortado no vale
		return errNotZip
	}
	return nil
}
