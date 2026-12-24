package terminal

// Subir cuando jighub tiene cambios que no salieron de tu historia: tus confirmaciones se rehacen en el espejo encima de su
// punta, con tu autor, tu fecha y tu mensaje, y eso es lo que sube. Tu repositorio no cambia.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const ramaDeSubida = "jighub-subida" // en el espejo

// subidaDirecta dice si «jig git upload» admite la rama tal cual: jighub compara con la punta de tu historia que ya tiene.
func (p *peticion) subidaDirecta(remoto, proyecto string, s situacionGit) (bool, error) {
	if s.linea[s.punta] {
		return true, nil
	}
	origen, err := p.origenDePunta(remoto, proyecto)
	return err == nil && s.linea[origen], err
}

// origenDePunta es la confirmación de git de la que salió la punta del proyecto; «» si el cambio se hizo en jighub o con jig.
func (p *peticion) origenDePunta(remoto, proyecto string) (string, error) {
	crudo, err := p.jigNeutro("--server", remoto, "--project", proyecto, "log", "-n", "1")
	if err != nil {
		return "", fallo(salidaOtro, "jig no dio la historia del proyecto: "+err.Error())
	}
	var log struct {
		Records []struct {
			Origen string `json:"origin_commit"`
		} `json:"records"`
	}
	if json.Unmarshal(crudo, &log) != nil {
		return "", fallo(salidaOtro, "jig contestó algo que no se entiende.")
	}
	if len(log.Records) == 0 {
		return "", nil
	}
	return log.Records[0].Origen, nil
}

