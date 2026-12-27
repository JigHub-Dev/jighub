// Package comprobar revisa una instalación de jighub para quien la administra: los ajustes y lo que jighub necesita de fuera
// (base de datos, jigd, correo, disco y dirección pública). Solo mira: no migra, no crea claves ni carpetas y no escribe
// nada que no borre. Lo usa «jighub admin comprobar» (docs/DESPLIEGUE.md).
// Su informe es para quien opera el servidor, en la terminal: va solo en español (las líneas llevan «idioma: no»).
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
}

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
	add := func(e Estado, detalle, remedio string) {
		rs = append(rs, Resultado{e, "Ajustes", detalle, remedio}) // idioma: no
	}
	local, https := EsLocal(cfg.BaseURL), strings.HasPrefix(cfg.BaseURL, "https://")
	switch {
	case local:
		add(Aviso, "la dirección pública es local ("+cfg.BaseURL+"): nadie más puede entrar", "pon JIGHUB_BASE_URL con el nombre por el que entrará la gente") // idioma: no
	case !https:
		add(Mal, "JIGHUB_BASE_URL sin https: las llaves de acceso no funcionan y la sesión viaja sin cifrar", "pon un proxy con TLS delante y la dirección https://") // idioma: no
	case len(cfg.TrustedProxies) == 0:
		add(Aviso, "sin proxy declarado, todas las visitas que pasen por un proxy parecen venir de él y comparten los frenos", "declara su dirección en JIGHUB_TRUSTED_PROXIES") // idioma: no
	}
	if cfg.Dev && !local {
		add(Mal, "JIGHUB_DEV encendido en una dirección que no es local", "quita JIGHUB_DEV") // idioma: no
	}
	if !local && auth.IPAddress(cfg.BaseURL) {
		add(Aviso, auth.AvisoSinPasskeys, "si quieres passkeys, publica jighub con un nombre de dominio") // idioma: no
	}
	sinOtraAlta := !cfg.GitHub.Enabled() && !cfg.Google.Enabled()
	switch {
	case (correo.Addr == "") != (correo.From == ""):
		add(Mal, "el correo está a medias: hacen falta JIGHUB_SMTP_ADDR y JIGHUB_SMTP_FROM", "completa los dos o quita el que sobra") // idioma: no
	case correo.User != "" && correo.Pass == "":
		add(Mal, "hay usuario de correo sin contraseña", "pon JIGHUB_SMTP_PASS") // idioma: no
	case !correo.Enabled() && cfg.Signup == "open" && sinOtraAlta:
		add(Mal, "registro abierto sin correo ni GitHub ni Google: nadie puede darse de alta", "configura el correo o cambia JIGHUB_SIGNUP") // idioma: no
	}
	if len(rs) == 0 {
		add(Bien, "modo "+string(cfg.Mode)+", "+cfg.BaseURL+", registro "+cfg.Signup, "")
	}
	return rs
}

// Claves mira la clave que cifra las de firma: la del entorno o el archivo de la carpeta de datos. No la crea.
func Claves(delEntorno, carpeta string) Resultado {
	r := Resultado{Nombre: "Clave maestra"}
	if delEntorno == "" {
		if _, err := os.Stat(filepath.Join(carpeta, "secret.key")); errors.Is(err, fs.ErrNotExist) {
			r.Estado, r.Detalle = Aviso, "todavía no hay: «serve» la crea en "+carpeta        // idioma: no
			r.Remedio = "fija JIGHUB_SECRET_KEY o respalda " + carpeta + " junto con la base" // idioma: no
			return r
		} else if err != nil {
			r.Estado, r.Detalle, r.Remedio = Mal, err.Error(), "da al usuario de jighub acceso a su carpeta de datos" // idioma: no
			return r
		}
	}
	if _, err := secretbox.LoadMasterKey(delEntorno, carpeta); err != nil {
		r.Estado, r.Detalle, r.Remedio = Mal, err.Error(), "repón la clave con la que se cifraron las de firma" // idioma: no
		return r
	}
	r.Detalle = "válida" // idioma: no
	if delEntorno == "" {
		r.Detalle = "en la carpeta de datos (va en el respaldo, no la separes de la base)" // idioma: no
	}
	return r
}

