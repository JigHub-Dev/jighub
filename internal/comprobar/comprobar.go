// Package comprobar revisa una instalación de jighub para quien la administra: los ajustes y lo que jighub necesita de fuera
// (base de datos, jigd, correo, disco y dirección pública). Solo mira: no migra, no crea claves ni carpetas y no escribe
// nada que no borre. Lo usa «jighub admin comprobar» (docs/DESPLIEGUE.md).
// En la terminal el informe va en español; la web y la API lo piden en el idioma de quien mira (InformeEn). Los textos están en
// internal/textos/diagnostico_informe.go.
package comprobar

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/secretbox"
	"jighub/internal/textos"
)

// Estado es la gravedad de un resultado.
type Estado int

const (
	Bien  Estado = iota // funciona
	Aviso               // funciona, pero falta algo o conviene mirarlo
	Mal                 // no funciona o deja la instalación expuesta
)

func (e Estado) String() string { return [...]string{"BIEN", "AVISO", "MAL"}[e] }

// Resultado es una línea del informe. Remedio dice qué hacer y va vacío cuando no hay nada que hacer.
type Resultado struct {
	Estado                   Estado
	Nombre, Detalle, Remedio string
	// decir vuelve a escribir la línea en otro idioma; nil en las que ya salieron en el que se pidió (Correo).
	decir func(context.Context) (nombre, detalle, remedio string)
}

// Frase es un trozo de una línea en el idioma que se pida.
type Frase = func(context.Context) string

// Igual es la frase que no se traduce: una ruta, una cifra, el texto de un fallo del sistema.
func Igual(s string) Frase { return func(context.Context) string { return s } }

// Fallo es el texto de err, traducido si lo tiene.
func Fallo(err error) Frase {
	return func(ctx context.Context) string { return idioma.Mensaje(ctx, err) }
}

var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// Linea es un resultado que se puede leer en los dos idiomas; sus campos quedan en español. remedio puede ser nil. Las frases
// se vuelven a pedir al pintar: no deben mirar nada ni cambiar nada, solo escribir lo ya mirado.
func Linea(e Estado, nombre, detalle, remedio Frase) Resultado {
	decir := func(ctx context.Context) (string, string, string) {
		r := ""
		if remedio != nil {
			r = remedio(ctx)
		}
		return nombre(ctx), detalle(ctx), r
	}
	r := Resultado{Estado: e, decir: decir}
	r.Nombre, r.Detalle, r.Remedio = decir(enEspanol)
	return r
}

// En es la línea en el idioma de ctx.
func (r Resultado) En(ctx context.Context) Resultado {
	if r.decir != nil {
		r.Nombre, r.Detalle, r.Remedio = r.decir(ctx)
	}
	return r
}

var sinPasskeys = idioma.Nuevo("the public address is an IP: there are no passkeys (WebAuthn needs a domain name). People sign in with GitHub or SSO, and with the links from “jighub admin crear-dueno” and “jighub admin enlace <user>”; jig, jh, the API and tokens work the same. A name (team.local or an internal domain) brings them back", auth.AvisoSinPasskeys)

// Márgenes a partir de los cuales se avisa.
const (
	discoMinimo       = 2 << 30             // bytes libres
	certificadoMinimo = 14 * 24 * time.Hour // lo que le queda al certificado
	postgresProbado   = 17
)

// EsLocal dice si la dirección solo vale desde la propia máquina.
func EsLocal(base string) bool {
	u, err := url.Parse(base)
	return err == nil && config.HostLocal(u.Hostname())
}

