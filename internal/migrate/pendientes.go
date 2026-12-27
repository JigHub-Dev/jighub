package migrate

// Lo que, al terminar una migración, sigue apuntando al origen y deja de abrir el día que se borre el repositorio viejo. Se
// mira en los textos guardados cada vez que se pide, así que refleja lo que hay ahora; el porqué de cada archivo sale de
// las notas. El código y los archivos del repositorio no se miran.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issueimport"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	maxPendingLinks = 500
	maxPendingTexts = 5000
)

// PendingLink es una dirección del origen que un texto del proyecto todavía enlaza.
type PendingLink struct {
	Where  string // «Issue #3»
	Path   string // dónde abrirlo aquí; vacío si no tiene página
	URL    string
	File   bool // un archivo subido allí; si no, una página del origen
	Reason string
}

// Pending es el informe. Total cuenta también lo que no cabe en Links; Partial dice que había más textos de los que se miran.
type Pending struct {
	Links   []PendingLink
	Total   int
	Partial bool
}

// originMarks son las formas en que empieza, sin el esquema y en minúsculas, lo que vive en el origen: repos admite detrás
// solo «/», «?», «#» o nada; prefixes, cualquier cosa.
type originMarks struct{ repos, prefixes []string }

func marksOf(provider, source string) originMarks {
	src := strings.ToLower(strings.Trim(source, "/"))
	host, repo, _ := strings.Cut(src, "/")
	m := originMarks{repos: []string{src, src + ".git"}}
	switch provider {
	case "github":
		m.prefixes = []string{"user-images.githubusercontent.com/", "private-user-images.githubusercontent.com/",
			"github.com/user-attachments/", "raw.githubusercontent.com/" + repo + "/"}
	case "gitlab":
		m.prefixes = []string{host + "/-/project/"}
	case "gitea":
		// Los adjuntos cuelgan de la instalación, dos tramos por encima del repositorio.
		if parts := strings.Split(src, "/"); len(parts) >= 3 {
			m.prefixes = []string{strings.Join(parts[:len(parts)-2], "/") + "/attachments/"}
		}
	}
	return m
}

