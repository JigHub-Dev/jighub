package terminal

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Qué tiene cada lado: lo de jighub que tu copia no tiene (lo baja «jh bajar --git») y lo tuyo que jighub no tiene (lo sube «jh
// subir»). No se fuerza nada: si jighub avanzó, primero se baja.

const (
	estadoSinSubir    = "sin_subir"
	estadoAlDia       = "al_dia"
	estadoPorSubir    = "por_subir"
	estadoJigAvanzo   = "jig_avanzo"
	estadoDivergido   = "divergido"
	estadoSinRelacion = "sin_relacion"

	maxEnLista = 10
)

type cambioJig struct {
	Tx     string `json:"tx,omitempty"` // «@5», si el cambio nació en jighub
	Agente string `json:"agent"`
	Motivo string `json:"motive"`
	Git    string `json:"git_commit"`
}

type situacionGit struct {
	Estado     string      `json:"state"`
	Base       string      `json:"base,omitempty"` // la última confirmación tuya que jighub ya tiene
	Pendientes int64       `json:"pending"`
	Mias       []string    `json:"local,omitempty"`
	Suyas      int         `json:"remote_ahead"`
	Cambios    []cambioJig `json:"remote,omitempty"` // lo nuevo de jighub, lo más reciente primero

	mias, suyas []confirmacion // de la más vieja a la más nueva
	espejo      string
	punta       string       // la de jighub
	enBase      confirmacion // cómo quedó en jighub lo que subió con Base
	linea       map[string]bool
}

func resumenDeCambio(c confirmacion) cambioJig {
	r := cambioJig{Agente: c.autor, Motivo: c.titulo(), Git: c.sha, Tx: c.nota("Jig-Tx: ")}
	if a := c.nota("Jig-Agent: "); a != "" {
		r.Agente = a
	}
	return r
}

// comparar empareja la historia de la punta que se sube con la del tronco de jighub (de la más vieja a la más nueva).
func comparar(tronco, mias []confirmacion, punta string) situacionGit {
	var s situacionGit
	enTronco := map[string]bool{}
	claves := map[string]confirmacion{} // de jighub
	origenes := map[string]confirmacion{}
	for _, e := range tronco {
		enTronco[e.sha], claves[e.clave()], s.punta = true, e, e.sha
		if o := e.nota(marcaOrigen); o != "" {
			origenes[o] = e
		}
	}
	porSHA := map[string]confirmacion{}
	tengo := map[string]bool{} // autorías mías, y lo traído con cherry-pick
	for _, c := range mias {
		porSHA[c.sha], tengo[c.autoria()] = c, true
		for _, de := range c.traidas() {
			tengo[de] = true
		}
	}
	// Rehacer con «git pull --rebase» o «--amend» algo ya subido no lo convierte en un cambio de jighub que falte.
	esta := func(e confirmacion) bool {
		if _, ok := porSHA[e.sha]; ok || tengo[e.autoria()] || tengo[e.sha] {
			return true
		}
		o := e.nota(marcaOrigen)
		_, ok := porSHA[o]
		return o != "" && ok
	}
	primera := slices.IndexFunc(tronco, esta)
	for i, e := range tronco {
		vacia := i == 0 && len(e.padres) == 0 && e.arbol == arbolVacio(e.arbol) || i > 0 && e.arbol == tronco[i-1].arbol
		if i > primera && !vacia && !esta(e) {
			s.suyas = append(s.suyas, e)
		}
	}
	if primera < 0 {
		s.Estado = estadoSinSubir
		if len(s.suyas) > 0 {
			s.Estado = estadoSinRelacion
			s.cuenta()
		}
		return s
	}
	// Lo mío sin subir: por la línea principal, hasta lo primero que jighub ya tiene de verdad. Lo traído de allí se salta.
	s.linea = map[string]bool{} // la línea principal entera
	for id := punta; ; {
		c, ok := porSHA[id]
		if !ok {
			break
		}
		s.linea[id] = true
		var padre confirmacion
		if len(c.padres) > 0 {
			padre = porSHA[c.padres[0]]
		}
		if s.Base == "" {
			traida := slices.ContainsFunc(c.traidas(), func(de string) bool { return enTronco[de] })
			if enTronco[id] {
				s.Base, s.enBase = id, c
			} else if e, hay := origenes[id]; hay {
				s.Base, s.enBase = id, e
			} else if e, hay := claves[c.clave()]; hay && !traida {
				s.Base, s.enBase = id, e
			} else if !traida && c.arbol != padre.arbol {
				s.mias = append(s.mias, c)
			}
		}
		if len(c.padres) == 0 {
			break
		}
		id = c.padres[0]
	}
	slices.Reverse(s.mias)
	if s.Base == "" {
		s.Estado = estadoSinRelacion
		s.cuenta()
		return s
	}
	s.cuenta()
	switch {
	case s.Suyas > 0 && s.Pendientes > 0:
		s.Estado = estadoDivergido
	case s.Suyas > 0:
		s.Estado = estadoJigAvanzo
	case s.Pendientes > 0:
		s.Estado = estadoPorSubir
	default:
		s.Estado = estadoAlDia
	}
	return s
}

// arbolVacio es el nombre del árbol sin nada, el de la confirmación del proyecto recién creado, en un repositorio cuyos
// identificadores miden lo que oid: cambia con el formato de objetos (SHA-1 o SHA-256).
func arbolVacio(oid string) string {
	if len(oid) == 64 {
		return "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

// cuenta llena lo que se enseña a partir de las dos listas.
func (s *situacionGit) cuenta() {
	s.Pendientes, s.Suyas, s.Mias, s.Cambios = int64(len(s.mias)), len(s.suyas), nil, nil
	for i := len(s.mias) - 1; i >= 0 && len(s.Mias) < maxEnLista; i-- {
		s.Mias = append(s.Mias, s.mias[i].sha[:min(len(s.mias[i].sha), 7)]+" "+s.mias[i].titulo())
	}
	for i := len(s.suyas) - 1; i >= 0 && len(s.Cambios) < maxEnLista; i-- {
		s.Cambios = append(s.Cambios, resumenDeCambio(s.suyas[i]))
	}
}

// situacion compara el repositorio con un proyecto que ya tiene contenido.
func (p *peticion) situacion(r repoLocal, remoto, proyecto string) (situacionGit, error) {
	if r.superficial {
		return situacionGit{}, fallo(salidaRechazo, "Es un clon superficial: trae su historia entera con «git fetch --unshallow».")
	}
	espejo, err := p.traerTronco(r, remoto, proyecto)
	if err != nil {
		return situacionGit{}, err
	}
	ilegible := fallo(salidaOtro, "No se pudo leer la historia del repositorio.")
	tronco, err := leerHistoria(p.ctx, r.raiz, "--first-parent", "--reverse", refTronco, "--")
	if err != nil {
		return situacionGit{}, ilegible
	}
	mias, err := leerHistoria(p.ctx, r.raiz, r.sha, "--")
	if err != nil {
		return situacionGit{}, ilegible
	}
	s := comparar(tronco, mias, r.sha)
	s.espejo = espejo
	// Una confirmación que solo mueve un submódulo no tiene nada que jig guarde.
	s.mias = slices.DeleteFunc(s.mias, func(c confirmacion) bool {
		return len(c.padres) > 0 && soloSubmodulos(p.ctx, r.raiz, c.padres[0], c.sha)
	})
	if s.Estado == estadoPorSubir || s.Estado == estadoDivergido {
		s.cuenta()
		if len(s.mias) == 0 {
			s.Estado = map[string]string{estadoPorSubir: estadoAlDia, estadoDivergido: estadoJigAvanzo}[s.Estado]
		}
	}
	return s, nil
}

// La «@» de dentro («git@github.com:…») no se cita: las comillas simples no valen en todas las consolas de Windows.
var reSinComillas = regexp.MustCompile(`^[A-Za-z0-9_./:][A-Za-z0-9_./:@-]*$`)

// citar deja v listo para pegarlo en una terminal.
func citar(v string) string {
	if reSinComillas.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// pasosParaJuntar son las órdenes que traen lo de jighub y suben lo tuyo, y el rótulo que las presenta. La copia de un CI
// se tira al acabar: con --ci subir se repite con sus banderas y traer se hace en la máquina de la persona.
func (p *peticion) pasosParaJuntar(r repoLocal, s situacionGit) (string, []string) {
	const rotulo = "Para seguir:"
	if p.marcas["ci"] {
		destino := " --dueno " + citar(p.valores["dueno"]) + " --nombre " + citar(p.valores["nombre"])
		switch s.Estado {
		case estadoPorSubir:
			return rotulo, []string{"jh subir " + citar(r.raiz) + " --ci" + destino}
		case estadoJigAvanzo, estadoDivergido:
			return p.tr("Para seguir, en tu máquina y no en el CI:"), []string{"git pull", "jh bajar . --git" + destino, "git push"}
		}
		return rotulo, nil
	}
	switch s.Estado {
	case estadoPorSubir:
		return rotulo, []string{"jh subir " + citar(r.raiz)}
	case estadoJigAvanzo:
		return rotulo, []string{"jh bajar " + citar(r.raiz) + " --git"}
	case estadoDivergido:
		return rotulo, []string{"jh bajar " + citar(r.raiz) + " --git", "jh subir " + citar(r.raiz)}
	}
	return rotulo, nil
}

// informeDeSubida dice en qué está cada lado.
func informeDeSubida(donde string, s situacionGit) string {
	var b strings.Builder
	cabeza := map[string]string{
		estadoSinSubir:    "todavía no se ha subido",
		estadoAlDia:       "al día: no hay nada que subir ni que bajar",
		estadoPorSubir:    fmt.Sprintf("faltan %d confirmaciones por subir", s.Pendientes),
		estadoJigAvanzo:   fmt.Sprintf("jighub avanzó %d cambios que tu copia no tiene; no tienes nada que subir", s.Suyas),
		estadoDivergido:   fmt.Sprintf("los dos lados avanzaron: tú %d confirmaciones y jighub %d cambios. No se fuerza nada: primero se baja", s.Pendientes, s.Suyas),
		estadoSinRelacion: "tiene contenido que no salió de este repositorio. No se toca: usa otro --nombre",
	}[s.Estado]
	fmt.Fprintf(&b, "%s: %s.", linea(donde), cabeza)
	if len(s.Mias) > 0 {
		b.WriteString("\nTuyo, sin subir:")
		for _, c := range s.Mias {
			b.WriteString("\n  " + linea(c))
		}
		if resto := s.Pendientes - int64(len(s.Mias)); resto > 0 {
			fmt.Fprintf(&b, "\n  y %d más", resto)
		}
	}
	if len(s.Cambios) > 0 {
		b.WriteString("\nEn jighub, sin bajar:")
		for _, c := range s.Cambios {
			fmt.Fprintf(&b, "\n  %s %s: %s", linea(c.cual()), linea(c.Agente), linea(c.Motivo))
		}
		if resto := s.Suyas - len(s.Cambios); resto > 0 {
			fmt.Fprintf(&b, "\n  y %d más", resto)
		}
	}
	return b.String()
}

func (c cambioJig) cual() string {
	if c.Tx != "" {
		return c.Tx
	}
	return c.Git[:min(len(c.Git), 7)]
}

// diEstado es --estado, y lo que dicen «subir» y «bajar» cuando no hay nada que mandar o traer. impide es lo que haría que
// la subida no entrara (revisarTopes).
func (p *peticion) diEstado(r repoLocal, ya *proyectoSubido, s situacionGit, avisos, impide []string) error {
	donde := p.tr("El proyecto")
	if ya != nil {
		donde = ya.Org + "/" + ya.Slug
	}
	if s.Estado == estadoSinSubir {
		n, err := salidaGit(p.ctx, r.raiz, "rev-list", "--count", "--first-parent", r.sha, "--")
		if err != nil {
			return fallo(salidaOtro, "No se pudo leer la historia del repositorio.")
		}
		fmt.Sscan(n, &s.Pendientes)
	}
	rotulo, pasos := p.pasosParaJuntar(r, s)
	if len(impide) > 0 {
		pasos = nil // repetir «jh subir» sin arreglarlo no sube nada
	}
	if p.json() {
		crudo, err := json.Marshal(struct {
			situacionGit
			Proyecto *proyectoSubido `json:"project"`
			Pasos    []string        `json:"steps,omitempty"`
			Avisos   []string        `json:"warnings,omitempty"`
			Impide   []string        `json:"problems,omitempty"`
		}{s, ya, pasos, avisos, impide})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	p.di("%s", p.enIdioma(informeDeSubida(donde, s)))
	for _, a := range avisos {
		p.di("Aviso: %s", limpiar(p.enIdioma(a)))
	}
	switch {
	case len(impide) > 0:
		p.di("No cabe: «jh subir» no subiría nada.\n- %s", limpiar(strings.Join(impide, "\n- ")))
	case s.Estado == estadoSinSubir:
		p.di("«jh subir» mandaría %d confirmaciones.", s.Pendientes)
	}
	if len(pasos) > 0 {
		p.di("%s\n  %s", rotulo, limpiar(strings.Join(pasos, "\n  ")))
	}
	return nil
}

// choqueDeSubida es el fallo cuando no se puede mandar o traer nada sin pisar o deshacer algo.
func (p *peticion) choqueDeSubida(r repoLocal, destino proyectoSubido, s situacionGit) error {
	rotulo, pasos := p.pasosParaJuntar(r, s)
	msg := informeDeSubida(destino.Org+"/"+destino.Slug, s)
	if len(pasos) > 0 {
		msg += "\n" + rotulo + "\n  " + strings.Join(pasos, "\n  ")
	}
	f := fallo(salidaChoque, msg)
	f.json, _ = json.Marshal(map[string]any{"error": map[string]any{"code": s.Estado, "message": msg,
		"details": map[string]any{"status": s, "steps": pasos}}})
	return f
}
