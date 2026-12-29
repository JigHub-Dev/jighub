package terminal

// `jh bajar <carpeta> --git`: trae a tu git lo nuevo de jighub. Las confirmaciones nuevas se ponen encima de tu rama sin reescribir
// ninguna (como «git cherry-pick -x»), y la rama solo avanza: con cambios sin confirmar, o si algo choca, no se toca nada.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

func (p *peticion) bajarRepo() error {
	if real, err := filepath.EvalSymlinks(p.args[0]); err == nil && esRaizDeJig(real) && !esRepoDeGit(real) {
		return uso("«" + linea(p.args[0]) + "» es una carpeta de jig, no un repositorio de git. Para ponerla al día:\n  jh bajar " + citar(p.args[0]) + p.banderasDeDestino())
	}
	if _, err := os.Stat(p.args[0]); errors.Is(err, fs.ErrNotExist) {
		return uso("«" + linea(p.args[0]) + "» no existe. Con --git se pone lo nuevo encima de un repositorio de git que ya tienes. Para bajar el proyecto la primera vez:\n  jh bajar " +
			citar(p.args[0]) + p.banderasDeDestino())
	}
	repo, err := abrirRepo(p.ctx, p.args[0], "")
	if err != nil {
		return err
	}
	x := citar(repo.raiz)
	vuelve := "jh bajar " + x + " --git"
	if repo.desnudo {
		return uso("Es un repositorio sin archivos de trabajo: ejecútalo en una copia con ellos.")
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	org, nombre, rec, err := p.destinoDe(repo, t)
	if err != nil {
		return err
	}
	if err := p.entraJig(t); err != nil {
		return err
	}
	ya, err := p.buscarProyecto(org, nombre)
	if err != nil {
		return err
	}
	if ya == nil {
		return fallo(salidaNoExiste, linea(org+"/"+nombre)+" no existe en jighub. Para subir este repositorio: jh subir "+x+
			"\nSi el proyecto se llama de otra forma, dilo con --dueno y --nombre.")
	}
	if !reProyectoJig.MatchString(ya.JigProject) {
		return fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
	}
	vacio, err := p.proyectoVacio(*ya)
	if err != nil {
		return err
	}
	if vacio {
		return fallo(salidaChoque, linea(org+"/"+nombre)+" todavía no tiene nada. Para subir este repositorio: jh subir "+x)
	}
	s, err := p.situacion(repo, t.Remoto, ya.JigProject)
	if err != nil {
		return err
	}
	if p.marcas["estado"] {
		return p.diEstado(repo, ya, s, nil, nil)
	}
	if s.Estado == estadoSinRelacion {
		return fallo(salidaChoque, linea(org+"/"+nombre)+" no salió de este repositorio: no comparten historia y no se toca nada.\n"+
			"Para tenerlo aparte: jig --server "+t.Remoto+" --project "+ya.JigProject+" git export "+citar(nombre))
	}
	if rec.Rama != "" && rec.Rama != repo.rama {
		return fallo(salidaChoque, "Estás en la rama "+linea(repo.rama)+" y lo que subiste salió de "+linea(rec.Rama)+":\n  git -C "+x+" switch "+citar(rec.Rama)+"\n  "+vuelve)
	}
	if s.Suyas == 0 {
		return p.diEstado(repo, ya, s, nil, nil)
	}
	if cambiados, _ := sinConfirmar(p.ctx, repo.raiz); cambiados > 0 {
		return fallo(salidaChoque, informeDeSubida(ya.Org+"/"+ya.Slug, s)+"\nTienes cambios sin confirmar y no se toca nada. Confírmalos, o apártalos:\n"+
			"  git -C "+x+" stash push\n  "+vuelve+"\n  git -C "+x+" stash pop")
	}
	punta, chocan, err := apilar(p.ctx, repo, s.suyas)
	if err != nil {
		return fallo(salidaOtro, "No se pudo preparar la unión (hace falta git 2.38 o posterior): "+err.Error())
	}
	if len(chocan) > 0 {
		return chocaAlBajar(repo, *ya, s, chocan)
	}
	if _, err := gitCon(p.ctx, repo.raiz, nil, "", "-c", "merge.autoStash=false", "merge", "--ff-only", "-q", punta); err != nil {
		return fallo(salidaChoque, "No se tocó nada: git no quiso avanzar la rama (¿un archivo sin seguimiento con el mismo nombre?). "+err.Error())
	}
	recordar(repo, t.Remoto, recuerdo{Org: org, Nombre: nombre, Rama: repo.rama})
	if p.json() {
		crudo, err := json.Marshal(map[string]any{"project": ya, "branch": repo.rama, "head": punta, "pulled": s.Suyas, "changes": s.Cambios, "pending": s.Pendientes})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, crudo)
	}
	p.di("Bajados %d cambios de %s a la rama %s:", s.Suyas, linea(ya.Org+"/"+ya.Slug), linea(repo.rama))
	for _, c := range s.Cambios {
		p.di("  %s %s: %s", linea(c.cual()), linea(c.Agente), linea(c.Motivo))
	}
	if resto := s.Suyas - len(s.Cambios); resto > 0 {
		p.di("  y %d más", resto)
	}
	if s.Pendientes > 0 {
		p.di("Tienes %d confirmaciones sin subir: jh subir %s", s.Pendientes, x)
	}
	if remotos, err := salidaGit(p.ctx, repo.raiz, "remote"); err == nil && remotos != "" {
		p.di("Para llevarlo a tu otro git: git -C %s push", x)
	}
	return nil
}

