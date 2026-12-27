package packages

// npm. Lo que llega es hostil: el documento de publicación trae el .tgz en base64 dentro del JSON, así que se separa al vuelo
// (SplitPublish) sin tenerlo entero en memoria, y el .tgz se recorre sin desempaquetarlo en disco ni ejecutar nada. Los
// metadatos que se enseñan salen del package.json de dentro del archivo, no de lo que diga el documento: así no se puede
// anunciar una cosa e instalar otra.

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
)

const (
	maxSkeleton = 2 << 20 // el documento sin el archivo
	maxDepth    = 64
)

var errBadJSON = invalid("El documento de publicación no es JSON válido.") // idioma: no, va al cliente de paquetes

// SplitPublish lee el documento de `npm publish`. Devuelve el documento con los `data` de `_attachments` vaciados y manda cada
// uno, ya descodificado de base64, a attach (que debe consumirlo entero).
func SplitPublish(r io.Reader, attach func(name string, data io.Reader) error) ([]byte, error) {
	sp := &splitter{in: bufio.NewReaderSize(r, 32<<10), attach: attach}
	if err := sp.value(nil); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errBadJSON
		}
		return nil, err
	}
	return sp.out.Bytes(), nil
}

type splitter struct {
	in     *bufio.Reader
	out    bytes.Buffer
	attach func(string, io.Reader) error
}

func (s *splitter) next() (byte, error) {
	for {
		c, err := s.in.ReadByte()
		if err != nil {
			return 0, err
		}
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			return c, nil
		}
	}
}

func (s *splitter) put(c byte) error {
	if s.out.Len() >= maxSkeleton {
		return tooBig("Los metadatos de la publicación pasan de %s.", human(maxSkeleton)) // idioma: no, va al cliente de paquetes
	}
	s.out.WriteByte(c)
	return nil
}

// str copia una cadena cuya comilla inicial ya se leyó y la devuelve descodificada.
func (s *splitter) str() (string, error) {
	start := s.out.Len()
	if err := s.put('"'); err != nil {
		return "", err
	}
	for {
		c, err := s.in.ReadByte()
		if err != nil {
			return "", err
		}
		if err := s.put(c); err != nil {
			return "", err
		}
		switch c {
		case '\\':
			e, err := s.in.ReadByte()
			if err != nil {
				return "", err
			}
			if err := s.put(e); err != nil {
				return "", err
			}
		case '"':
			var v string
			if json.Unmarshal(s.out.Bytes()[start:], &v) != nil {
				return "", errBadJSON
			}
			return v, nil
		}
	}
}

func (s *splitter) value(keys []string) error {
	if len(keys) > maxDepth {
		return errBadJSON
	}
	c, err := s.next()
	if err != nil {
		return err
	}
	switch c {
	case '{', '[':
		return s.container(keys, c)
	case '"':
		if len(keys) == 3 && keys[0] == "_attachments" && keys[2] == "data" {
			return s.data(keys[1])
		}
		_, err := s.str()
		return err
	}
	// número, true, false o null
	if err := s.put(c); err != nil {
		return err
	}
	for {
		b, err := s.in.Peek(1)
		if err != nil || strings.IndexByte(",}] \n\r\t", b[0]) >= 0 {
			return nil
		}
		c, _ := s.in.ReadByte()
		if err := s.put(c); err != nil {
			return err
		}
	}
}

func (s *splitter) container(keys []string, open byte) error {
	end := byte('}')
	if open == '[' {
		end = ']'
	}
	if err := s.put(open); err != nil {
		return err
	}
	c, err := s.next()
	if err != nil {
		return err
	}
	if c == end {
		return s.put(end)
	}
	if err := s.in.UnreadByte(); err != nil {
		return err
	}
	for {
		key := ""
		if open == '{' {
			q, err := s.next()
			if err != nil {
				return err
			}
			if q != '"' {
				return errBadJSON
			}
			if key, err = s.str(); err != nil {
				return err
			}
			colon, err := s.next()
			if err != nil {
				return err
			}
			if colon != ':' {
				return errBadJSON
			}
			if err := s.put(':'); err != nil {
				return err
			}
		}
		if err := s.value(append(keys[:len(keys):len(keys)], key)); err != nil {
			return err
		}
		c, err := s.next()
		if err != nil {
			return err
		}
		switch c {
		case ',':
			if err := s.put(','); err != nil {
				return err
			}
		case end:
			return s.put(end)
		default:
			return errBadJSON
		}
	}
}