// Ajustes mira lo que se contradice o falta en la configuración ya leída.
func Ajustes(cfg config.Config, correo notify.MailConfig) []Resultado {
	var rs []Resultado
	add := func(e Estado, detalle, remedio Frase) {
		rs = append(rs, Linea(e, textos.ComunAjustes.T, detalle, remedio))
	}
	local, https := EsLocal(cfg.BaseURL), strings.HasPrefix(cfg.BaseURL, "https://")
	switch {
	case local:
		add(Aviso, func(c context.Context) string { return textos.DiagLocal.T(c, cfg.BaseURL) }, textos.DiagLocalRemedio.T)
	case !https:
		add(Mal, textos.DiagSinHTTPS.T, textos.DiagSinHTTPSRemedio.T)
	case len(cfg.TrustedProxies) == 0:
		add(Aviso, textos.DiagSinProxy.T, textos.DiagSinProxyRemedio.T)
	}
	if cfg.Dev && !local {
		add(Mal, textos.DiagDev.T, textos.DiagDevRemedio.T)
	}
	if !local && auth.IPAddress(cfg.BaseURL) {
		add(Aviso, sinPasskeys.T, textos.DiagPasskeysRemedio.T)
	}
	sinOtraAlta := !cfg.GitHub.Enabled() && !cfg.Google.Enabled()
	switch {
	case (correo.Addr == "") != (correo.From == ""):
		add(Mal, textos.DiagCorreoMedias.T, textos.DiagCorreoMediasRem.T)
	case correo.User != "" && correo.Pass == "":
		add(Mal, textos.DiagSinContrasena.T, textos.DiagSinContrasenaRem.T)
	case !correo.Enabled() && cfg.Signup == "open" && sinOtraAlta:
		add(Mal, textos.DiagSinAlta.T, textos.DiagSinAltaRemedio.T)
	}
	if len(rs) == 0 {
		modo, base, alta := string(cfg.Mode), cfg.BaseURL, cfg.Signup
		add(Bien, func(c context.Context) string { return textos.DiagAjustesBien.T(c, modo, base, alta) }, nil)
	}
	return rs
}

// Desconocidas avisa de las variables JIGHUB_ puestas que nada lee. Dice solo el nombre.
func Desconocidas(entorno []string) []Resultado {
	var rs []Resultado
	for _, d := range config.Desconocidas(entorno) {
		remedio := Frase(textos.DiagVarSinUso.T)
		if d.Parecida != "" {
			remedio = func(c context.Context) string { return textos.DiagVarParecida.T(c, d.Parecida) }
		}
		rs = append(rs, Linea(Aviso, textos.ComunAjustes.T, func(c context.Context) string { return textos.DiagVarNadie.T(c, d.Nombre) }, remedio))
	}
	return rs
}

// Claves mira la clave que cifra las de firma: la del entorno o el archivo de la carpeta de datos. No la crea.
func Claves(delEntorno, carpeta string) Resultado {
	linea := func(e Estado, detalle, remedio Frase) Resultado {
		return Linea(e, textos.DiagNomClave.T, detalle, remedio)
	}
	if delEntorno == "" {
		if _, err := os.Stat(filepath.Join(carpeta, "secret.key")); errors.Is(err, fs.ErrNotExist) {
			return linea(Aviso, func(c context.Context) string { return textos.DiagClaveNoHay.T(c, carpeta) },
				func(c context.Context) string { return textos.DiagClaveNoHayRemedio.T(c, carpeta) })
		} else if err != nil {
			return linea(Mal, Fallo(err), textos.DiagClaveSinAcceso.T)
		}
	}
	if _, err := secretbox.LoadMasterKey(delEntorno, carpeta); err != nil {
		detalle := Fallo(err)
		switch {
		case delEntorno != "":
			detalle = textos.DiagClaveEntornoMal.T
		case strings.Contains(err.Error(), "está dañado"): // idioma: no: es el texto de secretbox
			detalle = func(c context.Context) string {
				return textos.DiagClaveDanada.T(c, filepath.Join(carpeta, "secret.key"))
			}
		}
		return linea(Mal, detalle, textos.DiagClaveReponRemedio.T)
	}
	if delEntorno == "" {
		return linea(Bien, textos.DiagClaveEnCarpeta.T, nil)
	}
	return linea(Bien, textos.DiagClaveValida.T, nil)
}

