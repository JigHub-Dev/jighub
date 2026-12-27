package jigd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"jighub/internal/textos"
)

// Lo que jig entrega con P4 (docs/PROTOCOLO.md de jig): `tree`, `blame` y `cat` con el contenido en línea. Es la única vía: jighub
// no exporta árboles a disco, no calcula la autoría por su cuenta y no depende de estar en la misma máquina que jigd.

// ContentTooLarge dice que el archivo pasa del tope con que se pidió leerlo.
type ContentTooLarge struct {
	Path string
	Max  int64
	Size int64 // lo que pesa; 0, no se sabe
}

func (e *ContentTooLarge) Error() string {
	return e.Mensaje(textos.EntregaAES())
}

// Mensaje es Error en el idioma de ctx.
func (e *ContentTooLarge) Mensaje(ctx context.Context) string {
	return textos.EntregaCPesaMas.T(ctx, e.Path, e.Max)
}

// NotAFile es pedir el contenido de algo que no es un archivo corriente; Info dice qué es (un enlace trae su Target).
type NotAFile struct {
	Path string
	Info CatInfo
}

func (e *NotAFile) Error() string {
	return e.Mensaje(textos.EntregaAES())
}

// Mensaje es Error en el idioma de ctx.
func (e *NotAFile) Mensaje(ctx context.Context) string {
	return textos.EntregaCNoEsArchivo.T(ctx, e.Path, e.Info.Kind)
}

// IsUnsupportedFile dice si de eso no se puede leer contenido: jigd lo rechaza por el tipo o el tamaño (binario, más de
// 2 MiB…) o no es un archivo corriente (un enlace simbólico). Quien recorre el árbol lo salta y sigue con lo demás.
func IsUnsupportedFile(err error) bool {
	var e *Error
	var other *NotAFile
	return errors.As(err, &e) && e.Code == "Unsupported" || errors.As(err, &other)
}

// TreeEntry es una entrada de una carpeta. En una carpeta, Size suma sus bytes, Files cuenta los archivos de abajo y LastTx es el
// último cambio que tocó algo dentro; Hash es null.
type TreeEntry struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Kind   string  `json:"kind"` // file | symlink | dir
	Size   int64   `json:"size"`
	Mode   string  `json:"mode"`
	Hash   *string `json:"hash"`
	LastTx uint64  `json:"last_tx"`
	Files  int     `json:"files"`
}

// Tree es la respuesta de `tree`.
type Tree struct {
	Project string      `json:"project"`
	Tx      uint64      `json:"tx"`
	Path    string      `json:"path"`
	Entries []TreeEntry `json:"entries"`
	// Solo al pedir un tramo (TreePage): Total son todas las entradas de la carpeta y Next, el nombre desde el que se sigue (nil
	// al acabar). Sin Total, Entries es la carpeta entera: no se pidió tramo o jig es anterior a ellos.
	Total *int    `json:"total"`
	Next  *string `json:"next"`
}

// Tree lista una carpeta entera del árbol de @tx (tx 0 es la punta), con el último @N que tocó cada entrada.
func (c *Client) Tree(ctx context.Context, project string, tx uint64, path string) (Tree, error) {
	return c.TreePage(ctx, project, tx, path, 0, "")
}

// TreePage pide como mucho limit entradas (de 1 a 10000; 0 es todas) con nombre posterior a after, en orden de bytes del nombre.
// Un jig que no sabe de tramos ignora los dos y contesta la carpeta entera, sin Total.
func (c *Client) TreePage(ctx context.Context, project string, tx uint64, path string, limit int, after string) (Tree, error) {
	args := map[string]any{"project": project}
	if limit > 0 {
		args["limit"] = limit
	}
	if after != "" {
		args["after"] = after
	}
	if tx > 0 {
		args["tx"] = tx
	}
	if path != "" {
		args["path"] = path
	}
	var out Tree
	err := c.Call(ctx, "tree", args, &out)
	return out, err
}

// BlameRange es un tramo de líneas (desde 1, ambos incluidos) escrito por un mismo cambio. Tx es nil si no se pudo saber.
type BlameRange struct {
	From       int     `json:"from"`
	To         int     `json:"to"`
	Tx         *uint64 `json:"tx"`
	Agent      string  `json:"agent"`
	Model      *string `json:"model"`
	Human      *string `json:"human"`
	Task       string  `json:"task"`
	Motive     string  `json:"motive"`
	TimeUnixMs int64   `json:"time_unix_ms"`
}

// BlameResult es la respuesta de `blame`: la atribución de un archivo entero.
type BlameResult struct {
	Project       string       `json:"project"`
	Path          string       `json:"path"`
	Tx            uint64       `json:"tx"`
	ContentHash   string       `json:"content_hash"`
	Lines         int          `json:"lines"`
	Ranges        []BlameRange `json:"ranges"`
	Truncated     bool         `json:"truncated"`
	FollowRenames bool         `json:"follow_renames"`
	RenamedFrom   []string     `json:"renamed_from"` // rutas por las que pasó el archivo (de la más reciente a la más vieja)
}

