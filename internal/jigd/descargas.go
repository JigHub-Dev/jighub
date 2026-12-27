package jigd

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// StreamChunk es lo que se pide por llamada al entregar un archivo en flujo: 1 MiB en memoria a la vez, aunque el archivo pese cientos.
const StreamChunk = 1 << 20

// StreamContent escribe en w el contenido de un archivo de @tx (tx 0 es la punta) pidiendo a `cat` con inline un trozo tras otro, sin
// tener nunca el archivo entero en memoria. Devuelve los bytes escritos. Sirve para armar descargas (tar.gz, zip) de proyectos grandes.
func (c *Client) StreamContent(ctx context.Context, project string, tx uint64, path string, w io.Writer) (int64, error) {
	var offset int64
	for {
		if err := ctx.Err(); err != nil {
			return offset, err
		}
		ch, b, err := c.catInline(ctx, project, tx, path, offset, StreamChunk)
		if err != nil {
			return offset, err
		}
		if len(b) > 0 {
			if _, err := w.Write(b); err != nil {
				return offset, err
			}
			offset += int64(len(b))
		}
		if ch.EOF {
			return offset, nil
		}
		if len(b) == 0 {
			return offset, fmt.Errorf("%s: jigd no entregó más bytes antes del final", path) // idioma: no (fallo técnico, va a registros)
		}
	}
}

// OpenContent abre un archivo de @tx (tx 0 es la punta; hasta 64 MiB) para servirlo: pide a `cat` solo el trozo que se está
// leyendo, así quien recibe despacio retiene un trozo y no el archivo. Las lecturas siguientes usan ctx. Trae ya el primero, para
// que lo que no existe o no es un archivo falle aquí.
func (c *Client) OpenContent(ctx context.Context, project string, tx uint64, path string) (ReadSeekCloser, CatInfo, error) {
	ch, b, err := c.catInline(ctx, project, tx, path, 0, StreamChunk)
	if err != nil {
		return nil, ch.CatInfo, err
	}
	if ch.Size > maxServe {
		return nil, ch.CatInfo, fmt.Errorf("%s pesa más de %d bytes", path, maxServe) // idioma: no (fallo técnico, va a registros)
	}
	if tx == 0 {
		tx = ch.Tx // los trozos siguientes, del mismo árbol aunque la punta avance
	}
	return &chunked{c: c, ctx: ctx, project: project, path: path, tx: tx, size: ch.Size, buf: b}, ch.CatInfo, nil
}

// chunked es un archivo de jig leído por trozos. buf es el que está cargado y at, la posición donde empieza.
type chunked struct {
	c             *Client
	ctx           context.Context
	project, path string
	tx            uint64
	size, off, at int64
	buf           []byte
}

func (r *chunked) Read(p []byte) (int, error) {
	if r.off >= r.size {
		return 0, io.EOF
	}
	if r.off < r.at || r.off >= r.at+int64(len(r.buf)) {
		r.buf = nil // el anterior se suelta antes de traer otro
		_, b, err := r.c.catInline(r.ctx, r.project, r.tx, r.path, r.off, StreamChunk)
		if err != nil {
			return 0, err
		}
		if len(b) == 0 {
			return 0, fmt.Errorf("%s: jigd no entregó más bytes antes del final", r.path) // idioma: no (fallo técnico, va a registros)
		}
		r.at, r.buf = r.off, b
	}
	n := copy(p, r.buf[r.off-r.at:])
	r.off += int64(n)
	return n, nil
}

func (r *chunked) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += r.off
	case io.SeekEnd:
		offset += r.size
	}
	if offset < 0 {
		return 0, errors.New("posición negativa") // idioma: no (fallo técnico, va a registros)
	}
	r.off = offset
	return offset, nil
}

func (r *chunked) Close() error {
	r.buf = nil
	return nil
}
