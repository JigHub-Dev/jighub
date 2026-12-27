package terminal

// `jh subir --ci`: la subida sin nadie delante, en el CI de quien tiene el repositorio. La credencial es el token de un agente
// (jh_agt_, se crea en la web) y llega por JH_TOKEN o por el archivo que diga JH_TOKEN_FILE: nunca como argumento, no se
// guarda ni se imprime, y git y jig no la heredan. jig no la recibe: se canjea en /oauth/token (RFC 8693, el canje de
// siempre) por un token de minutos para jigd, limitado a ese proyecto y ligado a una clave de un solo uso (DPoP), que jig lee
// de JIG_TOKEN_FILE. Nada de esto crea proyectos ni usa o toca una sesión guardada.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

var (
	variableToken        = strings.ToUpper(terminalid.Nombre) + "_TOKEN"
	variableTokenArchivo = variableToken + "_FILE"
	variableServidor     = strings.ToUpper(terminalid.Nombre) + "_SERVIDOR"
)

// reintentoCanje es cuánto se espera para pedir otra vez un token que no se pudo renovar.
const reintentoCanje = 15 * time.Second

// Ante un 503 en el canje: cuántas veces se repite y cuánto se espera en total como mucho.
const (
	esperasCanje    = 4
	topeEsperaCanje = 45 * time.Second
)

// tokenDelEntorno lee el token y lo quita del entorno antes de que se arranque ningún otro programa.
func (p *peticion) tokenDelEntorno() (string, error) {
	texto, archivo := p.e.Var(variableToken), p.e.Var(variableTokenArchivo)
	_ = os.Unsetenv(variableToken)
	_ = os.Unsetenv(variableTokenArchivo)
	switch {
	case texto != "" && archivo != "":
		return "", uso("Pon " + variableToken + " o " + variableTokenArchivo + ", no los dos.")
	case archivo != "":
		f, err := abrir(archivo)
		if err != nil {
			return "", fallo(salidaSesion, "No se pudo abrir el archivo que dice "+variableTokenArchivo+".")
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 4<<10))
		if err != nil {
			return "", fallo(salidaSesion, "No se pudo leer el archivo que dice "+variableTokenArchivo+".")
		}
		texto = string(raw)
	case texto == "":
		return "", fallo(salidaSesion, "--ci toma el token de la variable "+variableToken+" o del archivo que diga "+variableTokenArchivo+
			", y no hay ninguno. Es el de un agente (jh_agt_): se crea en la web y se guarda como secreto del CI.")
	}
	token := strings.TrimSpace(texto)
	p.ocultos.anota(token)
	if !reTokenLargo.MatchString(token) {
		por := variableToken
		if archivo != "" {
			por = variableTokenArchivo
		}
		return "", fallo(salidaSesion, "Lo que llegó por "+por+" no es un token jh_agt_ o jh_pat_.")
	}
	return token, nil
}

// prepararCI deja la petición con la sesión del entorno y a jig con su token. Devuelve cómo recogerlo todo.
func (p *peticion) prepararCI() (func(), error) {
	org, nombre := p.valores["dueno"], p.valores["nombre"]
	if org == "" || nombre == "" {
		return nil, uso("Con --ci di a dónde va: --dueno <organización> --nombre <proyecto>.")
	}
	if !reProyecto.MatchString(org + "/" + nombre) {
		return nil, uso("«" + linea(org+"/"+nombre) + "» no sirve de organización/nombre.")
	}
	direccion := p.valores["servidor"]
	if direccion == "" {
		direccion = p.e.Var(variableServidor)
	}
	if direccion == "" {
		return nil, uso("Con --ci di el servidor: --servidor https://... o la variable " + variableServidor + ".")
	}
	base, err := servidor(direccion)
	if err != nil {
		return nil, err
	}
	token, err := p.tokenDelEntorno()
	if err != nil {
		return nil, err
	}
	p.fija = &sesion{Servidor: base, Clase: claseToken, Token: token}
	p.sinCrear = true
	t, err := p.dondeRecibe()
	var f *falla
	if errors.As(err, &f) && f.salida == salidaSesion {
		// Aquí no hay a quién mandar a «jh entrar»: lo que no vale es el secreto del CI.
		return nil, fallo(salidaSesion, "El token no vale: venció o se revocó. Crea otro para el agente en la web y cámbialo en el secreto del CI ("+variableToken+").")
	}
	if err != nil {
		return nil, err
	}
	ya, err := p.buscarProyecto(org, nombre)
	if err != nil {
		return nil, err
	}
	if ya == nil {
		return nil, noSeCrea(org, nombre)
	}
	if !reProyectoJig.MatchString(ya.JigProject) {
		return nil, fallo(salidaServidor, "El servidor dio un nombre de proyecto de jig que no se entiende.")
	}
	return p.jigConToken(t.Remoto, ya.JigProject, token)
}