// base64Body lee el contenido de una cadena JSON de base64 hasta su comilla. Lo único escapado que puede traer es `\/`.
type base64Body struct {
	in   *bufio.Reader
	done bool
}

func (b *base64Body) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) && !b.done {
		c, err := b.in.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
		switch c {
		case '"':
			b.done = true
		case '\\':
			if e, err := b.in.ReadByte(); err != nil || e != '/' {
				return n, errBadJSON
			}
			p[n] = '/'
			n++
		default:
			p[n] = c
			n++
		}
	}
	if n == 0 && b.done {
		return 0, io.EOF
	}
	return n, nil
}

func (s *splitter) data(name string) error {
	body := &base64Body{in: s.in}
	if err := s.attach(name, base64.NewDecoder(base64.StdEncoding, body)); err != nil {
		var corrupt base64.CorruptInputError
		if errors.As(err, &corrupt) {
			return invalid("El archivo adjunto no es base64 válido.") // idioma: no, va al cliente de paquetes
		}
		return err
	}
	if !body.done {
		return invalid("No se leyó entero el archivo adjunto.") // idioma: no, va al cliente de paquetes
	}
	if err := s.put('"'); err != nil {
		return err
	}
	return s.put('"')
}

// Tarball es lo que se saca de un .tgz de npm sin desempaquetarlo.
type Tarball struct {
	Manifest map[string]any
	Readme   string
	Gyp      bool // trae binding.gyp: npm compila al instalar aunque no haya scripts
}

// InspectNPM recorre el .tgz: cuenta archivos y tamaño descomprimido, rechaza rutas que se salgan y enlaces, y lee solo el
// package.json y el README.
func InspectNPM(r io.Reader) (Tarball, error) {
	return inspect(r, MaxTarEntries, MaxUnpacked)
}

func inspect(r io.Reader, maxEntries int, maxBytes int64) (Tarball, error) {
	var out Tarball
	bad := invalid("El archivo no es un .tgz de npm válido.") // idioma: no, va al cliente de paquetes
	gz, err := gzip.NewReader(r)
	if err != nil {
		return out, bad
	}
	// El tope cuenta todo lo que sale de gzip, también cabeceras y relleno.
	limited := &io.LimitedReader{R: gz, N: maxBytes + 1}
	tr := tar.NewReader(limited)
	root := ""
	for n := 0; ; n++ {
		h, err := tr.Next()
		if limited.N <= 0 {
			return out, tooBig("El paquete descomprimido pasa de %s. %s", human(maxBytes), shrinkNPM) // idioma: no, va al cliente de paquetes
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, bad
		}
		if n >= maxEntries {
			return out, tooBig("El paquete trae más de %d archivos. %s", maxEntries, shrinkNPM) // idioma: no, va al cliente de paquetes
		}
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg:
		default:
			return out, invalid("El paquete trae enlaces o archivos especiales: solo se admiten archivos y carpetas.") // idioma: no, va al cliente de paquetes
		}
		name := strings.TrimPrefix(h.Name, "./")
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") || path.Clean(name) != name ||
			name == ".." || strings.HasPrefix(name, "../") {
			return out, invalid("El paquete trae una ruta que no se admite: %q.", clip(name)) // idioma: no, va al cliente de paquetes
		}
		dir, rest, found := strings.Cut(name, "/")
		if !found {
			return out, bad
		}
		if root == "" {
			root = dir
		}
		if dir != root {
			return out, invalid("Todo el paquete tiene que ir dentro de una sola carpeta.") // idioma: no, va al cliente de paquetes
		}
		// Donde no se distinguen mayúsculas (macOS, Windows, que además ignora puntos y espacios finales) otro nombre
		// puede escribir encima del que se comprobó.
		folded := strings.TrimRight(rest, ". ")
		folded, _, _ = strings.Cut(folded, ":")
		if rest != "package.json" && strings.EqualFold(folded, "package.json") {
			return out, invalid("El paquete trae %q, que en algunos sistemas sustituye a package.json.", clip(rest)) // idioma: no, va al cliente de paquetes
		}
		out.Gyp = out.Gyp || strings.EqualFold(folded, "binding.gyp")
		switch {
		case rest == "package.json":
			if out.Manifest != nil {
				return out, invalid("El paquete trae dos package.json.") // idioma: no, va al cliente de paquetes
			}
			if h.Size > MaxManifest {
				return out, tooBig("package.json pasa de %s.", human(MaxManifest)) // idioma: no, va al cliente de paquetes
			}
			raw, err := io.ReadAll(io.LimitReader(tr, MaxManifest))
			if err != nil || json.Unmarshal(raw, &out.Manifest) != nil || out.Manifest == nil {
				return out, invalid("El package.json del paquete no es un objeto JSON válido.") // idioma: no, va al cliente de paquetes
			}
		case strings.EqualFold(rest, "README.md") || out.Readme == "" && strings.EqualFold(rest, "README"):
			raw, err := io.ReadAll(io.LimitReader(tr, MaxReadme))
			if err != nil {
				return out, bad
			}
			out.Readme = strings.ToValidUTF8(strings.ReplaceAll(string(raw), "\x00", ""), "")
		}
	}
	// Lo que quede tras el final del tar (relleno) también se cuenta y se comprueba la suma de gzip.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return out, bad
	}
	if limited.N <= 0 {
		return out, tooBig("El paquete descomprimido pasa de %s. %s", human(maxBytes), shrinkNPM) // idioma: no, va al cliente de paquetes
	}
	if out.Manifest == nil {
		return out, invalid("El paquete no trae package.json.") // idioma: no, va al cliente de paquetes
	}
	return out, nil
}

