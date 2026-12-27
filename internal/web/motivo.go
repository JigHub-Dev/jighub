package web

// Motivo por línea de un diff (motivo.json): quién escribió la línea, en qué @N y por qué. La isla lo pide al detenerse en una
// línea; nunca para el diff entero. Lo hay en un @N, en una propuesta y en la comparación de dos puntos, cada uno con el permiso
// de su diff.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// motivoLinea es el cambio que escribió una línea o, en una línea añadida por una propuesta (que aún no tiene @N), la propuesta.
type motivoLinea struct {
	Tx        uint64 `json:"tx,omitempty"`
	Propuesta int    `json:"propuesta,omitempty"` // entonces Agent es quien la abrió y Motive, su título
	Agent     string `json:"agent"`
	Motive    string `json:"motive"`
	At        int64  `json:"at"` // milisegundos Unix; 0 si jig no lo sabe
	Href      string `json:"href"`
	// Saltado es el cambio de solo formato que se saltó para llegar a Tx.
	Saltado uint64 `json:"saltado,omitempty"`
	// Cada: la respuesta vale solo para la línea preguntada, no para todas las añadidas.
	Cada bool `json:"cada,omitempty"`
}

// motiveQuery lee `?archivo=&linea=&lado=`. Con lado=viejo (contexto y quitadas) linea es el número viejo y archivo, la ruta de
// antes del cambio. Si faltan, ya respondió y devuelve ok=false.
func (s *Server) motiveQuery(w http.ResponseWriter, r *http.Request) (rel string, line int, side string, ok bool) {
	q := r.URL.Query()
	rel, err := cleanPath(q.Get("archivo"))
	line, lineErr := strconv.Atoi(q.Get("linea"))
	side = q.Get("lado")
	if err != nil || rel == "" || lineErr != nil || line < 1 || (side != "viejo" && side != "nuevo") {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.ProyectoVariosFaltaLinea.T(r.Context())})
		return "", 0, "", false
	}
	return rel, line, side, true
}

// changeLineMotive es motivo.json de un @N: con lado=nuevo la línea es suya y con lado=viejo se pregunta a `blame` en el padre.
func (s *Server) changeLineMotive(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	rel, line, side, ok := s.motiveQuery(w, r)
	if !ok {
		return
	}
	ctx, p := r.Context(), ref.Project
	show, err := memo(s.cache, fmt.Sprintf("show:%s:%d", s.llave(ctx, p), tx), forever, func() (jigd.Show, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second) // otra petición puede esperar esta respuesta
		defer cancel()
		return s.jd.Show(cctx, p.JigdProject, tx)
	})
	if err != nil {
		s.motiveFail(ctx, w, err)
		return
	}
	cache := cacheSoloPublico(p, "private, max-age=86400")
	if side == "viejo" {
		s.motiveAt(ctx, w, ref, rel, line, show.Parent, cache, false) // Parent 0: el primer cambio no tiene líneas anteriores
		return
	}
	// Un cambio de solo formato no es quien escribió sus líneas: cada una puede venir de un sitio.
	if list, _ := s.ignored(ctx, p); list[tx] {
		s.motiveAt(ctx, w, ref, rel, line, tx, cacheSoloPublico(p, "private, max-age=300"), true)
		return
	}
	out := motivoLinea{Tx: show.Tx, Agent: show.Agent, Motive: show.Motive, At: show.TimeUnixMs, Href: ref.TxHref(show.Tx)}
	s.signMotive(ctx, p.ID, &out)
	s.writeMotive(ctx, w, out, cache)
}

// compareLineMotive es motivo.json de /diff-rango/{range}: las líneas añadidas se preguntan a `blame` en @B y las demás, en @A.
func (s *Server) compareLineMotive(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if !ok || a > b {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.ProyectoVariosRangoInvalido.T(r.Context())})
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	rel, line, side, ok := s.motiveQuery(w, r)
	if !ok {
		return
	}
	p := ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil || b > st.Tip {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.ProyectoVariosNoExisteAun.T(ctx)})
		return
	}
	at := b
	if side == "viejo" {
		at = a
	}
	if a == b {
		at = 0 // el mismo punto no enseña ninguna línea
	}
	s.motiveAt(ctx, w, ref, rel, line, at, cacheSoloPublico(p, "private, max-age=86400"), false)
}