// noSeCrea es lo que se dice cuando falta el proyecto y nadie está para decidir que se haga.
func noSeCrea(org, nombre string) error {
	return fallo(salidaNoExiste, linea(org+"/"+nombre)+" no existe o el token no lo ve, y sin nadie delante no se crea. Créalo una vez: «"+
		terminalid.Nombre+" subir» desde tu máquina, o en la web (Nuevo proyecto, «Voy a subir un repositorio que ya tengo»).")
}

// claveParaJig es la clave en el PKCS#8 v2 que lee jig (RFC 5958, con la pública dentro: el v1 de x509 no le sirve).
func claveParaJig(k ed25519.PrivateKey) []byte {
	b := []byte{0x30, 0x51, 0x02, 0x01, 0x01, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20}
	b = append(b, k.Seed()...)
	b = append(b, 0x81, 0x21, 0x00)
	return append(b, k[ed25519.SeedSize:]...)
}

// canje es lo que hace falta para pedir un token de jigd, sin nada de la petición: la renovación corre aparte.
type canje struct {
	transporte           http.RoundTripper
	ahora                func() time.Time
	base, largo, alcance string
	audiencia            string
	clave                ed25519.PrivateKey
}

// pide canjea el token y, si el servidor no puede atender (503), espera lo que diga su Retry-After y repite: el canje solo
// emite un token de minutos, así que repetirlo no duplica nada. Cada envío lleva su prueba, porque la anterior pudo quedar
// gastada. La renovación corre sin reintentos en el contexto: ella ya repite a su ritmo.
func (c canje) pide(ctx context.Context) (tokenOAuth, *respuesta, error) {
	con := reintentosDe(ctx)
	var esperado time.Duration
	for esperas := 0; ; esperas++ {
		t, r, err := c.pideUnaVez(ctx)
		if err != nil || r.estado != http.StatusServiceUnavailable || con.dormir == nil || esperas >= esperasCanje {
			return t, r, err
		}
		espera, porque := pideEsperar(r, true)
		if porque == "" || espera <= 0 || espera > esperaMaxima || esperado+espera > topeEsperaCanje {
			return t, r, nil
		}
		esperado += espera
		fmt.Fprintf(con.aviso, "%s: se repite en %d s.\n", porque, int(espera/time.Second))
		if err := con.dormir(ctx, espera); err != nil {
			return t, nil, err
		}
	}
}

func (c canje) pideUnaVez(ctx context.Context) (tokenOAuth, *respuesta, error) {
	var t tokenOAuth
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "subject_token": {c.largo},
		"subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"}, "scope": {c.alcance}}
	if c.audiencia != "" {
		form.Set("audience", c.audiencia)
	}
	proof, err := prueba(c.clave, c.base+"/oauth/token", c.ahora())
	if err != nil {
		return t, nil, fallo(salidaOtro, "No hay de dónde sacar azar para firmar.")
	}
	r, err := pedir(ctx, c.transporte, c.base, http.MethodPost, "/oauth/token", nil, []byte(form.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "DPoP": proof})
	if err != nil {
		return t, nil, err
	}
	_ = json.Unmarshal(r.datos, &t)
	return t, r, nil
}

func errorDeCanje(r *respuesta, t tokenOAuth) error {
	switch t.Error {
	case "invalid_grant":
		return fallo(salidaSesion, "El token no vale: venció o se revocó.")
	case "invalid_scope":
		return fallo(salidaPermiso, "Ese token no puede subir a este proyecto: "+linea(t.Description)+
			"\nEl agente necesita un rol en el proyecto, y su token los permisos project.read y project.land.")
	case "invalid_dpop_proof":
		return fallo(salidaServidor, linea(t.Description)+" (mira el reloj de la máquina y usa la dirección pública de la instalación).")
	}
	if r.estado == http.StatusOK {
		return fallo(salidaServidor, "El servidor no dio un token para jig. ¿Está su jighub al día?")
	}
	f := errorOAuth(r, t)
	if r.estado == http.StatusServiceUnavailable {
		f.msg += "\nSin el token para jig no se arrancó y no cambió nada: repite la misma orden dentro de un rato. Si sigue igual, " +
			"avisa a quien administra la instalación."
	}
	return f
}