// nombreCarpeta traduce los nombres de las carpetas de jighub.
func nombreCarpeta(nombre string) Frase {
	for _, t := range []idioma.Texto{textos.DiagNomCarpetaDatos, textos.DiagNomCarpetaEntra} {
		if t.En(idioma.ES) == nombre {
			return t.T
		}
	}
	return Igual(nombre)
}

// Carpeta comprueba que se puede escribir en ruta creando un archivo que borra enseguida. No la crea.
func Carpeta(nombre, ruta string) Resultado {
	e, detalle := Bien, Igual(ruta)
	info, err := os.Stat(ruta)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Linea(Aviso, nombreCarpeta(nombre), func(c context.Context) string { return textos.DiagCarpetaNoExiste.T(c, ruta) }, nil)
	case err != nil:
		e, detalle = Mal, Fallo(err)
	case !info.IsDir():
		e, detalle = Mal, func(c context.Context) string { return textos.DiagNoEsCarpeta.T(c, ruta) }
	default:
		f, err := os.CreateTemp(ruta, ".comprobar-*")
		if err != nil {
			e, detalle = Mal, Fallo(err)
			break
		}
		f.Close()
		if err := os.Remove(f.Name()); err != nil {
			e, detalle = Mal, Fallo(err)
		}
	}
	var remedio Frase
	if e == Mal {
		remedio = textos.DiagCarpetaRemedio.T
		if ajuste := ajusteDeCarpeta[nombre]; ajuste != "" {
			remedio = func(c context.Context) string { return textos.DiagCarpetaOtra.T(c, ajuste) }
		}
	}
	return Linea(e, nombreCarpeta(nombre), detalle, remedio)
}

// ajusteDeCarpeta es la variable con la que se cambia cada carpeta que se comprueba.
var ajusteDeCarpeta = map[string]string{"Carpeta de datos": "JIGHUB_DATA_DIR", "Carpeta de recepción": "JIGHUB_SPOOL_DIR"} // idioma: no: son los nombres con los que se pide

// Disco mira el espacio libre donde está ruta (o donde estará, si aún no existe).
func Disco(ruta string) Resultado {
	for {
		if _, err := os.Stat(ruta); err == nil {
			break
		}
		arriba := filepath.Dir(ruta)
		if arriba == ruta {
			break
		}
		ruta = arriba
	}
	var s syscall.Statfs_t
	if err := syscall.Statfs(ruta, &s); err != nil {
		return Linea(Aviso, textos.DiagNomDisco.T, func(c context.Context) string { return textos.DiagDiscoNoMedido.T(c, err.Error()) }, nil)
	}
	return espacioLibre(uint64(s.Bavail) * uint64(s.Bsize))
}

func espacioLibre(libre uint64) Resultado {
	e, gigas := Bien, fmt.Sprintf("%.1f", float64(libre)/(1<<30))
	var remedio Frase
	if libre < discoMinimo {
		e, remedio = Aviso, textos.DiagDiscoRemedio.T
	}
	return Linea(e, textos.DiagNomDisco.T, func(c context.Context) string { return textos.DiagDiscoLibres.T(c, gigas) }, remedio)
}

// Postgres juzga la versión que anuncia el servidor (server_version_num).
func Postgres(version int) Resultado {
	e := Bien
	var remedio Frase
	if version/10000 < postgresProbado {
		e, remedio = Aviso, func(c context.Context) string { return textos.DiagPostgresRemedio.T(c, postgresProbado) }
	}
	return Linea(e, textos.DiagNomBase.T, func(c context.Context) string { return textos.DiagPostgres.T(c, version/10000) }, remedio)
}

