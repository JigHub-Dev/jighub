package web

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
)

// Código en un marcador: `/descargar/<marcador>.zip|.tar.gz` baja el @N al que apunta, y `@marcador` vale donde va un `@N` en las
// direcciones de Código y en «Ir a otro cambio». Las páginas redirigen a la dirección con `@N`: hay una sola forma de cada vista.

// isMarkerName dice si name puede ser un marcador: uno personalizado o uno de los del servidor (también `punta`).
func isMarkerName(name string) bool {
	return trunks.Reservados[name] || trunks.ValidMarkerName(name) == nil
}

// findMarker busca un marcador en el tronco del contexto. names son los que hay, para decirlo cuando el pedido no está. `punta` no
// sale en la lista: quien llama la trata aparte.
func (s *Server) findMarker(ctx context.Context, p store.Project, name string) (m trunks.Marker, names []string, found bool, err error) {
	ms, err := s.trunks.Markers(ctx, p, trunks.PrincipalState{})
	if err != nil {
		return trunks.Marker{}, nil, false, err
	}
	for _, c := range ms {
		if c.Name == name {
			return c, nil, true, nil
		}
		names = append(names, c.Label())
	}
	return trunks.Marker{}, names, false, nil
}

// maxMarcadoresDichos es cuántos marcadores nombra el 404 antes de resumir.
const maxMarcadoresDichos = 10

// noMarker responde el 404 de un marcador que no existe (o de `@verde` cuando todavía no hay verde).
func (s *Server) noMarker(w http.ResponseWriter, r *http.Request, name string, names []string) {
	head, detail := marcadorAusenteIn(r.Context(), name, names)
	s.fail(w, r, http.StatusNotFound, head, detail)
}

// marcadorAusente es lo que se dice de un marcador que no existe, en español.
func marcadorAusente(name string, names []string) (head, detail string) {
	return marcadorAusenteIn(codigoEditarES, name, names)
}

// marcadorAusenteIn es marcadorAusente en el idioma de ctx.
func marcadorAusenteIn(ctx context.Context, name string, names []string) (head, detail string) {
	if trunks.Reservados[name] {
		return textos.CodigoEditarMarcadorVacio.T(ctx, name), textos.CodigoEditarMarcadorPone.T(ctx)
	}
	detail = textos.CodigoEditarSinMarcadores.T(ctx)
	if n := len(names); n > 0 {
		rest := ""
		if n > maxMarcadoresDichos {
			names, rest = names[:maxMarcadoresDichos], textos.CodigoEditarYMas.T(ctx, n-maxMarcadoresDichos)
		}
		detail = textos.CodigoEditarLosQueHay.T(ctx, strings.Join(names, ", "), rest)
	}
	return textos.CodigoEditarNoHayMarcador.T(ctx, name), detail
}

// markerSegment lee un primer segmento `@marcador` de una ruta de Código. `@35` no lo es: un nombre empieza con letra.
func markerSegment(raw string) (string, bool) {
	first, _, _ := strings.Cut(strings.TrimPrefix(raw, "/"), "/")
	name, ok := strings.CutPrefix(first, "@")
	if !ok || !isMarkerName(name) {
		return "", false
	}
	return name, true
}

// redirectMarker manda `/{org}/{proj}/<vista>/@marcador/ruta` a la misma dirección con el @N al que apunta ahora (sin segmento para
// `@punta`). Un marcador móvil cambia de @N: esa redirección no se guarda.
func (s *Server) redirectMarker(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, name string) {
	segs := strings.Split(r.URL.EscapedPath(), "/") // "", org, proj, vista, @marcador, ruta…
	if len(segs) < 5 {
		s.notFound(w, r)
		return
	}
	if name == "punta" {
		w.Header().Set("Cache-Control", "no-store")
		segs = append(segs[:4], segs[5:]...)
		if len(segs) == 4 {
			segs = append(segs, "") // `/arbol/` es la raíz
		}
	} else {
		m, names, found, err := s.findMarker(r.Context(), ref.Project, name)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if !found {
			s.noMarker(w, r, name, names)
			return
		}
		if m.Kind != "fixed" {
			w.Header().Set("Cache-Control", "no-store")
		}
		segs[4] = vbase.RefSeg("", m.Tx)
	}
	to := strings.Join(segs, "/")
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// parseMarkerRef lee lo que se escribe en «Ir a otro cambio» cuando no es un @N: `produccion` o `@produccion`. En otro tronco el
// formulario manda `?tronco=`; `tronco@marcador` no existe, porque `tronco@algo` es la forma de un @N de otro tronco.
func parseMarkerRef(raw string) (string, bool) {
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
	if !isMarkerName(name) {
		return "", false
	}
	return name, true
}