// arbolDe es lo que tiene una confirmación: ruta en NFC, como la guarda jig, → «modo blob». Los submódulos no cuentan.
func arbolDe(ctx context.Context, dir, confirmacion string) (map[string]string, error) {
	out, err := gitCon(ctx, dir, nil, "", "ls-tree", "-r", "-z", "--full-tree", confirmacion)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for e := range strings.SplitSeq(out, "\x00") {
		meta, ruta, ok := strings.Cut(e, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && f[0] != "160000" {
			m[norm.NFC.String(ruta)] = f[0] + " " + f[2]
		}
	}
	return m, nil
}

// indice es un índice aparte del espejo, para armar árboles sin copia de trabajo.
type indice struct {
	ctx context.Context
	dir string
	env []string
}

func (x indice) leer(confirmacion string) error {
	_, err := gitCon(x.ctx, x.dir, x.env, "", "read-tree", confirmacion)
	return err
}

// escribir aplica los cambios («» quita el archivo) y devuelve el árbol.
func (x indice) escribir(cambios map[string]string) (string, error) {
	var quitar, poner strings.Builder
	for _, ruta := range slices.Sorted(maps.Keys(cambios)) {
		if v := cambios[ruta]; v == "" {
			fmt.Fprintf(&quitar, "0 %040d\t%s\x00", 0, ruta)
		} else {
			fmt.Fprintf(&poner, "%s\t%s\x00", v, ruta)
		}
	}
	// Primero se quita: un archivo puede pasar a ser carpeta.
	if _, err := gitCon(x.ctx, x.dir, x.env, quitar.String()+poner.String(), "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	out, err := gitCon(x.ctx, x.dir, x.env, "", "write-tree")
	return strings.TrimSpace(out), err
}

// confirmar crea una confirmación con el autor, quien la confirmó, las fechas de c y ese mensaje.
func confirmar(ctx context.Context, dir, arbol, padre string, c confirmacion, mensaje string) (string, error) {
	out, err := gitCon(ctx, dir, []string{
		"GIT_AUTHOR_NAME=" + c.autor, "GIT_AUTHOR_EMAIL=" + c.correo, "GIT_AUTHOR_DATE=@" + c.fecha,
		"GIT_COMMITTER_NAME=" + c.quien, "GIT_COMMITTER_EMAIL=" + c.suCorreo, "GIT_COMMITTER_DATE=@" + c.suFecha,
	}, mensaje, "commit-tree", arbol, "-p", padre, "-F", "-")
	return strings.TrimSpace(out), err
}

// traducir deja en el espejo lo tuyo encima de la punta de jighub y devuelve la confirmación que hay que subir («» si no
// queda nada que mandar). juntas > 0: no se pudieron rehacer una a una y van todas en un solo cambio.
func traducir(ctx context.Context, r repoLocal, s situacionGit) (sha string, juntas int, err error) {
	if _, err = gitCon(ctx, s.espejo, nil, "", "fetch", "-q", "--no-tags", "--no-write-fetch-head", r.raiz, "+"+r.ref+":refs/jighub/local"); err != nil {
		return "", 0, err
	}
	leidos := map[string]map[string]string{}
	arbol := func(c string) map[string]string {
		if m, ok := leidos[c]; ok {
			return m
		}
		m, errLeer := arbolDe(ctx, s.espejo, c)
		err = errors.Join(err, errLeer)
		leidos[c] = m
		return m
	}
	base, enBase, punta, mio := arbol(s.Base), arbol(s.enBase.sha), arbol(s.punta), arbol(r.sha)
	if err != nil {
		return "", 0, err
	}
	// Lo que estaba en tu confirmación y jighub no tomó (grande, ignorado, con claves) no se le manda ahora.
	fuera := map[string]bool{}
	for ruta := range base {
		if _, ok := enBase[ruta]; !ok {
			fuera[ruta] = true
		}
	}
	x := indice{ctx, s.espejo, []string{"GIT_INDEX_FILE=" + filepath.Join(s.espejo, "jighub-indice-"+strconv.Itoa(os.Getpid()))}}
	defer os.Remove(strings.TrimPrefix(x.env[0], "GIT_INDEX_FILE="))
	if err := x.leer(s.punta); err != nil {
		return "", 0, err
	}

	// Una a una, mientras cada cambio tuyo encaje tal cual en lo que hay.
	va, encaja := maps.Clone(punta), true
	sha = s.punta
	for _, c := range s.mias {
		if len(c.padres) == 0 {
			encaja = false
			break
		}
		cambios, err := diferencias(ctx, s.espejo, c.padres[0], c.sha)
		if err != nil {
			return "", 0, err
		}
		nuevo := map[string]string{}
		for _, d := range cambios {
			switch {
			case fuera[d.ruta] || va[d.ruta] == d.despues:
			case va[d.ruta] == d.antes:
				nuevo[d.ruta] = d.despues
			default:
				encaja = false
			}
		}
		if !encaja {
			break
		}
		if len(nuevo) == 0 {
			continue
		}
		tree, err := x.escribir(nuevo)
		if err != nil {
			return "", 0, err
		}
		if sha, err = confirmar(ctx, s.espejo, tree, sha, c, c.mensaje); err != nil {
			return "", 0, err
		}
		for ruta, v := range nuevo {
			va[ruta] = v
		}
	}

	// En lo que tocó cualquiera de los dos manda lo que tienes: lo de jighub ya está dentro.
	deCada, err := diferencias(ctx, s.espejo, s.Base, r.sha)
	if err != nil {
		return "", 0, err
	}
	suyos, err := diferencias(ctx, s.espejo, s.enBase.sha, s.punta)
	if err != nil {
		return "", 0, err
	}
	objetivo := map[string]string{}
	quiero := maps.Clone(punta)
	for _, d := range append(deCada, suyos...) {
		if fuera[d.ruta] {
			continue
		}
		quiero[d.ruta] = mio[d.ruta]
		if punta[d.ruta] != mio[d.ruta] {
			objetivo[d.ruta] = mio[d.ruta]
		}
	}
	if encaja && iguales(va, quiero) {
		if sha == s.punta {
			return "", 0, nil
		}
		return sha, 0, nil
	}
	if len(objetivo) == 0 {
		return "", 0, nil
	}
	ultima, err := leerHistoria(ctx, s.espejo, "-1", r.sha, "--")
	if err != nil || len(ultima) != 1 {
		return "", 0, errors.Join(err, errors.New("no se pudo leer tu última confirmación"))
	}
	if err := x.leer(s.punta); err != nil {
		return "", 0, err
	}
	tree, err := x.escribir(objetivo)
	if err != nil {
		return "", 0, err
	}
	var mensaje strings.Builder
	if len(s.mias) == 1 {
		mensaje.WriteString(strings.TrimRight(s.mias[0].mensaje, "\n") + "\n")
	} else {
		fmt.Fprintf(&mensaje, "%d confirmaciones juntas\n\n", len(s.mias))
		for _, c := range s.mias {
			mensaje.WriteString("- " + c.titulo() + "\n")
		}
	}
	mensaje.WriteString("\n" + marcaOrigen + r.sha + "\n")
	sha, err = confirmar(ctx, s.espejo, tree, s.punta, ultima[0], mensaje.String())
	return sha, len(s.mias), err
}

// iguales compara dos árboles; «» y no estar son lo mismo.
func iguales(a, b map[string]string) bool {
	for ruta, v := range a {
		if b[ruta] != v {
			return false
		}
	}
	for ruta, v := range b {
		if a[ruta] != v {
			return false
		}
	}
	return true
}
