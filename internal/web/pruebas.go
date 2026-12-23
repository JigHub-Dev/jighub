package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// loadCoverage dice cómo cubrió el verificador un @N (`tests`, P4.5). La posición cambia con las corridas, así que se guarda poco.
func (s *Server) loadCoverage(ctx context.Context, p store.Project, tx uint64) (jigd.Coverage, error) {
	return memo(s.cache, "cov:"+jigKey(p)+":"+strconv.FormatUint(tx, 10), 10*time.Second, func() (jigd.Coverage, error) {
		return s.jd.Tests(ctx, p.JigdProject, tx)
	})
}

func (s *Server) changeTests(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.changePage(w, r, ref, u, "pruebas")
}

// coveredByGreen: jig responde `after_green` hasta para cambios que el verde ya incluye cuando no conserva las corridas
// (PETICIONES-A-JIG J5). El verde del tronco manda, como en la cabecera del cambio y en el resumen.
func coveredByGreen(c jigd.Coverage, st *Status) jigd.Coverage {
	// Lo que jig da por revertido y volvió (se revirtió su reversión) no lo está.
	if st != nil && st.Restored[c.Tx] {
		c.RevertedBy = nil
		if c.Position == "reverted" {
			c.Position = "after_green"
		}
	} else if st != nil && st.Reverts[c.Tx] != 0 && c.RevertedBy != nil {
		by := st.Reverts[c.Tx]
		c.RevertedBy = &by
	}
	if st != nil && c.Position == "after_green" && c.FailedIn == nil && c.Tx <= st.Green {
		c.Position = "before_green"
	}
	return c
}

// runTxt nombra una corrida: su número, su alcance y la punta que probó.
func runTxt(r jigd.Run) string {
	return fmt.Sprintf("%d · %s · @%d", r.RunID, scopeTxt(r.Scope), r.Tip)
}

// positionTxt explica en una frase dónde está el cambio respecto al verde. jig da por revertido también lo que se deshizo a mano:
// que fue el servidor solo se dice si st lo sabe.
func positionTxt(c jigd.Coverage, st *Status) (kind, label, detail string) {
	switch c.Position {
	case "before_green":
		return "ok", "cubierto por el verde", "Una corrida que pasó ya lo incluye."
	case "reverted":
		if st != nil && st.ByVerifier[st.Reverts[c.Tx]] {
			return "peligro", "revertido", "Las pruebas fallaron y el servidor lo revirtió."
		}
		return "peligro", "revertido", "Se deshizo en el tronco."
	}
	if c.FailedIn != nil {
		return "aviso", "una corrida que falló lo juzgó", "Todavía no lo cubre ninguna corrida que pase."
	}
	if st != nil && st.sinRunner() {
		return "neutro", "sin probar", st.avisoSinRunner()
	}
	return "neutro", "sin probar", "Ninguna corrida lo ha cubierto todavía."
}