func (o originMarks) match(link string) bool {
	_, rest, ok := strings.Cut(strings.ToLower(link), "://")
	if !ok {
		return false
	}
	rest = strings.TrimPrefix(rest, "www.")
	for _, p := range o.prefixes {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	for _, r := range o.repos {
		if after, ok := strings.CutPrefix(rest, r); ok && (after == "" || strings.IndexByte("/?#", after[0]) >= 0) {
			return true
		}
	}
	return false
}

// patterns son las marcas como patrones de ILIKE. Solo acotan la búsqueda: quien decide es match.
func (o originMarks) patterns() []string {
	esc := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	var out []string
	for _, m := range append(slices.Clone(o.repos), o.prefixes...) {
		out = append(out, "%"+esc.Replace(m)+"%")
	}
	return out
}

var fileMarks = []string{"/uploads/", "/attachments/", "/files/", "/user-attachments/", "githubusercontent.com/", "/releases/download/",
	"/wiki/raw/", "/raw/", "/downloads/", "/-/package_files/"}

func looksLikeFile(link string) bool {
	low := strings.ToLower(link)
	return slices.ContainsFunc(fileMarks, func(m string) bool { return strings.Contains(low, m) })
}

// withoutProvenance quita las líneas que jighub escribió al importar para decir de dónde viene cada texto: esos enlaces al
// original son a propósito.
func withoutProvenance(body string) string {
	lines := strings.Split(body, "\n")
	out := lines[:0]
	for _, l := range lines {
		if !strings.HasPrefix(l, "*Importad") && !strings.HasPrefix(l, "*Comentario de ") { // idioma: no (marca para reconocer líneas)
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// pendingList junta los enlaces sin repetir el mismo en el mismo sitio.
type pendingList struct {
	marks   originMarks
	reasons map[string]string
	seen    map[[2]string]bool
	files   []PendingLink
	pages   []PendingLink
}

func (l *pendingList) add(where, path, body string) {
	for _, link := range issueimport.Links(withoutProvenance(body)) {
		if !l.marks.match(link) || l.seen[[2]string{where, link}] {
			continue
		}
		l.seen[[2]string{where, link}] = true
		p := PendingLink{Where: where, Path: path, URL: link, Reason: l.reasons[link]}
		p.File = p.Reason != "" || looksLikeFile(link)
		if p.Reason == "" {
			p.Reason = textos.EntregaCEsUnaPagina.En(idioma.ES)
			if p.File {
				p.Reason = textos.EntregaCArchivoNoCopiado.En(idioma.ES)
			}
		}
		if p.File {
			l.files = append(l.files, p)
		} else {
			l.pages = append(l.pages, p)
		}
	}
}

// report pone delante los archivos, que son lo que se pierde.
func (l *pendingList) report() Pending {
	all := append(l.files, l.pages...)
	return Pending{Total: len(all), Links: all[:min(len(all), maxPendingLinks)]}
}

// In es el informe con sus frases en el idioma de ctx, para la web. La API y jh reciben el de StillAtOrigin, en español.
func (p Pending) In(ctx context.Context) Pending {
	es := textos.EntregaAES()
	links := slices.Clone(p.Links)
	for i, l := range links {
		for _, place := range []idioma.Con1[string]{textos.EntregaCLugarCambio, textos.EntregaCLugarDiscusion, textos.EntregaCLugarVersion} {
			if name, ok := strings.CutPrefix(l.Where, place.T(es, "")); ok {
				links[i].Where = place.T(ctx, name)
				break
			}
		}
		for _, why := range []idioma.Texto{textos.EntregaCEsUnaPagina, textos.EntregaCArchivoNoCopiado} {
			if l.Reason == why.En(idioma.ES) {
				links[i].Reason = why.T(ctx)
			}
		}
	}
	p.Links = links
	return p
}

func pendingPlace(base string, r store.ListTextsPointingAtOriginRow) (where, path string) {
	switch r.SubjectKind {
	case "issue":
		return "Issue #" + r.SubjectKey, base + "/issues/" + r.SubjectKey
	case "land":
		return textos.EntregaCLugarCambio.T(textos.EntregaAES(), r.SubjectKey), base + "/cambio/" + r.SubjectKey
	case "discussion":
		return textos.EntregaCLugarDiscusion.T(textos.EntregaAES(), r.SubjectKey), base + "/discusiones/" + r.SubjectKey
	case "wiki":
		return "Wiki: " + r.WikiTitle, base + "/wiki/" + r.WikiSlug
	}
	return r.SubjectKind + " " + r.SubjectKey, ""
}

// StillAtOrigin es el informe de una migración terminada, para quien puede cambiar los ajustes de su proyecto. Para los
// demás, y mientras la migración sigue viva, ok es false.
func (s *Service) StillAtOrigin(ctx context.Context, actor authz.Actor, m store.Migration) (out Pending, ok bool, err error) {
	if Live(m.State) || m.ProjectID == nil {
		return out, false, nil
	}
	p, err := s.Q.GetProjectByID(ctx, *m.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	} else if err != nil {
		return out, false, err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	if !s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
		return out, false, nil
	}
	org, err := s.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return out, false, err
	}
	base := "/" + org.Slug + "/" + p.Slug
	list := pendingList{marks: marksOf(m.Provider, m.Source), reasons: map[string]string{}, seen: map[[2]string]bool{}}
	notes, err := s.Q.ListMigrationFileNotes(ctx, store.ListMigrationFileNotesParams{ProjectID: p.ID, Source: m.Source})
	if err != nil {
		return out, false, err
	}
	for _, n := range notes {
		if _, ok := list.reasons[n.Url]; !ok {
			list.reasons[n.Url] = n.Message
		}
	}
	texts, err := s.Q.ListTextsPointingAtOrigin(ctx, store.ListTextsPointingAtOriginParams{ProjectID: p.ID, Patterns: list.marks.patterns(), MaxRows: maxPendingTexts})
	if err != nil {
		return out, false, err
	}
	for _, t := range texts {
		where, path := pendingPlace(base, t)
		list.add(where, path, t.Body)
	}
	rels, err := s.Q.ListReleaseNotesPointingAtOrigin(ctx, store.ListReleaseNotesPointingAtOriginParams{ProjectID: p.ID, Patterns: list.marks.patterns()})
	if err != nil {
		return out, false, err
	}
	for _, r := range rels {
		list.add(textos.EntregaCLugarVersion.T(textos.EntregaAES(), r.Tag), base+"/versiones/"+r.Tag, r.NotesMd)
	}
	out = list.report()
	out.Partial = len(texts) == maxPendingTexts
	return out, true, nil
}
