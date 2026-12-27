package community

// «Citar este proyecto»: se lee el CITATION.cff de la raíz (formato Citation File Format) y se arma la cita en texto y BibTeX.
// El archivo es texto ajeno: se limita en tamaño y en autores, y en BibTeX se escapa.

import (
	"context"
	"strings"
	"unicode"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/yamlguard"
)

// CitationFile es la ruta (en minúsculas) que se busca en la raíz.
const CitationFile = "citation.cff"

// CitationMaxBytes es lo que se lee del archivo.
const CitationMaxBytes = 32 << 10

const (
	citationMaxAuthors = 50
	citationMaxKeys    = 1000 // claves de un diccionario del archivo
)

// ErrBadCitation: el archivo no es un CITATION.cff que se pueda citar.
var ErrBadCitation = idioma.NuevoError(textos.ComunidadDominioCitaNoSeLee)

// Citation es lo que se usa del archivo.
type Citation struct {
	Title   string
	Authors []CitationAuthor
	Version string
	DOI     string
	URL     string
	Year    string
}

// CitationAuthor es una persona (Family y Given) o una entidad (solo Family).
type CitationAuthor struct{ Family, Given string }

// ParseCitation lee el archivo.
func ParseCitation(data []byte) (out Citation, err error) {
	defer ajeno.Red("citation", func(error) { out, err = Citation{}, ErrBadCitation })
	return parseCitationHere(data)
}

func parseCitationHere(data []byte) (Citation, error) {
	var f struct {
		Title   string `yaml:"title"`
		Authors []struct {
			Family string `yaml:"family-names"`
			Given  string `yaml:"given-names"`
			Name   string `yaml:"name"`
		} `yaml:"authors"`
		Version  string `yaml:"version"`
		DOI      string `yaml:"doi"`
		URL      string `yaml:"url"`
		Repo     string `yaml:"repository-code"`
		Released string `yaml:"date-released"`
	}
	if len(data) > CitationMaxBytes {
		return Citation{}, ErrBadCitation
	}
	doc, err := yamlguard.Parse(data, citationMaxKeys)
	if err != nil || !doc.IsZero() && doc.Decode(&f) != nil {
		return Citation{}, ErrBadCitation
	}
	c := Citation{Title: citationValue(f.Title), Version: citationValue(f.Version), DOI: citationValue(f.DOI), URL: citationValue(f.URL)}
	if c.URL == "" {
		c.URL = citationValue(f.Repo)
	}
	if d := citationValue(f.Released); len(d) >= 4 && strings.Trim(d[:4], "0123456789") == "" {
		c.Year = d[:4]
	}
	for _, a := range f.Authors {
		au := CitationAuthor{Family: citationValue(a.Family), Given: citationValue(a.Given)}
		if au.Family == "" {
			au.Family = citationValue(a.Name)
		}
		if au.Family != "" && len(c.Authors) < citationMaxAuthors {
			c.Authors = append(c.Authors, au)
		}
	}
	if c.Title == "" || len(c.Authors) == 0 {
		return Citation{}, ErrBadCitation
	}
	return c, nil
}

// citationValue deja una línea sin caracteres de control, de 300 letras como mucho.
func citationValue(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}

// Text es la cita en una línea, al estilo APA.
func (c Citation) Text() string { return c.TextIn(enEspanol) }

// TextIn es Text en el idioma de ctx.
func (c Citation) TextIn(ctx context.Context) string {
	names := make([]string, len(c.Authors))
	for i, a := range c.Authors {
		names[i] = a.Family
		if a.Given != "" {
			names[i] += ", " + string([]rune(a.Given)[:1]) + "."
		}
	}
	out := strings.Join(names, ", ")
	if c.Year != "" {
		out += " (" + c.Year + ")"
	}
	out += ". " + c.Title
	if c.Version != "" {
		out += textos.ComunidadDominioCitaVersion.T(ctx, c.Version)
	}
	out += "."
	switch {
	case c.DOI != "":
		out += " https://doi.org/" + c.DOI
	case c.URL != "":
		out += " " + c.URL
	}
	return out
}

var bibtexEscape = strings.NewReplacer(`\`, "", "{", "", "}", "", "&", `\&`, "%", `\%`, "$", `\$`, "#", `\#`, "_", `\_`)

// BibTeX es la entrada @software.
func (c Citation) BibTeX() string {
	names := make([]string, len(c.Authors))
	for i, a := range c.Authors {
		if a.Given == "" { // una entidad va entre llaves para que no la partan en nombre y apellido
			names[i] = "{" + bibtexEscape.Replace(a.Family) + "}"
		} else {
			names[i] = bibtexEscape.Replace(a.Family) + ", " + bibtexEscape.Replace(a.Given)
		}
	}
	key := strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return unicode.ToLower(r)
		}
		return -1
	}, c.Authors[0].Family+c.Year)
	if key == "" {
		key = "proyecto"
	}
	var b strings.Builder
	b.WriteString("@software{" + key + ",\n")
	field := func(name, value string) {
		if value != "" {
			b.WriteString("  " + name + " = {" + value + "},\n")
		}
	}
	field("author", strings.Join(names, " and "))
	field("title", bibtexEscape.Replace(c.Title))
	field("year", c.Year)
	field("version", bibtexEscape.Replace(c.Version))
	// DOI y URL van tal cual salvo lo que cerraría el campo.
	plain := strings.NewReplacer(`\`, "", "{", "", "}", "")
	field("doi", plain.Replace(c.DOI))
	field("url", plain.Replace(c.URL))
	b.WriteString("}\n")
	return b.String()
}
