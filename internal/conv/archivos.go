package conv

// Los adjuntos que no son imágenes, copiados del origen al importar. El texto los nombra con «-/archivo/<id>» y se guardan
// junto a las imágenes (imagenes.go): los ve quien puede leer ese texto y se van con él. Siempre se entregan como descarga.

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/nombres"
)

// IssueFilePath es cómo se escribe en un texto un archivo copiado.
func IssueFilePath(id uuid.UUID) string { return "-/archivo/" + id.String() }

// maxFileName es el nombre de descarga más largo, en letras, sin contar la extensión que se recorta.
const maxFileName = 120

// FileName deja el nombre que trae un archivo de fuera como se puede guardar y escribir en un texto: sin carpetas, sin
// caracteres de control o invisibles y sin lo que rompería un enlace de markdown. Vacío es que no quedó nada.
func FileName(raw string) string {
	raw = strings.ReplaceAll(strings.ToValidUTF8(raw, ""), `\`, "/")
	name := path.Base(raw)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("[]()<>`\"|*", r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || name == "/" || name == "" || nombres.Hidden(name) {
		return ""
	}
	if utf8.RuneCountInString(name) > maxFileName {
		ext := path.Ext(name)
		if utf8.RuneCountInString(ext) > 16 {
			ext = ""
		}
		r := []rune(strings.TrimSuffix(name, ext))
		name = string(r[:maxFileName-utf8.RuneCountInString(ext)]) + ext
	}
	return name
}

// IssueFile es un archivo copiado, para v, con la misma regla que IssueImage. Una imagen no es un archivo.
func (s *Service) IssueFile(ctx context.Context, project, id uuid.UUID, v Viewer) (name string, data []byte, err error) {
	row, err := s.asset(ctx, project, id, v)
	if err != nil {
		return "", nil, err
	}
	if row.FileName == nil {
		return "", nil, ErrNotFound
	}
	return *row.FileName, row.Data, nil
}

var fileRef = regexp.MustCompile(`-/archivo/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// looseFileRef es cualquier cosa que la ruta de un archivo aceptaría como identificador, como looseImageRef.
var looseFileRef = regexp.MustCompile(`(?i)archivo(?:/|%2f)(?:urn(?::|%3a)uuid(?::|%3a)|\{|%7b)?([0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12})(?:\}|%7d)?`)

// lostFile es lo que queda donde había un archivo que no llegó.
const lostFile = "archivo-no-disponible"

// FileRefs son los archivos copiados que nombra un texto, sin repetir.
func FileRefs(body string) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range fileRef.FindAllStringSubmatch(body, -1) {
		if id, err := uuid.Parse(m[1]); err == nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// RewriteFileRefs es RewriteImageRefs para los archivos: to dice cuál de aquí es cada uno del origen; los demás pierden el
// identificador y lost los cuenta.
func RewriteFileRefs(body string, to func(uuid.UUID) (uuid.UUID, bool)) (out string, lost int) {
	out = looseFileRef.ReplaceAllStringFunc(body, func(ref string) string {
		if id, err := uuid.Parse(looseFileRef.FindStringSubmatch(ref)[1]); err == nil {
			if here, ok := to(id); ok {
				return "archivo/" + here.String()
			}
		}
		lost++
		return lostFile
	})
	return out, lost
}
