package lockfile

import (
	"bytes"
	"context"
	"errors"
	"strings"
)

// Lector del TOML que escriben cargo, poetry y uv. Las cadenas, arreglos y tablas en línea se leen enteros; los números,
// booleanos y fechas quedan como texto. Anidado y cantidad de valores tienen tope.

const (
	maxTOMLDepth  = 16
	maxTOMLValues = 2_000_000
)

var errTOML = errors.New("TOML mal formado") // idioma: no

type tomlReader struct {
	ctx    context.Context
	data   []byte
	pos    int
	values int
}

func (p *tomlReader) peek() byte {
	if p.pos < len(p.data) {
		return p.data[p.pos]
	}
	return 0
}

// skip salta espacios; con lines, también saltos de línea y comentarios.
func (p *tomlReader) skip(lines bool) {
	for p.pos < len(p.data) {
		switch c := p.data[p.pos]; {
		case c == ' ' || c == '\t' || c == '\r':
			p.pos++
		case lines && c == '\n':
			p.pos++
		case lines && c == '#':
			if i := bytes.IndexByte(p.data[p.pos:], '\n'); i >= 0 {
				p.pos += i
			} else {
				p.pos = len(p.data)
			}
		default:
			return
		}
	}
}

func (p *tomlReader) expect(c byte) error {
	p.skip(false)
	if p.peek() != c {
		return errTOML
	}
	p.pos++
	return nil
}

func bareKeyByte(c byte) bool {
	return c == '-' || c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// key lee una clave, quizá con puntos y comillas.
func (p *tomlReader) key() (string, error) {
	var parts []string
	for {
		p.skip(false)
		var part string
		if c := p.peek(); c == '"' || c == '\'' {
			s, err := p.str()
			if err != nil {
				return "", err
			}
			part = s
		} else {
			start := p.pos
			for p.pos < len(p.data) && bareKeyByte(p.data[p.pos]) {
				p.pos++
			}
			if p.pos == start {
				return "", errTOML
			}
			part = string(p.data[start:p.pos])
		}
		if len(parts) >= maxTOMLDepth {
			return "", errTOML
		}
		parts = append(parts, part)
		p.skip(false)
		if p.peek() != '.' {
			return strings.Join(parts, "."), nil
		}
		p.pos++
	}
}

func (p *tomlReader) str() (string, error) {
	q := p.data[p.pos]
	at := func(i int) byte {
		if i < len(p.data) {
			return p.data[i]
		}
		return 0
	}
	if at(p.pos+1) == q && at(p.pos+2) == q { // multilínea: el contenido no nos interesa, se deja sin interpretar
		start := p.pos + 3
		for i := start; i < len(p.data); i++ {
			if q == '"' && p.data[i] == '\\' {
				i++
				continue
			}
			if p.data[i] == q && at(i+1) == q && at(i+2) == q {
				for at(i+3) == q { // hasta dos comillas antes del cierre son contenido
					i++
				}
				p.pos = i + 3
				return string(p.data[start:i]), nil
			}
		}
		return "", errTOML
	}
	var sb strings.Builder
	for i := p.pos + 1; i < len(p.data); i++ {
		c := p.data[i]
		switch {
		case c == '\n':
			return "", errTOML
		case c == q:
			p.pos = i + 1
			return sb.String(), nil
		case q == '"' && c == '\\' && i+1 < len(p.data):
			i++
			sb.WriteByte(p.data[i])
		default:
			sb.WriteByte(c)
		}
	}
	return "", errTOML
}

func (p *tomlReader) value(depth int) (any, error) {
	p.values++
	if depth > maxTOMLDepth || p.values > maxTOMLValues {
		return nil, errors.New("TOML demasiado grande o anidado") // idioma: no
	}
	if p.values%4096 == 0 && p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	switch p.peek() {
	case '"', '\'':
		return p.str()
	case '[':
		p.pos++
		var list []any
		for {
			p.skip(true)
			if p.peek() == ']' {
				p.pos++
				return list, nil
			}
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
			p.skip(true)
			switch p.peek() {
			case ',':
				p.pos++
			case ']':
			default:
				return nil, errTOML
			}
		}
	case '{':
		p.pos++
		table := map[string]any{}
		for {
			p.skip(true)
			if p.peek() == '}' {
				p.pos++
				return table, nil
			}
			k, err := p.key()
			if err != nil {
				return nil, err
			}
			if err := p.expect('='); err != nil {
				return nil, err
			}
			p.skip(false)
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			table[k] = v
			p.skip(true)
			switch p.peek() {
			case ',':
				p.pos++
			case '}':
			default:
				return nil, errTOML
			}
		}
	}
	start := p.pos
	for p.pos < len(p.data) && !strings.ContainsRune(",]}\n#", rune(p.data[p.pos])) {
		p.pos++
	}
	s := strings.TrimSpace(string(p.data[start:p.pos]))
	if s == "" {
		return nil, errTOML
	}
	return s, nil
}

// tomlPackage es un bloque [[package]] con sus subtablas [package.x].
type tomlPackage struct {
	top map[string]any
	sub map[string]map[string]any
}

// readTOMLPackages devuelve los [[package]] del archivo; el resto de tablas se descarta.
func readTOMLPackages(ctx context.Context, b *builder, data []byte) ([]*tomlPackage, error) {
	p := &tomlReader{ctx: ctx, data: data}
	var (
		packages []*tomlPackage
		last     *tomlPackage   // al que pertenecen las subtablas
		table    map[string]any // donde van las claves; nil: se descartan
	)
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p.skip(true)
		if p.pos >= len(p.data) {
			return packages, nil
		}
		if p.peek() == '[' {
			p.pos++
			array := p.peek() == '['
			if array {
				p.pos++
			}
			name, err := p.key()
			if err != nil {
				return nil, err
			}
			if err := p.expect(']'); err != nil {
				return nil, err
			}
			if array {
				if err := p.expect(']'); err != nil {
					return nil, err
				}
			}
			table = nil
			switch sub, isSub := strings.CutPrefix(name, "package."); {
			case name == "package" && array:
				last = nil
				if len(packages) >= maxPackages {
					b.truncated = true
					continue
				}
				last = &tomlPackage{top: map[string]any{}, sub: map[string]map[string]any{}}
				packages = append(packages, last)
				table = last.top
			case isSub && last != nil:
				if last.sub[sub] == nil {
					last.sub[sub] = map[string]any{}
				}
				table = last.sub[sub]
			default:
				last = nil
			}
			continue
		}
		k, err := p.key()
		if err != nil {
			return nil, err
		}
		if err := p.expect('='); err != nil {
			return nil, err
		}
		p.skip(false)
		v, err := p.value(0)
		if err != nil {
			return nil, err
		}
		if table != nil {
			table[k] = v
		}
	}
}

func tomlString(v any) string {
	s, _ := v.(string)
	return s
}
