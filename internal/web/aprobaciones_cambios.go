package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"jighub/internal/approvals"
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
	held, err := approvals.ReadHeld(jigd.WithTrunk(r.Context(), trunk), s.jd, p.JigdProject, id, one)
	if errors.Is(err, approvals.ErrNotFound) {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	a := held.Approval
	row := approvalRowOf(a)
	vm := HeldVM{Page: pg, ID: id, Trunk: trunk, Motive: a.Motive, Agent: a.Agent, Task: a.Task, Why: row.Why(), State: a.State,
		Supported: held.Supported, Added: held.Added, Removed: held.Removed, Hidden: held.Hidden, One: one}
	for _, f := range held.Files {
		file := HeldFile{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Note: f.Note, Similarity: f.Similarity, Uncounted: f.Uncounted}
		switch {
		case f.Diff != "":
			file.Lines, file.Cut = diffLines(f.Diff)
		case f.Note == "" && !f.Withheld && one == "" && f.Added+f.Removed > 0:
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
