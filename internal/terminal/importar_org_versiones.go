package terminal

// Las versiones del zip de un proyecto, para `org importar`. Cada una se crea en borrador, recibe sus adjuntos y, si ya estaba
// publicada, se publica como importada: sin webhooks ni avisos. Una programada se queda en borrador, la que ya exista no se
// toca y lo que no se monta se dice para hacerlo a mano.

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type mudanzaVersion struct {
	Tag        string     `json:"etiqueta"`
	Title      string     `json:"titulo"`
	Trunk      string     `json:"tronco"`
	Tx         uint64     `json:"cambio"`
	Draft      bool       `json:"borrador"`
	Prerelease bool       `json:"previa"`
	CreatedAt  time.Time  `json:"creada"`
	Published  *time.Time `json:"publicada"`
	Latest     bool       `json:"marcada_como_ultima"`
	Withdrawn  *time.Time `json:"retirada"`
	Reason     string     `json:"motivo_de_retirada"`
	Scheduled  *time.Time `json:"publicacion_programada"`
	Adjuntos   []struct {
		Name   string `json:"nombre"`
		Size   int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
		Path   string `json:"ruta"`
	} `json:"adjuntos"`
}

// mudanzaVersiones son las del zip, de la más vieja a la más nueva: así cada una se cuenta desde la anterior.
func mudanzaVersiones(z *zip.Reader) ([]mudanzaVersion, error) {
	var out []mudanzaVersion
	for _, f := range z.File {
		resto, ok := strings.CutPrefix(f.Name, "versiones/")
		if !ok || strings.Contains(resto, "/") || !strings.HasSuffix(resto, ".json") {
			continue
		}
		datos, err := mudanzaLeer(z, f.Name, 1<<20)
		if err != nil {
			return nil, err
		}
		var v mudanzaVersion
		if json.Unmarshal(datos, &v) != nil || !mudanzaTramo(v.Tag) || v.Tag+".json" != resto {
			return nil, fmt.Errorf("«%s» no se entiende", f.Name)
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b mudanzaVersion) int {
		if a.Tx != b.Tx {
			if a.Tx < b.Tx {
				return -1
			}
			return 1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out, nil
}

// numeros dice qué @N de este proyecto es cada @N de principal del origen. La historia del zip trae una confirmación por
// cada @N; jig guarda las mismas al subirlas, así que la que coincida aquí es el mismo código con la misma historia. Sin
// coincidencia no se adivina.
func (m *mudanza) numeros(slug, ruta string, z *zip.Reader, tmp string) (map[uint64]uint64, error) {
	var indice struct {
		Historia struct {
			Hasta uint64 `json:"hasta"`
		} `json:"historia_del_codigo"`
	}
	datos, err := mudanzaLeer(z, "indice.json", 64<<20)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(z.File, func(f *zip.File) bool { return f.Name == "historia.bundle" })
	if i < 0 || json.Unmarshal(datos, &indice) != nil || indice.Historia.Hasta == 0 {
		return nil, errors.New("el zip no lleva la historia del código (la casilla de la historia al exportar)")
	}
	t, err := m.p.dondeRecibe()
	if err != nil {
		return nil, err
	}
	if err := m.p.entraJig(t); err != nil {
		return nil, err
	}
	ya, err := m.p.buscarProyecto(m.destino, slug)
	if err != nil || ya == nil || !reProyectoJig.MatchString(ya.JigProject) {
		return nil, errors.Join(err, errors.New("no se pudo leer el proyecto"))
	}
	if err := mudanzaExtraer(z.File[i], filepath.Join(tmp, "historia.bundle"), 0o600); err != nil {
		return nil, err
	}
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if _, err := gitCon(m.p.ctx, tmp, env, "", "clone", "-q", "--bare", "-b", "main", "historia.bundle", "numeros"); err != nil {
		return nil, err
	}
	dir := filepath.Join(tmp, "numeros")
	origen, err := leerHistoria(m.p.ctx, dir, "--first-parent", "--reverse", "refs/heads/main", "--")
	if err != nil {
		return nil, err
	}
	if uint64(len(origen)) != indice.Historia.Hasta {
		return nil, errors.New("la historia del zip no trae una confirmación por cada @N")
	}
	if _, err := m.p.traerTronco(repoLocal{raiz: dir, comun: dir}, t.Remoto, ya.JigProject); err != nil {
		return nil, err
	}
	destino, err := leerHistoria(m.p.ctx, dir, "--first-parent", "--reverse", refTronco, "--")
	if err != nil {
		return nil, err
	}
	datos, err = m.pedirCon(http.MethodGet, ruta+"/changes", url.Values{"limit": {"1"}}, nil)
	if err != nil {
		return nil, err
	}
	var cambios struct {
		Data []struct {
			Tx uint64 `json:"tx"`
		} `json:"data"`
	}
	if json.Unmarshal(datos, &cambios) != nil || len(cambios.Data) == 0 || cambios.Data[0].Tx != uint64(len(destino)) {
		return nil, errors.New("no cuadran los @N de este proyecto con su historia")
	}
	return mudanzaEmparejar(origen, destino), nil
}

// mudanzaEmparejar dice qué @N de aquí tiene cada @N del origen. No vale comparar identificadores: al entrar por «jh subir» la
// historia queda encima del «proyecto creado» de aquí, así que cambian todos; el árbol, las firmas y el mensaje no.
func mudanzaEmparejar(origen, destino []confirmacion) map[uint64]uint64 {
	out, desde := map[uint64]uint64{}, 0
	for j, c := range origen {
		for k := desde; k < len(destino); k++ {
			if destino[k].arbol == c.arbol && destino[k].clave() == c.clave() {
				out[uint64(j+1)], desde = uint64(k+1), k+1
				break
			}
		}
	}
	return out
}

// versiones monta las del zip que falten.
func (m *mudanza) versiones(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	todas, err := mudanzaVersiones(z)
	if err != nil {
		m.fallo("las versiones de "+ref, err)
		return
	}
	var faltan []mudanzaVersion
	for _, v := range todas {
		que := m.p.tr("la versión ") + v.Tag + " de " + ref
		_, err := m.pedir(http.MethodGet, ruta+"/releases/"+url.PathEscape(v.Tag), nil)
		var f *falla
		switch {
		case err == nil:
			m.listo(m.p.tr("%s: ya estaba, no se toca"), que)
		case !errors.As(err, &f) || f.salida != salidaNoExiste:
			m.fallo(que, err)
		case v.Trunk != "" && v.Trunk != "principal":
			m.aMano(m.p.tr("%s: sale del tronco %s, que no viaja; créala tú (@%d de ese tronco)."), que, v.Trunk, v.Tx)
		default:
			faltan = append(faltan, v)
		}
	}
	if len(faltan) == 0 {
		return
	}
	sinMontar := func(err error) {
		var nombres []string
		for _, v := range faltan {
			nombres = append(nombres, v.Tag)
		}
		m.aMano(m.p.tr("%s: versiones sin montar (%s): %s."), ref, strings.Join(nombres, ", "), err.Error())
	}
	tmp, err := os.MkdirTemp("", "jh-versiones-*")
	if err != nil {
		sinMontar(err)
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	numeros, err := m.numerosDe(slug, ruta, z)
	if err != nil {
		sinMontar(err)
		return
	}
	for _, v := range faltan {
		k, ok := numeros[v.Tx]
		if !ok {
			m.aMano(m.p.tr("la versión %s de %s: su @%d no está igual en este proyecto; créala tú."), v.Tag, ref, v.Tx)
			continue
		}
		m.version(ref, ruta, v, k, z, tmp)
	}
}

// version monta una en el @k de aquí.
func (m *mudanza) version(ref, ruta string, v mudanzaVersion, k uint64, z *zip.Reader, tmp string) {
	que := m.p.tr("la versión ") + v.Tag + " de " + ref
	notas, err := mudanzaLeer(z, "versiones/"+v.Tag+".md", 1<<20)
	if err != nil {
		m.fallo(que, err)
		return
	}
	if _, err := m.pedir(http.MethodPost, ruta+"/releases", map[string]any{"tag": v.Tag, "title": v.Title, "notes": string(notas), "tx": k, "prerelease": v.Prerelease}); err != nil {
		m.ajusteNo(que, err)
		return
	}
	esta := ruta + "/releases/" + url.PathEscape(v.Tag)
	// Un borrador sin notas nace con unas escritas solas: las del origen estaban vacías.
	if len(strings.TrimSpace(string(notas))) == 0 {
		if _, err := m.pedir(http.MethodPatch, esta, map[string]string{"notes": ""}); err != nil {
			m.ajusteNo(m.p.tr("las notas vacías de ")+que, err)
		}
	}
	entero := true
	for i, a := range v.Adjuntos {
		if a.Path == "" {
			m.aMano(m.p.tr("%s: el adjunto «%s» (%d bytes, sha256 %s) no venía en el zip."), que, a.Name, a.Size, a.SHA256)
			continue
		}
		if err := m.adjunto(ref, v.Tag, a.Name, a.Path, a.SHA256, z, filepath.Join(tmp, "adjunto-"+strconv.Itoa(i))); err != nil {
			m.fallo("el adjunto «"+a.Name+"» de "+que, err)
			entero = false
		}
	}
	switch {
	case v.Draft:
		if v.Scheduled != nil {
			m.aMano(m.p.tr("%s: estaba programada para %s y queda en borrador; prográmala tú."), que, v.Scheduled.UTC().Format(time.RFC3339))
		}
		m.listo(m.p.tr("%s: en borrador, en @%d"), que, k)
		return
	case !entero:
		m.aMano(m.p.tr("%s: queda en borrador porque le falta un adjunto. Para montarla sin avisar a nadie, bórrala y repite con --completar."), que)
		return
	}
	q := url.Values{"imported": {"true"}}
	if !v.CreatedAt.IsZero() {
		q.Set("created_at", v.CreatedAt.UTC().Format(time.RFC3339))
	}
	if v.Published != nil {
		q.Set("published_at", v.Published.UTC().Format(time.RFC3339))
	}
	if v.Latest {
		q.Set("latest", "true")
	}
	retirada := ""
	if v.Withdrawn != nil {
		motivo := v.Reason
		if motivo == "" {
			motivo = m.p.tr("Retirada en la instalación de origen")
		}
		q.Set("withdrawn_reason", motivo)
		retirada = ", retirada"
	}
	if _, err := m.pedirCon(http.MethodPost, esta+"/publish", q, nil); err != nil {
		m.aMano(m.p.tr("%s: queda en borrador y sin publicar (%s). Publicarla tú avisa a quien sigue el proyecto."), que, err.Error())
		return
	}
	m.listo(m.p.tr("%s: publicada en @%d%s, sin avisos"), que, k, retirada)
}

// adjunto saca uno del zip, mira que su suma sea la que decía la exportación y lo sube.
func (m *mudanza) adjunto(ref, tag, nombre, ruta, suma string, z *zip.Reader, destino string) error {
	i := slices.IndexFunc(z.File, func(f *zip.File) bool { return f.Name == ruta })
	if i < 0 || !strings.HasPrefix(ruta, "versiones/adjuntos/") {
		return errors.New("no está en el zip")
	}
	defer func() { _ = os.Remove(destino) }()
	if err := mudanzaExtraer(z.File[i], destino, 0o600); err != nil {
		return err
	}
	f, err := os.Open(destino)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	_ = f.Close()
	if err != nil {
		return err
	}
	if !strings.EqualFold(suma, hex.EncodeToString(h.Sum(nil))) {
		return errors.New("su suma no es la que dice la exportación: no se sube")
	}
	var salida bytes.Buffer
	return m.otra(&salida, []string{ref, tag, destino}, map[string]string{"nombre": nombre}).subirAdjunto(destino)
}
