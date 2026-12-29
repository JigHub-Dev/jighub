package terminal

// Los nombres que jig no admite, mirados antes de crear nada: dos rutas que solo cambian en mayúsculas o en la forma Unicode
// (NFC/NFD), las que no son UTF-8, las que pasan por .git o .jig y las demasiado largas. jig mira cada confirmación, no solo
// la última, y aquí se hace igual.

import (
	"context"
	"fmt"
	"os/exec"
	"path"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	maxBytesRuta   = 4096
	maxBytesNombre = 255
	maxNiveles     = 128
	maxChoques     = 20
	maxEnReceta    = 20
)

type choque struct{ a, b, desde string }

func (c choque) soloUnicode() bool { return norm.NFC.String(c.a) == norm.NFC.String(c.b) }

// nombresDelRepo sigue, confirmación a confirmación, cómo se escriben los archivos que hay.
type nombresDelRepo struct {
	archivos map[string]bool
	grafias  map[string]map[string]int // clave → cómo está escrita → cuántos archivos la usan
	choques  []choque
	vistos   map[[2]string]bool
	malas    rutasVistas // rutas que jig no admite
	porQue   map[string]string
}

// claveDeNombre es la de jig (name_key): dos nombres que algún disco toma por uno dan la misma.
func claveDeNombre(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	plegar := cases.Fold()
	k := plegar.String(norm.NFD.String(s))
	k = plegar.String(strings.ToLower(strings.ToUpper(k)))
	return norm.NFC.String(norm.NFD.String(k))
}

// noAdmitida dice por qué jig no deja entrar la ruta; «» si la deja.
func noAdmitida(ruta string) string {
	if !utf8.ValidString(ruta) {
		return "el nombre no es UTF-8"
	}
	partes := strings.Split(ruta, "/")
	if len(ruta) > maxBytesRuta || len(partes) > maxNiveles {
		return "la ruta es demasiado larga"
	}
	for _, parte := range partes {
		if len(parte) > maxBytesNombre {
			return "un nombre pasa de 255 bytes"
		}
		p := strings.TrimRight(strings.ToLower(parte), ". ")
		for _, reservada := range []string{"git", "jig"} {
			corta, ok := strings.CutPrefix(p, reservada+"~")
			if p == "."+reservada || ok && corta != "" && strings.Trim(corta, "0123456789") == "" {
				return "jig reserva el nombre ." + reservada
			}
		}
	}
	return ""
}

func prefijos(ruta string, hacer func(string) bool) {
	for i := 0; i < len(ruta); i++ {
		if ruta[i] == '/' && !hacer(ruta[:i]) {
			return
		}
	}
	hacer(ruta)
}

func (n *nombresDelRepo) pon(ruta, confirmacion string) {
	if n.archivos[ruta] {
		return
	}
	if n.archivos == nil {
		n.archivos, n.grafias, n.vistos, n.porQue = map[string]bool{}, map[string]map[string]int{}, map[[2]string]bool{}, map[string]string{}
	}
	n.archivos[ruta] = true
	if why := noAdmitida(ruta); why != "" {
		n.malas.anota(ruta)
		n.porQue[ruta] = why
	}
	dicho := false
	prefijos(ruta, func(p string) bool {
		k := claveDeNombre(p)
		formas := n.grafias[k]
		if formas == nil {
			formas = map[string]int{}
			n.grafias[k] = formas
		}
		if !dicho && len(formas) > 0 && formas[p] == 0 {
			for otra := range formas {
				dicho = true // los de dentro chocan por lo mismo
				if !n.vistos[[2]string{otra, p}] && len(n.choques) < maxChoques {
					n.vistos[[2]string{otra, p}] = true
					n.choques = append(n.choques, choque{otra, p, confirmacion})
				}
				break
			}
		}
		formas[p]++
		return true
	})
}

func (n *nombresDelRepo) quita(ruta string) {
	if !n.archivos[ruta] {
		return
	}
	delete(n.archivos, ruta)
	prefijos(ruta, func(p string) bool {
		formas := n.grafias[claveDeNombre(p)]
		if formas[p]--; formas[p] <= 0 {
			delete(formas, p)
		}
		return true
	})
}

// enLaPunta son los archivos que hay en la ruta (ella, o los de dentro si es una carpeta), como líneas «modo,blob,ruta».
func enLaPunta(ctx context.Context, r repoLocal, ruta string) [][3]string {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-c", "core.precomposeunicode=false", "--literal-pathspecs"},
		argumentosGit(r.raiz, "ls-tree", "-r", "-z", "--full-tree", r.sha, "--", ruta)...)...).Output()
	if err != nil {
		return nil
	}
	var lista [][3]string
	for e := range strings.SplitSeq(string(out), "\x00") {
		meta, dentro, ok := strings.Cut(e, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && (dentro == ruta || strings.HasPrefix(dentro, ruta+"/")) {
			lista = append(lista, [3]string{f[0], f[2], dentro})
		}
	}
	return lista
}