// Carpeta comprueba que se puede escribir en ruta creando un archivo que borra enseguida. No la crea.
func Carpeta(nombre, ruta string) Resultado {
	r := Resultado{Nombre: nombre, Detalle: ruta}
	info, err := os.Stat(ruta)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.Estado, r.Detalle = Aviso, ruta+" no existe todavía (la crea «serve»)" // idioma: no
		return r
	case err != nil:
		r.Estado, r.Detalle = Mal, err.Error()
	case !info.IsDir():
		r.Estado, r.Detalle = Mal, ruta+" no es una carpeta" // idioma: no
	default:
		f, err := os.CreateTemp(ruta, ".comprobar-*")
		if err != nil {
			r.Estado, r.Detalle = Mal, err.Error()
			break
		}
		f.Close()
		if err := os.Remove(f.Name()); err != nil {
			r.Estado, r.Detalle = Mal, err.Error()
		}
	}
	if r.Estado == Mal {
		r.Remedio = "da permiso de escritura al usuario con el que corre jighub" // idioma: no
	}
	return r
}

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
		return Resultado{Aviso, "Disco", "no se pudo medir: " + err.Error(), ""} // idioma: no
	}
	return espacioLibre(uint64(s.Bavail) * uint64(s.Bsize))
}

func espacioLibre(libre uint64) Resultado {
	r := Resultado{Nombre: "Disco", Detalle: fmt.Sprintf("%.1f GB libres", float64(libre)/(1<<30))}
	if libre < discoMinimo {
		r.Estado, r.Remedio = Aviso, "libera espacio o amplía el disco antes de que se llene; «jighub admin diagnostico» dice qué lo ocupa" // idioma: no
	}
	return r
}

// Postgres juzga la versión que anuncia el servidor (server_version_num).
func Postgres(version int) Resultado {
	r := Resultado{Nombre: "Base de datos", Detalle: fmt.Sprintf("PostgreSQL %d, conectada", version/10000)} // idioma: no
	if version/10000 < postgresProbado {
		r.Estado, r.Remedio = Aviso, fmt.Sprintf("jighub se prueba con PostgreSQL %d: actualízala cuando puedas", postgresProbado) // idioma: no
	}
	return r
}

// Migraciones dice si la base va con este binario.
func Migraciones(p db.Pendientes) Resultado {
	r := Resultado{Nombre: "Migraciones"}
	n := len(p.Goose) + len(p.River)
	switch {
	case len(p.Desconocidas) > 0:
		r.Estado = Aviso
		r.Detalle = fmt.Sprintf("la base tiene %d migraciones de una versión posterior a este binario", len(p.Desconocidas)) // idioma: no
		r.Remedio = "usa la versión que las aplicó (docs/ACTUALIZAR.md)"                                                     // idioma: no
	case n == 0:
		r.Detalle = "al día" // idioma: no
	case p.BaseVacia:
		r.Estado, r.Detalle = Aviso, "la base está vacía"             // idioma: no
		r.Remedio = "arranca «serve» o ejecuta «jighub admin migrar»" // idioma: no
	case p.RequiereCorte():
		r.Estado, r.Detalle = Mal, fmt.Sprintf("%d pendientes que la versión en marcha no soporta", n) // idioma: no
		r.Remedio = "para jighub antes de arrancar esta versión (docs/ACTUALIZAR.md)"                  // idioma: no
	default:
		r.Estado, r.Detalle = Aviso, fmt.Sprintf("%d pendientes", n)
		r.Remedio = "se aplican al arrancar «serve» o con «jighub admin migrar»" // idioma: no
	}
	return r
}