// CleanManifest deja el manifiesto que se guarda: sin las claves de npm (`_…`), sin `dist` ni `readme`, sin caracteres nulos
// (jsonb no los admite) y con `hasInstallScript` cuando instalarlo ejecutaría algo en la máquina de quien instala.
func CleanManifest(m map[string]any, gyp bool) (json.RawMessage, error) {
	out := map[string]any{}
	for k, v := range m {
		if strings.HasPrefix(k, "_") || k == "dist" || k == "readme" || k == "hasInstallScript" {
			continue
		}
		out[k] = v
	}
	if gyp {
		out["hasInstallScript"] = true
	}
	if scripts, ok := out["scripts"].(map[string]any); ok {
		for _, k := range []string{"preinstall", "install", "postinstall"} {
			if scripts[k] != nil {
				out["hasInstallScript"] = true
			}
		}
	}
	raw, err := json.Marshal(out)
	if err != nil || bytes.Contains(raw, []byte(`\u0000`)) {
		return nil, invalid("package.json lleva caracteres que no se admiten.") // idioma: no, va al cliente de paquetes
	}
	if len(raw) > MaxManifest {
		return nil, tooBig("package.json pasa de %s.", human(MaxManifest)) // idioma: no, va al cliente de paquetes
	}
	return raw, nil
}

// CheckIntegrity compara con lo que el cliente dijo (`dist.shasum` y `dist.integrity`), si lo dijo.
func CheckIntegrity(f *Staged, shasum, integrity string) error {
	bad := invalid("La suma del archivo no coincide con la que dice la publicación: se dañó por el camino.") // idioma: no, va al cliente de paquetes
	if shasum != "" && !strings.EqualFold(shasum, f.SHA1) {
		return bad
	}
	for _, part := range strings.Fields(integrity) {
		if v, ok := strings.CutPrefix(part, "sha512-"); ok && v != f.SHA512 {
			return bad
		}
	}
	return nil
}

// KeptVersions lee el documento de `npm unpublish` y dice cuáles de known siguen en `versions`. Va por piezas: no guarda ni
// las claves ni los valores que trae el documento.
func KeptVersions(r io.Reader, known []string) (map[string]bool, error) {
	want := make(map[string]bool, len(known))
	for _, v := range known {
		want[v] = true
	}
	d := json.NewDecoder(r)
	bad := invalid("El documento no es válido.") // idioma: no, va al cliente de paquetes
	kept, found := map[string]bool{}, false
	open := func() bool { t, err := d.Token(); return err == nil && t == json.Delim('{') }
	// skip consume un valor entero sin construirlo.
	skip := func() bool {
		for depth := 0; ; {
			t, err := d.Token()
			if err != nil {
				return false
			}
			switch t {
			case json.Delim('{'), json.Delim('['):
				depth++
			case json.Delim('}'), json.Delim(']'):
				depth--
			}
			if depth == 0 {
				return true
			}
			if depth > maxDepth {
				return false
			}
		}
	}
	if !open() {
		return nil, bad
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, bad
		}
		if key != "versions" {
			if !skip() {
				return nil, bad
			}
			continue
		}
		if !open() {
			return nil, bad
		}
		found = true
		for d.More() {
			v, err := d.Token()
			name, ok := v.(string)
			if err != nil || !ok || !skip() {
				return nil, bad
			}
			if want[name] {
				kept[name] = true
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, bad
		}
	}
	if _, err := d.Token(); err != nil || !found {
		return nil, bad
	}
	return kept, nil
}
