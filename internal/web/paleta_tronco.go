package web

import (
	"errors"
	"log/slog"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// «Ir a un archivo» (tecla t) desde un tronco que no es principal. El índice de rutas es solo de principal, así que se mira la
// lista de archivos de la punta de ese tronco: la misma de la búsqueda, con sus topes de memoria y de turnos.

// otherTrunk es el tronco que se pidió y su punta. ok es false si no se pidió ninguno o ese no existe: se busca en principal.
func (p *palette) otherTrunk() (name string, tip uint64, ok bool) {
	if p.trunk == "" || p.trunk == jigd.Principal || !trunkNameRE.MatchString(p.trunk) {
		return "", 0, false
	}
	t, found, err := p.s.trunkInfo(p.ctx, p.Cur.Project, p.trunk)
	if err != nil || !found {
		return "", 0, false
	}
	return t.Name, t.Tip, true
}

func (p *palette) goToTrunkFile(name string, tip uint64) {
	const busy = "El servidor está ocupado. Vuelve a probar en unos segundos."
	query, err := codesearch.ParseNames(p.Raw)
	if err != nil {
		p.note = "Escribe parte del nombre o de la ruta del archivo. Con ruta: se acota la carpeta."
		return
	}
	if tip == 0 {
		p.note = "Ese tronco todavía no tiene archivos."
		return
	}
	ctx, release, err := tope.Heavy.TryReserve(jigd.WithTrunk(p.ctx, name), capped(searchMemory))
	if err != nil {
		p.note = busy
		return
	}
	defer release()
	snap, done, err := p.s.textSnapshot(ctx, p.Cur.Project, tip)
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		p.note = "Este proyecto tiene demasiados archivos para buscar por nombre en otro tronco."
		return
	case errors.Is(err, codesearch.ErrListBusy):
		p.note = busy
		return
	case err != nil:
		slog.WarnContext(p.ctx, "paleta: no se pudieron listar los archivos del tronco", "proyecto", p.Cur.Project.Slug, "error", err)
		p.note = "No se pudieron buscar los archivos."
		return
	}
	defer done()
	hits, total, err := codesearch.Named(ctx, snap.Files, query, paletteGoToFiles)
	if err != nil {
		p.note = busy
		return
	}
	terms := make([]string, len(query.Words))
	for i, w := range query.Words {
		terms[i] = strings.ToLower(w)
	}
	l := vbase.CodeLinks{Base: p.Cur.Base(), Trunk: name, Tx: tip, AtTip: true}
	var items []PaletteItem
	for _, f := range hits {
		items = append(items, PaletteItem{T: f.Path, S: "Tronco " + name, H: l.File(f.Path), I: "file", M: true, P: fileScore(terms, f.Path)})
	}
	p.Add("archivos", "Archivos", items)
	switch {
	case total == 0:
		p.note = "Ningún archivo del tronco " + name + " cumple."
	case total > len(hits):
		p.note = "Hay más archivos que coinciden: escribe un poco más."
	}
}
