package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo que cambiaría un cambio retenido, para quien lo va a decidir. No está en el tronco: lo da jig con `approval` y `diff`. Solo lo ven
// los miembros, como las aprobaciones.

var heldIDRE = regexp.MustCompile(`^A[0-9]{1,9}$`)

// HeldVM es la pantalla de los cambios de una retención.
type HeldVM struct {
	Page
	ID, Trunk              string
	Motive, Agent, Task    string
	Why                    []string
	State                  string
	Supported              bool // false: el jigd no da el contenido
	Files                  []HeldFile
	Added, Removed, Hidden int
	One                    string // el archivo pedido, si se pidió uno
}

// HeldFile es un archivo del cambio retenido.
type HeldFile struct {
	Path, OldPath, Op string
	Added, Removed    int
	Similarity        int  // % en común de un renombre; 0 si no lo es
	Uncounted         bool // jig no contó líneas: no se enseña «+N −N»
	Lines             []DiffLine
	Cut               int    // líneas que no se pintan
	Note              string // por qué no hay texto
	Alone             string // la página con solo este archivo, si aquí va sin texto
}

func heldHref(base, trunk, id string) string {
	href := base + "/aprobaciones/" + id + "/cambios"
	if trunk != "" {
		href += "?destino=" + url.QueryEscape(trunk)
	}
	return href
}

// heldVisible dice si jigd da el contenido de esa retención. Si lo anuncia en `ping` no se prueba una por una.
func (s *Server) heldVisible(ctx context.Context, p store.Project, trunk, id string) bool {
	if s.jd.AnnouncesHeldDiff(ctx) {
		return true
	}
	ok, err := memo(s.cache, "approvals:"+jigKey(p)+":ve:"+trunk+":"+id, 30*time.Second, func() (bool, error) {
		_, ok, err := s.jd.HeldDiff(jigd.WithTrunk(ctx, trunk), p.JigdProject, id, "", true)
		return ok, err
	})
	return ok && err == nil
}

func (s *Server) approvalChanges(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	p, id := ref.Project, r.PathValue("id")
	if u == nil || !s.isMember(r.Context(), p, u) || !heldIDRE.MatchString(id) {
		s.notFound(w, r)
		return
	}
	trunk := strings.TrimSpace(r.URL.Query().Get("destino"))
	if trunk == jigd.Principal {
		trunk = ""
	}
	one, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(r.Context(), ref, u, "aprobaciones", "Cambios de "+id, Crumb{Label: "Aprobaciones", Href: ref.Base() + "/aprobaciones"}, Crumb{Label: id})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	ctx := jigd.WithTrunk(r.Context(), trunk)
	a, err := s.jd.Approval(ctx, p.JigdProject, id)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	d, ok, err := s.jd.HeldDiff(ctx, p.JigdProject, id, one, false)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	row := approvalRowOf(a)
	vm := HeldVM{Page: pg, ID: id, Trunk: trunk, Motive: a.Motive, Agent: a.Agent, Task: a.Task, Why: row.Why(), State: a.State,
		Supported: ok, Added: d.Added, Removed: d.Removed, Hidden: d.Hidden, One: one}
	for _, f := range d.Files {
		file := HeldFile{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Note: f.Note, Similarity: f.Similarity}
		// Un archivo con `note` no tiene líneas contadas, y un renombre sin cambios no tiene ninguna: «+0 −0» diría otra cosa.
		moved := f.Op == "rename" && f.Diff == "" && f.Note == "" && !f.Binary && f.Added+f.Removed == 0
		file.Uncounted = moved || f.Diff == "" && (f.Note != "" || f.Binary)
		if f.Diff != "" {
			if text, safe := claves.RedactFile(f.Diff); safe {
				file.Lines, file.Cut = diffLines(text)
			} else {
				file.Note = "Tiene demasiadas cadenas que parecen claves: no se enseña nada de este archivo."
			}
		} else if f.Binary && f.Note == "" {
			file.Note = "Archivo binario: no hay líneas que enseñar."
		} else if moved {
			file.Note = "Solo cambió de ruta: el contenido es el mismo."
		} else if one == "" && f.Added+f.Removed > 0 {
			file.Alone = heldHref(ref.Base(), trunk, id)
			sep := "?"
			if trunk != "" {
				sep = "&"
			}
			file.Alone += sep + "archivo=" + url.QueryEscape(f.Path)
		}
		vm.Files = append(vm.Files, file)
	}
	s.render(w, r, http.StatusOK, heldPage(vm))
}