// Migraciones dice si la base va con este binario.
func Migraciones(p db.Pendientes) Resultado {
	linea := func(e Estado, detalle, remedio Frase) Resultado {
		return Linea(e, textos.DiagNomMigraciones.T, detalle, remedio)
	}
	n, posteriores := len(p.Goose)+len(p.River), len(p.Desconocidas)
	switch {
	case posteriores > 0:
		return linea(Aviso, func(c context.Context) string { return textos.DiagMigPosteriores.T(c, posteriores) }, textos.DiagMigPosterioresRem.T)
	case n == 0:
		return linea(Bien, textos.DiagMigAlDia.T, nil)
	case p.BaseVacia:
		return linea(Aviso, textos.DiagMigVacia.T, textos.DiagMigVaciaRemedio.T)
	case p.RequiereCorte():
		return linea(Mal, func(c context.Context) string { return textos.DiagMigCorte.T(c, n) }, textos.DiagMigCorteRemedio.T)
	}
	return linea(Aviso, func(c context.Context) string { return textos.DiagMigPendientes.T(c, n) }, textos.DiagMigPendientesRem.T)
}

// Sitios avisa de proyectos con el sitio encendido en una instalación que ya no los sirve: el proxy puede seguir mandando
// ese dominio aquí, y el DNS apuntando.
func Sitios(dominio string, encendidos int64) []Resultado {
	if dominio != "" || encendidos == 0 {
		return nil
	}
	return []Resultado{Linea(Aviso, textos.DiagNomSitios.T, func(c context.Context) string { return textos.DiagSitiosEncendidos.T(c, encendidos) },
		textos.DiagSitiosRemedio.T)}
}

// Dueno avisa de una instalación sin nadie.
func Dueno(cuentas int64) Resultado {
	if cuentas == 0 {
		return Linea(Aviso, textos.DiagNomCuentas.T, textos.DiagSinCuentas.T, textos.DiagSinCuentasRemedio.T)
	}
	return Linea(Bien, textos.DiagNomCuentas.T, Igual(fmt.Sprintf("%d", cuentas)), nil)
}

// Jigd resume un intento de hablar con jigd en donde.
func Jigd(donde string, err error) Resultado {
	donde = config.SinClave(donde)
	lugar := func(c context.Context) string {
		if donde == textos.DiagSinDireccion.En(idioma.ES) {
			return textos.DiagSinDireccion.T(c)
		}
		return donde
	}
	if err != nil {
		return Linea(Mal, Igual("jigd"), func(c context.Context) string {
			return textos.DiagJigdNoContesta.T(c, lugar(c), idioma.Mensaje(c, err))
		},
			textos.DiagJigdRemedio.T)
	}
	return Linea(Bien, Igual("jigd"), func(c context.Context) string { return textos.DiagJigdContesta.T(c, lugar(c)) }, nil)
}

// JigDesdeFuera avisa de una instalación publicada en la que nadie puede usar jig desde su máquina: se instala igual y no se
// nota hasta que alguien quiere subir su código. remota es config.JigdRemoteURL.
func JigDesdeFuera(remota string) Resultado {
	if remota == "" {
		return Linea(Aviso, textos.DiagNomJigFuera.T, textos.DiagJigFueraFalta.T, textos.DiagJigFueraRemedio.T)
	}
	return Linea(Bien, textos.DiagNomJigFuera.T, func(c context.Context) string { return textos.DiagJigFueraAbierto.T(c, remota) }, nil)
}

// errTraducido es un fallo propio de este paquete, con su texto en los dos idiomas.
type errTraducido struct{ decir Frase }

func (e errTraducido) Error() string                      { return e.decir(enEspanol) }
func (e errTraducido) Mensaje(ctx context.Context) string { return e.decir(ctx) }