// ponerEnEntorno pone esas variables a este proceso, y con él a jig; lo que devuelve las deja como estaban.
func ponerEnEntorno(v map[string]string) func() {
	antes := map[string]*string{}
	for k, x := range v {
		antes[k] = nil
		if era, habia := os.LookupEnv(k); habia {
			antes[k] = &era
		}
		_ = os.Setenv(k, x)
	}
	return func() {
		for k, era := range antes {
			if era == nil {
				_ = os.Unsetenv(k)
			} else {
				_ = os.Setenv(k, *era)
			}
		}
	}
}

// jigConToken canjea el token largo por uno de jigd para ese proyecto y se lo deja a jig en una carpeta propia, que se borra
// al terminar. Mientras dure la subida lo renueva antes de que venza.
func (p *peticion) jigConToken(remoto, proyecto, largo string) (func(), error) {
	carpeta, err := os.MkdirTemp("", terminalid.Nombre+"-ci-*") // nace 700
	if err != nil {
		return nil, fallo(salidaOtro, "No se pudo crear una carpeta temporal.")
	}
	limpia := func() { _ = os.RemoveAll(carpeta) }
	recoger := limpia
	defer func() { // si algo falla antes de entregarla
		if recoger != nil {
			recoger()
		}
	}()
	_, clave, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fallo(salidaOtro, "No hay de dónde sacar azar para la clave.")
	}
	// Donde jig busca la clave de un servidor: <JIG_HOME>/remotes/<servidor>/dpop.key. El remoto ya se comprobó (reRemotoJig).
	claves := filepath.Join(carpeta, "remotes", strings.TrimPrefix(remoto, "https://"))
	if err := os.MkdirAll(claves, 0o700); err != nil {
		return nil, fallo(salidaOtro, "No se pudo escribir en la carpeta temporal.")
	}
	if err := os.WriteFile(filepath.Join(claves, "dpop.key"), claveParaJig(clave), 0o600); err != nil {
		return nil, fallo(salidaOtro, "No se pudo escribir en la carpeta temporal.")
	}
	alcance := "project:" + proyecto + ":read"
	if !p.marcas["estado"] {
		alcance += " project:" + proyecto + ":land"
	}
	c := canje{transporte: p.e.Transporte, ahora: p.e.Ahora, base: p.fija.Servidor, largo: largo, alcance: alcance, clave: clave}
	t, r, err := c.pide(p.ctx)
	if err == nil && t.Error == "invalid_target" { // con varios jigd hay que decir cuál
		c.audiencia = remoto
		t, r, err = c.pide(p.ctx)
	}
	if err != nil {
		return nil, err
	}
	if !tokenSirve(t, r) {
		return nil, errorDeCanje(r, t)
	}
	p.ocultos.anota(t.Access)
	archivo := filepath.Join(carpeta, "token")
	if err := reemplazar(archivo, strings.NewReader(t.Access), 0o600); err != nil {
		return nil, fallo(salidaOtro, "No se pudo escribir en la carpeta temporal.")
	}
	parar := p.renovarCanje(c, archivo, t)
	volver := ponerEnEntorno(map[string]string{"JIG_HOME": carpeta, "JIG_TOKEN_FILE": archivo})
	recoger = nil
	return func() {
		parar()
		volver()
		limpia()
	}, nil
}

// tokenSirve: lo que contestó el canje es un token que jig puede presentar.
func tokenSirve(t tokenOAuth, r *respuesta) bool {
	return r.estado == http.StatusOK && strings.EqualFold(t.Type, "DPoP") && t.Access != ""
}

// renovarCanje pide otro token antes de que venza el que hay y lo deja en archivo, hasta que se llame a lo que devuelve.
func (p *peticion) renovarCanje(c canje, archivo string, primero tokenOAuth) func() {
	dura := func(t tokenOAuth) time.Duration {
		return time.Duration(min(max(t.ExpiresIn, 60), 3600)) * time.Second * 2 / 3
	}
	ctx, cancelar := context.WithCancel(context.Background())
	hecho := make(chan struct{})
	dormirCon, espera := p.e.Dormir, dura(primero)
	go func() {
		defer close(hecho)
		for dormirCon(ctx, espera) == nil && ctx.Err() == nil {
			t, r, err := c.pide(ctx)
			if err != nil || !tokenSirve(t, r) || reemplazar(archivo, strings.NewReader(t.Access), 0o600) != nil {
				espera = reintentoCanje
				continue
			}
			espera = dura(t)
		}
	}()
	return func() {
		cancelar()
		<-hecho
	}
}
