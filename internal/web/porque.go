package web

// «¿Por qué esto es así?» desde la vista de archivo: `/{org}/{proj}/porque/@N/ruta?lineas=10-30` o `?simbolo=Tipo.funcion`.
// jighub no contesta ni llama a ningún modelo: internal/fuentes reúne lo que explica esas líneas y aquí se pinta y se deja
// copiar para el agente de la persona. Quien llega aquí ya puede leer el código (es la misma puerta que la del archivo).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/fuentes"
	"jighub/internal/intentos"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

const porqueMaxSimbolos = 300

func (s *Server) codePorque(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	rel, err := cleanPath(cr.Rest)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ComunCodigo.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, cr.Tx, cr.HasRef)
	if !ok {
		return
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	if r.Header.Get("HX-Request") != "true" { // no es una página: se abre sobre la del archivo
		http.Redirect(w, r, l.File(rel)+"?porque=1", http.StatusSeeOther)
		return
	}
	p := ref.Project
	info, err := s.catMemo(ctx, p, rf.Tx, rel)
	if jigd.IsNotFound(err) || err == nil && info.Kind == "dir" {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	q := r.URL.Query()
	vm := vcodigo.PorqueVM{
		URL:     ref.Base() + "/porque/" + vbase.RefSeg(ref.Trunk, rf.Tx) + "/" + vbase.EscPath(rel),
		Fuente:  q.Get("fuente") == "1",
		Lineas:  strings.TrimSpace(q.Get("lineas")),
		Simbolo: q.Get("simbolo"),
	}
	if !vm.Fuente && (vbase.IsMarkdown(rel) || vbase.IsMarkup(rel)) {
		vm.LineBase = l.File(rel) + "?fuente=1"
	}
	// Las líneas y las funciones solo se ofrecen en lo que se enseña como texto.
	text, readable := s.fileLines(ctx, p, rf.Tx, rel)
	vm.HayLines = readable && len(text) > 0
	if vm.HayLines && ref.Trunk == "" && symbols.LangOf(rel) != "" {
		// El índice de símbolos es el de principal, por el @N en que el archivo cambió por última vez.
		if lt, err := s.q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: rel, Tx: int64(rf.Tx)}); err == nil && lt.Op != "delete" {
			for _, sy := range s.porqueSimbolos(ctx, p, rel, uint64(lt.Tx), info.Size) {
				name := sy.Name
				if sy.Scope != "" {
					name = sy.Scope + "." + sy.Name
				}
				vm.Simbolos = append(vm.Simbolos, vcodigo.PorqueSimbolo{Value: name, Label: name + " · L" + strconv.Itoa(sy.Line)})
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")

	var viewer authz.Actor // sin cuenta, el anónimo
	if u != nil {
		viewer = authz.ActorOf(*u)
	}
	ask := fuentes.Peticion{Project: p, Org: ref.Org.Slug, Slug: p.Slug, Viewer: viewer, Path: rel, Symbol: vm.Simbolo, Trunk: ref.Trunk, Tx: rf.Tx}
	if vm.Simbolo == "" && vm.Lineas != "" {
		a, b, good := quoteSpan(strings.NewReplacer("L", "", "l", "", " ", "").Replace(vm.Lineas))
		if !good || a < 1 {
			vm.Error = textos.PorqueErrorLineas.T(ctx)
			s.render(w, r, http.StatusOK, vcodigo.Porque(vm))
			return
		}
		ask.From, ask.To = a, max(a, b)
	}
	got, err := (&fuentes.Service{Q: s.q, DB: s.pool, JD: s.jd, Symbols: s.symService(),
		Attempts: intentos.Fuente{Q: s.q, Authz: s.authz, JD: s.jd},
		Seguir:   s.api.Writers(0)}).Porque(ctx, ask) // esta página no aparta memoria antes
	switch {
	case errors.Is(err, fuentes.ErrSimbolo):
		vm.Error = textos.PorqueErrorFuncion.T(ctx)
	case errors.Is(err, fuentes.ErrLineas):
		vm.Error = textos.PorqueErrorLineas.T(ctx)
		if vm.HayLines && ask.From > len(text) { // bien escrito, pero el archivo no llega
			vm.Error = textos.PorqueErrorFuera.T(ctx, len(text))
		}
	case jigd.IsNotFound(err):
		s.notFound(w, r)
		return
	case err != nil:
		s.jigdFail(w, r, err)
		return
	}
	if vm.Error != "" {
		s.render(w, r, http.StatusOK, vcodigo.Porque(vm))
		return
	}
	s.porqueFill(ctx, &vm, ref, got)
	vm.Copia = s.porqueCopia(ctx, ref, rel, vm)
	s.render(w, r, http.StatusOK, vcodigo.Porque(vm))
}

// porqueFill reparte las fuentes en los grupos en que se leen, en el orden en que llegan.
func (s *Server) porqueFill(ctx context.Context, vm *vcodigo.PorqueVM, ref vbase.ProjectRef, got fuentes.Respuesta) {
	from, to, at := got.Objetivo.From, got.Objetivo.To, vbase.At(got.Objetivo.Tx)
	switch {
	case vm.Simbolo != "":
		vm.Objetivo, vm.Lineas = textos.PorqueDeFuncion.T(ctx, vm.Simbolo, porqueRango(from, to), at), ""
	case from == 0:
		vm.Objetivo = textos.PorqueDeArchivo.T(ctx, at)
	case from == to:
		vm.Objetivo = textos.PorqueDeLinea.T(ctx, from, at)
	default:
		vm.Objetivo = textos.PorqueDeLineas.T(ctx, porqueRango(from, to), at)
	}
	wrote := textos.PorqueGrupoEscribio
	if from == 0 {
		wrote = textos.PorqueGrupoEscribioArchivo
	}
	// Lo que solo tocó el archivo va al final: es lo que menos explica.
	titles := []string{wrote.T(ctx), textos.PorqueGrupoCita.T(ctx), textos.PorqueGrupoEnlazado.T(ctx), textos.PorqueGrupoIntentos.T(ctx),
		textos.PorqueGrupoMenciona.T(ctx), textos.PorqueGrupoToco.T(ctx)}
	groups := make([]vcodigo.PorqueGrupo, len(titles))
	for i, title := range titles {
		groups[i].Titulo = title
	}
	// Cada cambio se cuenta una vez: sus notas van con él, y lo que se intentó y no quedó, con su reversión, solo en su grupo.
	changes, notes, tried := map[string]fuentes.Fuente{}, map[string]string{}, map[string]bool{}
	for _, f := range got.Fuentes {
		switch f.Clase {
		case fuentes.Cambio:
			changes[f.Ref] = f
		case fuentes.Nota:
			notes[f.Ref] = f.Texto
		case fuentes.Intentado:
			tried[f.Ref] = true
		}
	}
	told := func(f fuentes.Fuente) bool {
		return f.Relacion == fuentes.TocoArchivo && (tried[f.Ref] || f.Deshace != "" && tried[f.Deshace])
	}
	for _, f := range got.Fuentes {
		if f.Clase == fuentes.Cambio && told(f) {
			continue
		}
		if _, ok := changes[f.Ref]; ok && f.Clase == fuentes.Nota {
			continue // va dentro de su cambio, o del intento que lo recoge
		}
		i := 4
		switch {
		case f.Clase == fuentes.Intentado:
			i = 3
		case f.Relacion == fuentes.EscribioLineas:
			i = 0
		case f.Relacion == fuentes.CitaLineas:
			i = 1
		case f.Relacion == fuentes.EnlazadoDeSuCambio:
			i = 2
		case f.Relacion == fuentes.TocoArchivo:
			i = 5
		}
		if f.Clase == fuentes.Doc || f.Clase == fuentes.Wiki {
			f.Titulo, f.Texto = textoLimpio(f.Titulo), textoLimpio(f.Texto)
		}
		v := vcodigo.PorqueFuente{Clase: string(f.Clase), Ref: f.Ref, Titulo: f.Titulo, Texto: f.Texto, Autor: f.Autor, Fecha: f.Fecha,
			From: f.From, To: f.To, URL: f.URL, Entero: i != 5}
		switch f.Clase {
		case fuentes.Cambio:
			v.Notas = notes[f.Ref]
		case fuentes.Intentado:
			// jig añade «(revierte @N)» al motivo de la reversión, y el @N ya va delante.
			v.Texto = strings.Replace(v.Texto, " (revierte "+f.Ref+")", "", 1)
			if change, ok := changes[f.Ref]; ok && told(change) {
				// El título del cambio es su primera línea; el del intento puede traer el motivo entero.
				v.Titulo, v.Buscaba, v.Notas = change.Titulo, change.Texto, notes[f.Ref]
			}
		}
		// Lo que jig o jighub escribieron solos, en el idioma de quien mira.
		if f.Clase == fuentes.Cambio || f.Clase == fuentes.Intentado {
			v.Titulo, v.Notas = textos.MotivoGuardado(ctx, v.Titulo), textos.NotasGuardadas(ctx, v.Notas)
			v.Buscaba = textos.CuerpoGuardado(ctx, v.Buscaba)
			if f.Clase == fuentes.Cambio {
				v.Texto = textos.CuerpoGuardado(ctx, v.Texto)
			} else {
				v.Texto = textos.MotivoGuardado(ctx, v.Texto)
			}
		}
		if f.From > 0 {
			v.Tramos = "L" + strconv.Itoa(f.From)
			if f.To > f.From {
				v.Tramos += "-L" + strconv.Itoa(f.To)
			}
		}
		groups[i].Fuentes = append(groups[i].Fuentes, v)
	}
	for _, g := range groups {
		if len(g.Fuentes) > 0 {
			vm.Grupos = append(vm.Grupos, g)
		}
	}
	for _, part := range got.Parcial {
		switch part {
		case "changes":
			vm.Parcial = append(vm.Parcial, textos.PorqueParcialCambios.T(ctx))
		case "conversations":
			vm.Parcial = append(vm.Parcial, textos.PorqueParcialConversaciones.T(ctx))
		case "documents":
			vm.Parcial = append(vm.Parcial, textos.PorqueParcialDocumentos.T(ctx))
		case "attempts":
			vm.Parcial = append(vm.Parcial, textos.PorqueParcialIntentos.T(ctx))
		case "limit":
			vm.Parcial = append(vm.Parcial, textos.PorqueParcialTope.T(ctx))
		}
	}
}

// porqueCopia es el texto que la persona pega a su agente: las mismas fuentes, con direcciones enteras.
func (s *Server) porqueCopia(ctx context.Context, ref vbase.ProjectRef, rel string, vm vcodigo.PorqueVM) string {
	var b strings.Builder
	b.WriteString(textos.PorquePregunta.T(ctx, rel, ref.Org.Slug+"/"+ref.Project.Slug+" · "+vm.Objetivo))
	b.WriteString("\n" + textos.PorqueEncargo.T(ctx) + "\n")
	site := strings.TrimSuffix(s.cfg.BaseURL, "/")
	n := 0
	for _, g := range vm.Grupos {
		for _, f := range g.Fuentes {
			n++
			b.WriteString("\n" + strconv.Itoa(n) + ". [" + g.Titulo + "] " + f.Ref + " " + f.Titulo + "\n")
			var meta []string
			if f.Autor != "" {
				meta = append(meta, f.Autor)
			}
			if !f.Fecha.IsZero() {
				meta = append(meta, f.Fecha.UTC().Format(time.DateOnly))
			}
			if f.Tramos != "" {
				meta = append(meta, vcodigo.PorqueTramos(ctx, f))
			}
			if len(meta) > 0 {
				b.WriteString("   " + strings.Join(meta, " · ") + "\n")
			}
			for _, part := range []struct{ label, text string }{{"", f.Texto}, {textos.PorqueBuscaba.T(ctx), f.Buscaba}, {textos.PorqueNotas.T(ctx), f.Notas}} {
				if part.text == "" {
					continue
				}
				if part.label != "" {
					part.text = part.label + ": " + part.text
				}
				b.WriteString("   " + strings.ReplaceAll(part.text, "\n", "\n   ") + "\n")
			}
			if u, err := url.Parse(f.URL); err == nil && f.URL != "" && u.Host == "" {
				b.WriteString("   " + site + path.Clean(u.Path))
				if u.RawQuery != "" { // el tronco que se mira, o el código de un documento
					b.WriteString("?" + u.RawQuery)
				}
				if u.Fragment != "" {
					b.WriteString("#" + u.Fragment)
				}
				b.WriteString("\n")
			}
		}
	}
	if len(vm.Parcial) > 0 {
		b.WriteString("\n" + textos.PorqueNoMirado.T(ctx) + ": " + strings.Join(vm.Parcial, "; ") + ".\n")
	}
	return b.String()
}

// porqueSimbolos son las definiciones del archivo, del mismo índice que el panel de símbolos.
func (s *Server) porqueSimbolos(ctx context.Context, p store.Project, rel string, version uint64, size int64) []symbols.Symbol {
	svc := s.symService()
	fs, err := svc.InFile(ctx, p, rel, version)
	if err == nil && !fs.Indexed {
		if err = svc.IndexFile(ctx, p, rel, version, size); err == nil {
			fs, err = svc.InFile(ctx, p, rel, version)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "web: no se pudieron leer los símbolos para «por qué»", "proyecto", p.Slug, "error", err)
		return nil
	}
	return fs.Symbols[:min(len(fs.Symbols), porqueMaxSimbolos)]
}

func porqueRango(a, b int) string { return strconv.Itoa(a) + "-" + strconv.Itoa(b) }

var (
	mdEnlace = regexp.MustCompile(`!?\[([^\[\]]*)\](?:\([^()\s]*(?:\s+"[^"]*")?\)|\[[^\[\]]*\])`)
	mdMarca  = regexp.MustCompile(`^\s*(?:#{1,6}\s+|>\s*|[-*+]\s+(?:\[[ xX]\]\s+)?)`)
)

// textoLimpio deja un trozo de Markdown como se lee: un enlace es su texto, una fila de tabla son sus celdas y las marcas de
// título, lista, cita, código y negrita se quitan.
func textoLimpio(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(mdMarca.ReplaceAllString(mdEnlace.ReplaceAllString(l, "$1"), ""))
		if strings.HasPrefix(l, "|") {
			var celdas []string
			for _, celda := range strings.Split(l, "|") {
				if celda = strings.TrimSpace(celda); strings.Trim(celda, "-: ") != "" {
					celdas = append(celdas, celda)
				}
			}
			l = strings.Join(celdas, " · ")
		}
		if l = strings.NewReplacer("`", "", "**", "", "__", "").Replace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