// apilar pone los cambios de jighub encima de tu rama sin tocar nada: solo crea los objetos. chocan: los archivos que los
// dos cambiaron de forma que git no junta solo.
func apilar(ctx context.Context, r repoLocal, suyas []confirmacion) (punta string, chocan []string, err error) {
	grafias, err := grafiasDe(ctx, r.raiz, r.sha)
	if err != nil {
		return "", nil, err
	}
	x := indice{ctx, r.raiz, []string{"GIT_INDEX_FILE=" + filepath.Join(r.comun, "jighub-indice-"+strconv.Itoa(os.Getpid()))}}
	defer os.Remove(strings.TrimPrefix(x.env[0], "GIT_INDEX_FILE="))
	punta = r.sha
	for _, e := range suyas {
		if len(e.padres) > 0 && e.padres[0] == punta { // tu rama está justo debajo: vale la misma confirmación
			punta = e.sha
			continue
		}
		base := arbolVacio(e.sha)
		if len(e.padres) > 0 {
			base = e.padres[0] + "^{tree}"
		}
		base, errBase := conMisNombres(x, grafias, base)
		suyo, errSuyo := conMisNombres(x, grafias, e.arbol)
		if err := errors.Join(errBase, errSuyo); err != nil {
			return "", nil, err
		}
		arbol, mal, err := unirArboles(ctx, r.raiz, base, punta+"^{tree}", suyo)
		if err != nil || len(mal) > 0 {
			return "", mal, err
		}
		mensaje := strings.TrimRight(e.mensaje, "\n") + "\n"
		if e.nota("Jig-Tx: ") == "" {
			mensaje += "\n"
		}
		mensaje += marcaTraida + e.sha + ")\n"
		if punta, err = confirmar(ctx, r.raiz, arbol, punta, e, mensaje); err != nil {
			return "", nil, err
		}
	}
	return punta, nil, nil
}

// grafiasDe son los archivos y carpetas de una confirmación que no están en NFC: forma NFC → como los escribes.
func grafiasDe(ctx context.Context, raiz, confirmacion string) (map[string]string, error) {
	out, err := gitCon(ctx, raiz, nil, "", "ls-tree", "-r", "-z", "--name-only", "--full-tree", confirmacion)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for ruta := range strings.SplitSeq(out, "\x00") {
		if !norm.NFC.IsNormalString(ruta) {
			prefijos(ruta, func(p string) bool {
				if n := norm.NFC.String(p); n != p {
					m[n] = p
				}
				return true
			})
		}
	}
	return m, nil
}