// otroNombre es uno que no choca: el mismo con «-2».
func otroNombre(ruta string) string {
	ext := path.Ext(ruta)
	if ext == path.Base(ruta) {
		ext = ""
	}
	return strings.TrimSuffix(ruta, ext) + "-2" + ext
}

type arreglo struct{ de, a string } // a == "": se quita

// recetaSinHistoria sube una rama nueva que empieza ya arreglada. No reescribe nada: solo cambia el índice de la rama nueva.
func recetaSinHistoria(ctx context.Context, r repoLocal, arreglos []arreglo) string {
	x := citar(r.raiz)
	g := "git -c core.precomposeunicode=false -C " + x
	pasos := []string{"git -C " + x + " checkout --orphan limpia " + citar(r.rama)}
	resto := ""
	for _, a := range arreglos {
		archivos := enLaPunta(ctx, r, a.de)
		if len(archivos) == 0 {
			continue
		}
		if len(pasos)+len(archivos) > maxEnReceta {
			resto = "\nAntes de «commit», renombra igual lo demás de " + citarExacto(a.de) + "."
			break
		}
		for _, f := range archivos {
			if a.a != "" {
				nueva := a.a + strings.TrimPrefix(f[2], a.de)
				pasos = append(pasos, g+" update-index --add --cacheinfo "+f[0]+","+f[1]+","+citarExacto(nueva))
			}
			pasos = append(pasos, g+" update-index --force-remove -- "+citarExacto(f[2]))
		}
	}
	pasos = append(pasos, "git -C "+x+" commit -m 'Primera versión'", "jh subir "+x+" --rama limpia"+r.repetir)
	return "jig mira cada confirmación: renombrar en una nueva no basta. Sin reescribir tu historia, sube una rama nueva que empiece ya arreglada:\n    " +
		strings.Join(pasos, "\n    ") + resto + "\nTu rama " + linea(r.rama) + " queda como estaba. Si prefieres conservar la historia, reescríbela tú (git filter-repo)."
}

// problemas dice qué nombres impiden subir y cómo seguir, con una sola receta para todos. dejaFuera: con un jig así, las
// carpetas que se regeneran no cuentan para las mayúsculas, porque no entran.
func (n *nombresDelRepo) problemas(ctx context.Context, r repoLocal, dejaFuera bool) []string {
	var dicho []string
	var arreglos []arreglo
	var lineas []string
	for _, c := range n.choques {
		if dejaFuera && !c.soloUnicode() && (esGenerado(c.a) || esGenerado(c.b)) {
			continue
		}
		que := "solo cambian las mayúsculas"
		if c.soloUnicode() {
			que = "solo cambia la forma Unicode, NFC y NFD"
		}
		desde := ""
		if c.desde != "" {
			desde = ", desde la confirmación " + c.desde[:min(len(c.desde), 12)]
		}
		lineas = append(lineas, fmt.Sprintf("«%s» y «%s» (%s%s)", linea(citarExacto(c.a)), linea(citarExacto(c.b)), que, desde))
		if len(enLaPunta(ctx, r, c.a)) > 0 && len(enLaPunta(ctx, r, c.b)) > 0 {
			arreglos = append(arreglos, arreglo{c.b, otroNombre(c.b)})
		}
	}
	if len(lineas) > 0 {
		dicho = append(dicho, "Nombres que chocan (jig, como el disco de un Mac o de Windows, los toma por uno y se perdería un archivo): "+
			strings.Join(lineas, "; ")+".")
	}
	if len(n.malas.orden) > 0 {
		lineas = nil
		for _, ruta := range n.malas.orden[:min(len(n.malas.orden), 10)] {
			why := n.porQue[ruta]
			lineas = append(lineas, fmt.Sprintf("%s (%s)", linea(citarExacto(ruta)), why))
			switch {
			case strings.HasPrefix(why, "jig reserva"):
				arreglos = append(arreglos, arreglo{de: ruta})
			case !utf8.ValidString(ruta):
				arreglos = append(arreglos, arreglo{ruta, strings.ToValidUTF8(ruta, "_")})
			}
		}
		if resto := len(n.malas.orden) - len(lineas); resto > 0 {
			lineas = append(lineas, fmt.Sprintf("y %d más", resto))
		}
		dicho = append(dicho, "Rutas que jig no admite, tampoco en la historia: "+strings.Join(lineas, "; ")+".")
	}
	if len(dicho) == 0 {
		return nil
	}
	return []string{strings.Join(dicho, "\n  ") + "\n  " + recetaSinHistoria(ctx, r, arreglos)}
}