// JigdRed pide /v1/health a un jigd por red, que contesta sin credenciales. caFile es el certificado propio, si lo hay.
func JigdRed(ctx context.Context, base, caFile string) Resultado {
	cliente := &http.Client{}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			causa := err.Error()
			return Linea(Mal, Igual("jigd"), func(c context.Context) string { return textos.DiagCANoSeLee.T(c, causa) }, textos.DiagCARemedio.T)
		}
		raices := x509.NewCertPool()
		if !raices.AppendCertsFromPEM(pem) {
			return Linea(Mal, Igual("jigd"), textos.DiagCASinCertificado.T, textos.DiagCARemedio.T)
		}
		cliente.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: raices, MinVersion: tls.VersionTLS12}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/health", nil)
	if err != nil {
		return Jigd(base, err)
	}
	resp, err := cliente.Do(req)
	if err != nil {
		return Jigd(base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		codigo := resp.StatusCode
		return Jigd(base, errTraducido{func(c context.Context) string { return textos.DiagRespondio.T(c, codigo) }})
	}
	return Jigd(base, nil)
}

// Direccion entra por la dirección pública como lo haría una persona y lee /salud: que el proxy llegue a jighub, que el
// certificado valga y lo que jighub diga de sí (respaldo atrasado incluido). Desde el propio servidor la red a veces no
// deja volver por fuera: no llegar es un aviso, no un fallo.
func Direccion(ctx context.Context, cliente *http.Client, base string) Resultado {
	linea := func(e Estado, detalle, remedio Frase) Resultado {
		return Linea(e, textos.DiagNomDireccion.T, detalle, remedio)
	}
	sinSeguir := *cliente
	sinSeguir.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/salud", nil)
	if err != nil {
		return linea(Mal, Fallo(err), textos.DiagRevisaBaseURL.T)
	}
	resp, err := sinSeguir.Do(req)
	if err != nil {
		var certificado *tls.CertificateVerificationError
		if errors.As(err, &certificado) {
			causa := certificado.Err.Error()
			return linea(Mal, func(c context.Context) string { return textos.DiagCertificadoMal.T(c, causa) }, textos.DiagCertificadoMalRem.T)
		}
		causa := err.Error()
		return linea(Aviso, func(c context.Context) string { return textos.DiagNoSeLlega.T(c, causa) }, textos.DiagNoSeLlegaRemedio.T)
	}
	defer resp.Body.Close()
	var salud struct{ DB, Jigd, Cola, Respaldo string }
	leido := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&salud) == nil && salud.DB != ""
	e, detalle := Bien, Frase(textos.DiagLlega.T)
	var remedio Frase
	switch {
	case !leido:
		codigo := resp.StatusCode
		e, detalle = Mal, func(c context.Context) string { return textos.DiagNoEsJighub.T(c, base, codigo) }
		remedio = textos.DiagNoEsJighubRemedio.T
	case resp.StatusCode != http.StatusOK || salud.Cola == "caída": // idioma: no
		e = Mal
		detalle = func(c context.Context) string {
			cola := salud.Cola
			if cola == "" {
				cola = textos.DiagSinDato.T(c)
			}
			return textos.DiagConFallos.T(c, salud.DB, salud.Jigd, cola)
		}
		remedio = textos.DiagConFallosRemedio.T
	case salud.Respaldo == "atrasado":
		e, detalle, remedio = Aviso, textos.DiagRespaldoAtrasado.T, textos.DiagRespaldoAtrasadoR.T
	}
	// Las sondas contestan por cualquier nombre; el resto solo por el de la dirección pública.
	if e == Bien && desviada(ctx, &sinSeguir, base) {
		return linea(Mal, textos.DiagHost421.T, textos.DiagHost421Remedio.T)
	}
	if e == Bien && resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		if queda := time.Until(resp.TLS.PeerCertificates[0].NotAfter); queda < certificadoMinimo {
			dias := int(queda.Hours() / 24)
			e, detalle = Aviso, func(c context.Context) string { return textos.DiagCertificadoQuedan.T(c, dias) }
			remedio = textos.DiagCertificadoQuedanR.T
		}
	}
	return linea(e, detalle, remedio)
}