// Sitios avisa de proyectos con el sitio encendido en una instalación que ya no los sirve: el proxy puede seguir mandando
// ese dominio aquí, y el DNS apuntando.
func Sitios(dominio string, encendidos int64) []Resultado {
	if dominio != "" || encendidos == 0 {
		return nil
	}
	return []Resultado{{Aviso, "Sitios", fmt.Sprintf("%d proyectos con sitio encendido y JIGHUB_SITES_DOMAIN vacía: no se sirven", encendidos), // idioma: no
		"pon la variable o quita del proxy y del DNS el dominio de los sitios (jighub contesta 421 a lo que llegue por él)"}} // idioma: no
}

// Dueno avisa de una instalación sin nadie.
func Dueno(cuentas int64) Resultado {
	if cuentas == 0 {
		return Resultado{Aviso, "Cuentas", "no hay ninguna", "crea la primera con «jighub admin crear-dueno <usuario>»"} // idioma: no
	}
	return Resultado{Bien, "Cuentas", fmt.Sprintf("%d", cuentas), ""} // idioma: no
}

// Jigd resume un intento de hablar con jigd en donde.
func Jigd(donde string, err error) Resultado {
	if err != nil {
		return Resultado{Mal, "jigd", "no contesta en " + donde + ": " + err.Error(), // idioma: no
			"mira que esté en marcha y que jighub llegue a él (JIGHUB_JIGD_SOCKET o JIGHUB_JIGD_URL)"} // idioma: no
	}
	return Resultado{Bien, "jigd", "contesta en " + donde, ""} // idioma: no
}

// JigDesdeFuera avisa de una instalación publicada en la que nadie puede usar jig desde su máquina: se instala igual y no se
// nota hasta que alguien quiere subir su código. remota es config.JigdRemoteURL.
func JigDesdeFuera(remota string) Resultado {
	if remota == "" {
		return Resultado{Aviso, "jig desde otras máquinas", "falta su dirección para la red: nadie puede usar jig ni subir su código desde su máquina", // idioma: no
			"publica jigd por https, con dirección pública o de tu red, y ponla en JIGD_PUBLIC_URL del .env (JIGHUB_JIGD_PUBLIC_URL); docs/DESPLIEGUE.md"} // idioma: no
	}
	return Resultado{Bien, "jig desde otras máquinas", "abierto en " + remota, ""} // idioma: no
}

// JigdRed pide /v1/health a un jigd por red, que contesta sin credenciales. caFile es el certificado propio, si lo hay.
func JigdRed(ctx context.Context, base, caFile string) Resultado {
	cliente := &http.Client{}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return Jigd(base, err)
		}
		raices := x509.NewCertPool()
		if !raices.AppendCertsFromPEM(pem) {
			return Jigd(base, errors.New("JIGHUB_JIGD_CA_FILE no trae ningún certificado")) // idioma: no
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
		return Jigd(base, fmt.Errorf("respondió %d", resp.StatusCode)) // idioma: no
	}
	return Jigd(base, nil)
}

