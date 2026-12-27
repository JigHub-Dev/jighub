// Package textoentrada comprueba el texto que llega de fuera: la base no guarda un carácter nulo ni bytes que no sean UTF-8, y
// sin mirarlo a la entrada la escritura acababa en un 500. De un formulario se miran los campos según se van leyendo, sin
// guardar el cuerpo; de un JSON se busca el nulo escapado. Los archivos de un multipart y los cuerpos de otro tipo (git,
// paquetes) no se miran.
package textoentrada

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"strings"
	"unicode/utf8"
)

// ErrBadText es lo que devuelve la lectura de un formulario que trae un texto que no vale.
var ErrBadText = errors.New("texto con un carácter nulo o que no es UTF-8") // idioma: no: interno; la web dice el suyo

// Valid dice si s se puede guardar.
func Valid(s string) bool { return utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 }

// ValidEncoded es Valid sobre lo que va codificado como una consulta o un formulario urlencoded, nombres incluidos.
func ValidEncoded(raw string) bool {
	var f encoded
	return f.write([]byte(raw)) && f.end()
}

// Body envuelve el cuerpo de un formulario o de un JSON. Al encontrar un texto que no vale llama a onBad y la lectura falla con ErrBadText.
// false si el tipo no es ninguno de los dos: ese cuerpo no se toca.
func Body(contentType string, body io.ReadCloser, onBad func()) (io.ReadCloser, bool) {
	kind, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return body, false
	}
	var c checker
	switch {
	case kind == "application/json":
		c = &jsonNUL{}
	case kind == "application/x-www-form-urlencoded":
		c = &encoded{}
	case (kind == "multipart/form-data" || kind == "multipart/mixed") && params["boundary"] != "":
		c = &parts{delim: []byte("\r\n--" + params["boundary"]), buf: []byte("\r\n")}
	default:
		return body, false
	}
	return &reader{ReadCloser: body, check: c, onBad: onBad}, true
}

type checker interface {
	write([]byte) bool
	end() bool
}

type reader struct {
	io.ReadCloser
	check checker
	onBad func()
	bad   bool
}

func (r *reader) Read(b []byte) (int, error) {
	if r.bad {
		return 0, ErrBadText
	}
	n, err := r.ReadCloser.Read(b)
	ok := r.check.write(b[:n])
	if ok && err == io.EOF {
		ok = r.check.end()
	}
	if !ok {
		r.bad = true
		r.onBad()
		return 0, ErrBadText
	}
	return n, err
}

// text valida un texto que llega a trozos; tail es la letra que quedó partida entre dos.
type text struct{ tail []byte }

func (t *text) write(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	if len(t.tail) > 0 {
		b = append(t.tail, b...)
	}
	cut := len(b)
	for i := len(b) - 1; i >= 0 && i > len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				cut = i
			}
			break
		}
	}
	if !utf8.Valid(b[:cut]) {
		return false
	}
	t.tail = append([]byte(nil), b[cut:]...)
	return true
}

func (t *text) end() bool {
	ok := len(t.tail) == 0
	t.tail = nil
	return ok
}

// jsonNUL busca el escape \u0000, aunque llegue partido entre dos lecturas. Lo que no es UTF-8 no hace falta mirarlo: al
// descodificar el JSON, Go lo cambia por U+FFFD.
type jsonNUL struct {
	escape bool // el byte anterior abre una secuencia de escape
	zeros  int  // ceros vistos de un \u, más uno; 0 fuera de él
}

func (j *jsonNUL) write(b []byte) bool {
	for _, c := range b {
		switch {
		case c == 0:
			return false
		case j.zeros > 0 && c == '0':
			if j.zeros++; j.zeros == 5 {
				return false
			}
		case j.escape:
			j.escape = false
			if c == 'u' {
				j.zeros = 1
			}
		default:
			j.zeros, j.escape = 0, c == '\\'
		}
	}
	return true
}

func (j *jsonNUL) end() bool { return true }

// encoded descodifica lo urlencoded y mira cada nombre y cada valor. Un escape mal escrito no se mira: Go descarta ese par.
type encoded struct {
	text
	state int // 0: fuera de un escape; 1: tras el «%»; 2: tras la primera cifra
	high  byte
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func (f *encoded) write(b []byte) bool {
	out := make([]byte, 0, len(b)+1)
	for _, c := range b {
		if v, ok := unhex(c); ok && f.state == 1 {
			f.high, f.state = v, 2
			continue
		} else if ok && f.state == 2 {
			out, f.state = append(out, f.high<<4|v), 0
			continue
		}
		f.state = 0
		switch c {
		case '%':
			f.state = 1
		case '&', '=':
			if !f.text.write(out) || !f.text.end() {
				return false
			}
			out = out[:0]
		default:
			out = append(out, c)
		}
	}
	return f.text.write(out)
}

// parts recorre un multipart y mira el contenido de las partes que no son un archivo, como las separa mime/multipart.
type parts struct {
	text
	delim, buf []byte
	state      int
}

const (
	inFile    = iota // un archivo o lo de antes del primer separador: no se mira
	inField          // un campo de texto
	inHeaders        // tras un separador
	inEnd            // tras el último
)

// mostHeaders es lo que se guarda como mucho esperando el final de las cabeceras de una parte.
const mostHeaders = 64 << 10

func (p *parts) write(b []byte) bool {
	if p.state == inEnd {
		return true
	}
	p.buf = append(p.buf, b...)
	rest := p.buf
	for {
		if p.state == inHeaders {
			i := bytes.Index(rest, []byte("\r\n\r\n"))
			if bytes.HasPrefix(rest, []byte("--")) || i < 0 && len(rest) > mostHeaders {
				p.state, p.buf = inEnd, nil
				return true
			}
			if i < 0 {
				break
			}
			p.state = inFile
			if isField(string(rest[:i])) {
				p.state = inField
			}
			rest = rest[i+4:]
			continue
		}
		i := bytes.Index(rest, p.delim)
		n := i
		if i < 0 { // el final del trozo puede ser el principio del separador
			n = max(len(rest)-len(p.delim)+1, 0)
		}
		if p.state == inField && !p.text.write(rest[:n]) {
			return false
		}
		if i < 0 {
			rest = rest[n:]
			break
		}
		if p.state == inField && !p.text.end() {
			return false
		}
		p.state, rest = inHeaders, rest[i+len(p.delim):]
	}
	p.buf = append(p.buf[:0], rest...)
	return true
}

func (p *parts) end() bool { return true } // un multipart cortado ya lo rechaza quien lo lee

// isField dice si las cabeceras de una parte son las de un campo de texto: con disposición y sin nombre de archivo.
func isField(headers string) bool {
	for line := range strings.SplitSeq(headers, "\r\n") {
		if name, value, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), "Content-Disposition") {
			_, params, err := mime.ParseMediaType(strings.TrimSpace(value))
			return err == nil && params["filename"] == ""
		}
	}
	return false
}