// desviada pide una página corriente y dice si jighub la rechaza por el nombre con el que llegó.
func desviada(ctx context.Context, cliente *http.Client, base string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/robots.txt", nil)
	if err != nil {
		return false
	}
	resp, err := cliente.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusMisdirectedRequest
}

// Correo prueba el servidor de correo sin mandar nada y, con destino, le manda además un mensaje de prueba.
func Correo(cfg notify.MailConfig, destino string) []Resultado {
	return CorreoEn(enEspanol, cfg, destino)
}

// CorreoEn es Correo en el idioma de ctx, para la prueba que se pide desde la web.
func CorreoEn(ctx context.Context, cfg notify.MailConfig, destino string) []Resultado {
	r := Resultado{Nombre: textos.OrgHCorreoNombre.T(ctx)}
	if !cfg.Enabled() {
		r.Estado, r.Detalle = Aviso, textos.OrgHCorreoApagado.T(ctx)
		r.Remedio = textos.OrgHCorreoConfigura.T(ctx)
		if destino != "" {
			r.Estado = Mal // se pidió un envío que no puede salir
		}
		return []Resultado{r}
	}
	cifrado, err := cfg.Probar()
	if err != nil {
		r.Estado, r.Detalle = Mal, cfg.Addr+": "+err.Error()
		r.Remedio = textos.OrgHCorreoRevisa.T(ctx)
		return []Resultado{r}
	}
	r.Detalle = textos.OrgHCorreoAcepta.T(ctx, cfg.Addr)
	if cfg.User != "" {
		r.Detalle += textos.OrgHCorreoYCuenta.T(ctx)
	}
	if !cifrado {
		r.Estado, r.Detalle = Aviso, r.Detalle+textos.OrgHCorreoSinCifrar.T(ctx)
		r.Remedio = textos.OrgHCorreoStartTLS.T(ctx)
	}
	rs := []Resultado{r}
	if destino == "" {
		return rs
	}
	envio := Resultado{Nombre: textos.OrgHCorreoPrueba.T(ctx)}
	a, err := mail.ParseAddress(destino)
	if err != nil {
		envio.Estado, envio.Detalle = Mal, textos.OrgHCorreoNoDireccion.T(ctx, destino)
		return append(rs, envio)
	}
	cuerpo := textos.OrgHCorreoCuerpo.T(ctx, cfg.BaseURL)
	if err := cfg.SMTPSender()(a.Address, textos.OrgHCorreoAsunto.T(ctx), cuerpo, "", ""); err != nil {
		envio.Estado, envio.Detalle = Mal, textos.OrgHCorreoNoSalio.T(ctx, err.Error())
		envio.Remedio = textos.OrgHCorreoRemitente.T(ctx)
	} else {
		envio.Detalle = textos.OrgHCorreoAceptado.T(ctx, a.Address)
	}
	return append(rs, envio)
}

// Informe escribe los resultados y devuelve cuántos están mal.
func Informe(w io.Writer, rs []Resultado) (mal int) {
	return InformeEn(enEspanol, w, rs)
}

// InformeEn es Informe en el idioma de ctx.
func InformeEn(ctx context.Context, w io.Writer, rs []Resultado) (mal int) {
	estados := [...]idioma.Texto{textos.OrgHInformeBien, textos.OrgHInformeAviso, textos.OrgHInformeMal}
	var cuenta [3]int
	for _, r := range rs {
		r = r.En(ctx)
		cuenta[r.Estado]++
		fmt.Fprintf(w, "%-6s %s: %s\n", estados[r.Estado].T(ctx), r.Nombre, r.Detalle)
		if r.Remedio != "" && r.Estado != Bien {
			fmt.Fprintf(w, "       → %s\n", r.Remedio)
		}
	}
	fmt.Fprintf(w, "\n%s\n", textos.OrgHInformeResumen.T(ctx, cuenta[Bien], cuenta[Aviso], cuenta[Mal]))
	return cuenta[Mal]
}