// propLineMotive es motivo.json de una propuesta, para la versión `v`, la que pintó la página: con otra no se dice nada, porque
// las líneas pueden ser otras. Una línea añadida aún no tiene @N: es de la propuesta. Las demás son de `blame` en la base de la
// versión, y solo si el archivo de allí es el que se comparó (su huella guardada).
func (s *Server) propLineMotive(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	rel, line, side, ok := s.motiveQuery(w, r)
	if !ok {
		return
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("v")); err != nil || v != pr.Rev {
		s.noMotive(r.Context(), w)
		return
	}
	if side == "nuevo" {
		s.writeMotive(r.Context(), w, motivoLinea{Propuesta: pr.Number, Agent: pr.Author.Handle, Motive: pr.Title,
			Href: ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number)}, "no-store")
		return
	}
	ctx, p := r.Context(), ref.Project
	base, hash, found, err := s.props.OldSide(ctx, pr, rel)
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.ProyectoVariosNoLeerCambiosProp.T(ctx), err)})
		return
	}
	if !found || base == 0 { // en @0 no había nada (y para jig, 0 es la punta)
		s.noMotive(ctx, w)
		return
	}
	got, err := s.contentHashAt(ctx, p, base, rel)
	if err != nil {
		s.motiveFail(ctx, w, err)
		return
	}
	if got != hash {
		s.noMotive(ctx, w)
		return
	}
	s.motiveAt(ctx, w, ref, rel, line, base, "no-store", false)
}

// motiveAt responde quién escribió la línea de rel según `blame` en @tx, del tronco del contexto. Con tx=0 no hay respuesta (y
// `blame` en @0 sería la punta). Los cambios de solo formato que lista el proyecto se saltan, como en la vista de archivo.
func (s *Server) motiveAt(ctx context.Context, w http.ResponseWriter, ref vbase.ProjectRef, rel string, line int, tx uint64, cache string, each bool) {
	if tx == 0 {
		s.noMotive(ctx, w)
		return
	}
	br, err := s.blameMemo(ctx, ref.Project, rel, tx)
	if err != nil {
		s.motiveFail(ctx, w, err)
		return
	}
	for _, rg := range br.Ranges {
		if line < rg.From || line > rg.To {
			continue
		}
		from := tx // origen desconocido: se atribuye a la versión que se mira, como en la vista de archivo
		if rg.Tx != nil {
			from = *rg.Tx
		}
		out := motivoLinea{Tx: from, Agent: rg.Agent, Motive: rg.Motive, At: rg.TimeUnixMs, Href: ref.TxHref(from), Cada: each}
		if older, to, skipped, ok := s.skipLine(ctx, ref.Project, rel, line, tx, br); ok {
			out.Tx, out.Agent, out.Motive, out.At, out.Href, out.Saltado = to, older.Agent, older.Motive, older.TimeUnixMs, ref.TxHref(to), skipped
		}
		s.signMotive(ctx, ref.Project.ID, &out)
		s.writeMotive(ctx, w, out, cache)
		return
	}
	s.noMotive(ctx, w)
}

func (s *Server) writeMotive(ctx context.Context, w http.ResponseWriter, out motivoLinea, cache string) {
	out.Agent, out.Motive = ui.Firma(ctx, out.Agent), mensaje.EnIdioma(ctx, textos.MotivoGuardado(ctx, mensaje.Titulo(out.Motive)))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) noMotive(ctx context.Context, w http.ResponseWriter) {
	s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.ProyectoVariosNoSeSabeQuien.T(ctx)})
}

// motiveFail distingue lo que no va a cambiar (404: la isla no vuelve a preguntar por ese archivo) de un fallo pasajero.
func (s *Server) motiveFail(ctx context.Context, w http.ResponseWriter, err error) {
	if jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) {
		s.noMotive(ctx, w)
		return
	}
	s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.Plain(err)})
}