// Direccion entra por la dirección pública como lo haría una persona y lee /salud: que el proxy llegue a jighub, que el
// certificado valga y lo que jighub diga de sí (respaldo atrasado incluido). Desde el propio servidor la red a veces no
// deja volver por fuera: no llegar es un aviso, no un fallo.
func Direccion(ctx context.Context, cliente *http.Client, base string) Resultado {
	r := Resultado{Nombre: "Dirección pública"} // idioma: no
	sinSeguir := *cliente
	sinSeguir.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/salud", nil)
	if err != nil {
		r.Estado, r.Detalle, r.Remedio = Mal, err.Error(), "revisa JIGHUB_BASE_URL"
		return r
	}
	resp, err := sinSeguir.Do(req)
	if err != nil {
		var certificado *tls.CertificateVerificationError
		if errors.As(err, &certificado) {
			r.Estado, r.Detalle, r.Remedio = Mal, "certificado no válido: "+certificado.Err.Error(), "renueva o corrige el certificado del proxy" // idioma: no
			return r
		}
		r.Estado, r.Detalle = Aviso, "no se llega desde aquí: "+err.Error()                             // idioma: no
		r.Remedio = "compruébalo desde otra máquina; mira el DNS, el proxy y que jighub esté en marcha" // idioma: no
		return r
	}
	defer resp.Body.Close()
	var salud struct{ DB, Jigd, Cola, Respaldo string }
	leido := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&salud) == nil && salud.DB != ""
	switch {
	case !leido:
		r.Estado, r.Detalle = Mal, fmt.Sprintf("%s/salud respondió %d sin ser jighub", base, resp.StatusCode) // idioma: no
		r.Remedio = "el proxy tiene que mandar ese nombre a jighub"                                           // idioma: no
	case resp.StatusCode != http.StatusOK || salud.Cola == "caída": // idioma: no
		r.Estado = Mal
		r.Detalle = fmt.Sprintf("jighub contesta, pero con fallos (base %s, jigd %s, cola %s)", salud.DB, salud.Jigd, oSinDato(salud.Cola)) // idioma: no
		r.Remedio = "mira el registro de jighub"                                                                                            // idioma: no
	case salud.Respaldo == "atrasado":
		r.Estado, r.Detalle = Aviso, "llega a jighub; el último respaldo está atrasado" // idioma: no
		r.Remedio = "revisa la tarea de respaldo (docs/DESPLIEGUE.md, «Respaldos»)"     // idioma: no
	default:
		r.Detalle = "llega a jighub"
	}
	// Las sondas contestan por cualquier nombre; el resto solo por el de la dirección pública.
	if r.Estado == Bien && desviada(ctx, &sinSeguir, base) {
		r.Estado, r.Detalle = Mal, "/salud llega, pero la web contesta 421: el proxy cambia el nombre (Host)"
		r.Remedio = "el proxy tiene que pasar a jighub el Host tal cual llega, y JIGHUB_BASE_URL ser esa dirección" // idioma: no
		return r
	}
	if r.Estado == Bien && resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		if queda := time.Until(resp.TLS.PeerCertificates[0].NotAfter); queda < certificadoMinimo {
			r.Estado, r.Detalle = Aviso, fmt.Sprintf("al certificado le quedan %d días", int(queda.Hours()/24)) // idioma: no
			r.Remedio = "mira por qué el proxy no lo renueva"                                                   // idioma: no
		}
	}
	return r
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

func oSinDato(s string) string {
	if s == "" {
		return "sin dato" // idioma: no
	}
	return s
}

// Correo prueba el servidor de correo sin mandar nada y, con destino, le manda además un mensaje de prueba.
func Correo(cfg notify.MailConfig, destino string) []Resultado {
	return CorreoEn(idioma.Con(context.Background(), string(idioma.ES)), cfg, destino)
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
	return InformeEn(idioma.Con(context.Background(), string(idioma.ES)), w, rs)
}

// InformeEn es Informe en el idioma de ctx.
func InformeEn(ctx context.Context, w io.Writer, rs []Resultado) (mal int) {
	estados := [...]idioma.Texto{textos.OrgHInformeBien, textos.OrgHInformeAviso, textos.OrgHInformeMal}
	var cuenta [3]int
	for _, r := range rs {
		cuenta[r.Estado]++
		fmt.Fprintf(w, "%-6s %s: %s\n", estados[r.Estado].T(ctx), r.Nombre, r.Detalle)
		if r.Remedio != "" && r.Estado != Bien {
			fmt.Fprintf(w, "       → %s\n", r.Remedio)
		}
	}
	fmt.Fprintf(w, "\n%s\n", textos.OrgHInformeResumen.T(ctx, cuenta[Bien], cuenta[Aviso], cuenta[Mal]))
	return cuenta[Mal]
}