// conMisNombres reescribe un árbol de jighub, que va en NFC, con tus nombres. Sin esto git tomaría por renombrada una carpeta
// tuya en NFD: vería choques donde no los hay y pondría los archivos nuevos en otra.
func conMisNombres(x indice, grafias map[string]string, arbol string) (string, error) {
	if len(grafias) == 0 {
		return arbol, nil
	}
	out, err := gitCon(x.ctx, x.dir, nil, "", "ls-tree", "-r", "-z", "--full-tree", arbol)
	if err != nil {
		return "", err
	}
	cambios := map[string]string{}
	for e := range strings.SplitSeq(out, "\x00") {
		meta, ruta, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			continue
		}
		mia := ruta
		prefijos(ruta, func(p string) bool {
			if como, hay := grafias[norm.NFC.String(p)]; hay {
				mia = como + ruta[len(p):]
			}
			return true
		})
		if mia != ruta {
			cambios[ruta], cambios[mia] = "", f[0]+" "+f[2]
		}
	}
	if len(cambios) == 0 {
		return arbol, nil
	}
	if err := x.leer(arbol); err != nil {
		return "", err
	}
	return x.escribir(cambios)
}

// unirArboles es la unión de tres árboles de git. Las confirmaciones de paso dan a «merge-tree» el antepasado común.
func unirArboles(ctx context.Context, raiz, base, mio, suyo string) (string, []string, error) {
	quien := []string{"GIT_AUTHOR_NAME=jighub", "GIT_AUTHOR_EMAIL=jighub@localhost", "GIT_AUTHOR_DATE=@1000000000 +0000",
		"GIT_COMMITTER_NAME=jighub", "GIT_COMMITTER_EMAIL=jighub@localhost", "GIT_COMMITTER_DATE=@1000000000 +0000"}
	paso := func(arbol string, mas ...string) (string, error) {
		out, err := gitCon(ctx, raiz, quien, "", append([]string{"commit-tree", arbol, "-m", "paso"}, mas...)...)
		return strings.TrimSpace(out), err
	}
	antes, err := paso(base)
	if err != nil {
		return "", nil, err
	}
	a, errA := paso(mio, "-p", antes)
	b, errB := paso(suyo, "-p", antes)
	if err := errors.Join(errA, errB); err != nil {
		return "", nil, err
	}
	out, err := gitCon(ctx, raiz, nil, "", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", a, b)
	partes := slices.DeleteFunc(strings.Split(out, "\x00"), func(s string) bool { return s == "" })
	var sale *exec.ExitError
	if errors.As(err, &sale) && sale.ExitCode() == 1 && len(partes) > 1 {
		return "", slices.Compact(partes[1:]), nil
	}
	if err != nil || len(partes) == 0 {
		return "", nil, errors.Join(err, errors.New("git merge-tree no dio un árbol"))
	}
	return partes[0], nil, nil
}

func chocaAlBajar(r repoLocal, destino proyectoSubido, s situacionGit, chocan []string) error {
	x := citar(r.raiz)
	var shas []string
	for _, e := range s.suyas {
		shas = append(shas, e.sha[:min(len(e.sha), 12)])
	}
	pasos := []string{"git -C " + x + " cherry-pick -x --keep-redundant-commits " + strings.Join(shas, " "),
		"git -C " + x + " add ARCHIVO", "git -C " + x + " cherry-pick --continue", "jh subir " + x}
	msg := informeDeSubida(destino.Org+"/"+destino.Slug, s) + "\nNo se tocó nada: jighub y tú cambiasteis lo mismo en " + algunas(chocan, maxEnLista) +
		".\nJúntalo a mano (arregla cada archivo que marque git antes de «add»; «git cherry-pick --abort» lo deja como estaba):\n  " + strings.Join(pasos, "\n  ")
	f := fallo(salidaChoque, msg)
	f.json, _ = json.Marshal(map[string]any{"error": map[string]any{"code": "merge_conflict", "message": msg,
		"details": map[string]any{"status": s, "paths": chocan, "steps": pasos}}})
	return f
}