// Blame atribuye cada línea de un archivo al cambio que la introdujo (tx 0 es la punta), siguiendo al archivo por sus renombres.
// Lo que devuelve es inmutable por (tx, ruta).
func (c *Client) Blame(ctx context.Context, project, path string, tx uint64) (BlameResult, error) {
	args := map[string]any{"project": project, "path": path, "follow_renames": true}
	if tx > 0 {
		args["tx"] = tx
	}
	var out BlameResult
	if err := c.Call(ctx, "blame", args, &out); err != nil {
		return out, err
	}
	return out, c.dropBlameFiller(ctx, project, &out)
}

// BlameVersion es Blame del archivo como está en tx (0, la punta), pedido a jig en el último @N que lo cambió: desde ese @N
// hasta tx el archivo, sus líneas, sus renombres y las fichas de quienes las escribieron son los mismos, así que jig lo calcula una
// sola vez y lo seguido (internal/histlineas) tiene una sola llave aunque entren cambios de otros archivos. En el resultado, Tx es
// ese último @N; at es el que se miró (tx, o la punta). Averiguarlo es un `log` de la ruta con tope 1. Si no se sabe, el archivo no
// está o tx pasa de la punta, contesta `blame` sobre lo pedido, con sus errores.
func (c *Client) BlameVersion(ctx context.Context, project, path string, tx uint64) (out BlameResult, at uint64, err error) {
	last, err := c.LogQuery(ctx, project, LogQuery{Path: path, To: tx, Limit: 1})
	if err == nil && len(last.Records) == 1 && tx <= last.Tip {
		if out, err = c.Blame(ctx, project, path, last.Records[0].Tx); err == nil {
			return out, cmp.Or(tx, last.Tip), nil
		}
	}
	out, err = c.Blame(ctx, project, path, tx)
	return out, out.Tx, err
}

// GitCommit es lo que el espejo Git dice de un @N: su confirmación, o ninguna si todavía no la exportó.
type GitCommit struct {
	Tx       uint64  `json:"tx"`
	Commit   *string `json:"commit"`
	Exported bool    `json:"exported"`
}

// GitCommits devuelve qué confirmación Git es cada @N entre from y to (P4.7), hasta 1000 por llamada. Lee solo ese tramo del espejo.
func (c *Client) GitCommits(ctx context.Context, project string, from, to uint64) ([]GitCommit, error) {
	var out struct {
		Entries []GitCommit `json:"entries"`
	}
	err := c.Call(ctx, "git_index", map[string]any{"project": project, "from": from, "to": to}, &out)
	return out.Entries, err
}

// inlineChunk es lo que se pide por llamada al leer en línea (jigd da hasta 4 MiB).
const inlineChunk = 4 << 20

// catChunk es la respuesta de `cat` con inline.
type catChunk struct {
	CatInfo
	Content       string `json:"content"`
	ContentBase64 string `json:"content_base64"`
	Encoding      string `json:"encoding"`
	Offset        int64  `json:"offset"`
	Length        int64  `json:"length"`
	EOF           bool   `json:"eof"`
}

// catInline pide un tramo del contenido de un archivo en la respuesta de `cat`.
func (c *Client) catInline(ctx context.Context, project string, tx uint64, path string, offset, length int64) (catChunk, []byte, error) {
	args := map[string]any{"project": project, "path": path, "inline": true, "offset": offset, "length": length}
	if tx > 0 {
		args["tx"] = tx
	}
	var ch catChunk
	if err := c.Call(ctx, "cat", args, &ch); err != nil {
		return ch, nil, err
	}
	if ch.Kind != "file" {
		return ch, nil, &NotAFile{Path: path, Info: ch.CatInfo}
	}
	switch ch.Encoding {
	case "base64":
		b, err := base64.StdEncoding.DecodeString(ch.ContentBase64)
		return ch, b, err
	case "utf8":
		return ch, []byte(ch.Content), nil
	}
	return ch, nil, errors.New("jigd no entrega el contenido en línea") // idioma: no (error interno, no se enseña)
}

// readInline lee hasta max bytes de un archivo con `cat` en línea, pidiendo trozos hasta el final.
func (c *Client) readInline(ctx context.Context, project string, tx uint64, path string, max int64) ([]byte, CatInfo, error) {
	var buf bytes.Buffer
	var info CatInfo
	var offset int64
	for {
		ch, b, err := c.catInline(ctx, project, tx, path, offset, min(inlineChunk, max-offset+1))
		if err != nil {
			return nil, info, err
		}
		info = ch.CatInfo
		buf.Write(b)
		if int64(buf.Len()) > max {
			return nil, info, &ContentTooLarge{Path: path, Max: max, Size: info.Size}
		}
		if ch.EOF {
			return buf.Bytes(), info, nil
		}
		if len(b) == 0 {
			return nil, info, fmt.Errorf("%s: jigd no entregó más bytes antes del final", path) // idioma: no (error interno, no se enseña)
		}
		offset += int64(len(b))
	}
}

// ReadSeekCloser es el contenido de un archivo listo para servirse.
type ReadSeekCloser interface {
	io.ReadSeeker
	io.Closer
}

// maxServe es el tope de lo que se sirve y de lo que ReadFile lee sin otro tope.
const maxServe = 64 << 20

// MaxServe es el tamaño del archivo más grande que se sirve (OpenContent).
const MaxServe = maxServe
