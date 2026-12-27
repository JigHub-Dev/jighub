package terminal

// Entrar, salir y usar la sesión. Una persona entra con el código de dispositivo (RFC 8628) y la prueba de clave DPoP que ya
// pide jighub a las máquinas; el token de refresco es de un solo uso y cada uso demuestra la clave.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

var b64 = base64.RawURLEncoding

// prueba es la cabecera DPoP de un POST a htu (RFC 9449), firmada con la clave de esta máquina.
func prueba(clave ed25519.PrivateKey, htu string, ahora time.Time) (string, error) {
	jti := make([]byte, 18)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	cabecera, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519",
		"jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64.EncodeToString(clave.Public().(ed25519.PublicKey))}})
	datos, _ := json.Marshal(map[string]any{"jti": b64.EncodeToString(jti), "htm": http.MethodPost, "htu": htu, "iat": ahora.Unix()})
	firmar := b64.EncodeToString(cabecera) + "." + b64.EncodeToString(datos)
	return firmar + "." + b64.EncodeToString(ed25519.Sign(clave, []byte(firmar))), nil
}

type tokenOAuth struct {
	Access      string `json:"access_token"`
	Type        string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Refresh     string `json:"refresh_token"`
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

// formulario hace un POST de máquina a /oauth/…; con clave, con su prueba.
func (p *peticion) formulario(base, ruta string, form url.Values, clave ed25519.PrivateKey) (*respuesta, error) {
	cab := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if clave != nil {
		proof, err := prueba(clave, base+ruta, p.e.Ahora())
		if err != nil {
			return nil, fallo(salidaOtro, "No hay de dónde sacar azar para firmar.")
		}
		cab["DPoP"] = proof
	}
	return pedir(p.ctx, p.e.Transporte, base, http.MethodPost, ruta, nil, []byte(form.Encode()), cab)
}

func errorOAuth(r *respuesta, t tokenOAuth) *falla {
	if t.Error == "" {
		return errorAPI(r)
	}
	return fallo(salidaDe(r.estado), linea(t.Description)+" ("+linea(t.Error)+")")
}

// deSesion pone en s el par de tokens recién emitido. Solo vale el de la API: una instalación anterior daría otra cosa.
func (p *peticion) deSesion(s *sesion, t tokenOAuth) error {
	if !strings.EqualFold(t.Type, "Bearer") || !strings.HasPrefix(t.Access, "jh_oat_") || !strings.HasPrefix(t.Refresh, "jh_ort_") {
		return fallo(salidaServidor, "El servidor no dio un token de la API. ¿Está su jighub al día?")
	}
	p.ocultos.anota(t.Access, t.Refresh)
	s.Token, s.Refresco = t.Access, t.Refresh
	s.Vence = p.e.Ahora().Add(time.Duration(min(max(t.ExpiresIn, 0), 86400)) * time.Second)
	return nil
}

var reUserCode = regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`)

func (p *peticion) entrarConCodigo(base string) (sesion, error) {
	s := sesion{Servidor: base, Clase: claseDispositivo}
	_, clave, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return s, fallo(salidaOtro, "No hay de dónde sacar azar para la clave.")
	}
	s.Clave = clave.Seed()
	r, err := p.formulario(base, "/oauth/device_authorization", url.Values{"client_id": {terminalid.ClientID}, "machine_name": {p.e.Maquina}, "machine_os": {p.e.Sistema}}, clave)
	if err != nil {
		return s, err
	}
	var d struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
		tokenOAuth
	}
	jerr := json.Unmarshal(r.datos, &d)
	if r.estado != http.StatusOK {
		return s, errorOAuth(r, d.tokenOAuth)
	}
	if jerr != nil || !reUserCode.MatchString(d.UserCode) || d.DeviceCode == "" {
		return s, fallo(salidaServidor, "El servidor no dio un código de dispositivo. ¿Es la dirección de un jighub?")
	}
	p.ocultos.anota(d.DeviceCode)
	// La dirección la arma el programa con el servidor que escribiste, no la que venga en la respuesta.
	p.di("Abre %s/dispositivo en tu navegador y escribe este código:\n\n    %s\n\nComprueba allí qué pide antes de aprobar. Para que «%s subir» cree el proyecto de un repositorio que ya tienes, marca «Todos los que puedes ver» y «Crear proyectos nuevos vacíos». Para proponer cambios en un proyecto ajeno, pulsa allí «Para proponer cambios» y marca el proyecto (si vas a derivarlo, «Para proponer desde un derivado»). Esperando...", base, d.UserCode, terminalid.Nombre)
	espera := time.Duration(min(max(d.Interval, 5), 60)) * time.Second
	limite := p.e.Ahora().Add(time.Duration(min(max(d.ExpiresIn, 60), 900)) * time.Second)
	for {
		if err := p.e.Dormir(p.ctx, espera); err != nil {
			return s, err
		}
		if p.e.Ahora().After(limite) {
			return s, fallo(salidaSesion, "El código venció sin aprobarse. Vuelve a entrar: "+terminalid.Nombre+" entrar "+base)
		}
		r, err := p.formulario(base, "/oauth/token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "client_id": {terminalid.ClientID}, "device_code": {d.DeviceCode}}, clave)
		if err != nil {
			return s, err
		}
		var t tokenOAuth
		_ = json.Unmarshal(r.datos, &t)
		switch {
		case r.estado == http.StatusOK:
			return s, p.deSesion(&s, t)
		case t.Error == "authorization_pending":
		case t.Error == "slow_down":
			espera += 5 * time.Second
		case t.Error == "access_denied":
			return s, fallo(salidaSesion, "La petición no se aprobó (access_denied). Vuelve a entrar: "+terminalid.Nombre+" entrar "+base)
		case t.Error == "expired_token":
			return s, fallo(salidaSesion, "El código venció sin aprobarse (expired_token). Vuelve a entrar: "+terminalid.Nombre+" entrar "+base)
		default:
			return s, errorOAuth(r, t)
		}
	}
}

var reTokenLargo = regexp.MustCompile(`^jh_(pat|agt)_[A-Za-z0-9]{20,100}$`)

func (p *peticion) entrarConToken(base string) (sesion, error) {
	s := sesion{Servidor: base, Clase: claseToken}
	if p.e.EntradaEsTerminal {
		return s, uso("El token se pasa por una tubería (" + terminalid.Nombre + " entrar <dirección> --con-token < archivo): tecleado quedaría a la vista.")
	}
	raw, err := io.ReadAll(io.LimitReader(p.e.Entrada, 4<<10))
	if err != nil {
		return s, fallo(salidaOtro, "No se pudo leer la entrada.")
	}
	s.Token = strings.TrimSpace(string(raw))
	p.ocultos.anota(s.Token)
	if !reTokenLargo.MatchString(s.Token) {
		return s, uso("Lo que llegó por la entrada no es un token jh_pat_ o jh_agt_.")
	}
	return s, nil
}

type cuenta struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind"`
	// Responsible es quien responde por un agente: una persona (user) o una organización (org).
	Responsible *struct {
		Kind   string `json:"kind"`
		Handle string `json:"handle"`
	} `json:"responsible"`
	Token *struct {
		Permissions  []string  `json:"permissions"`
		ProjectIDs   []string  `json:"project_ids"`
		ExpiresAt    time.Time `json:"expires_at"`
		Environments []string  `json:"deploy_environments"`
	} `json:"token"`
	Orgs []struct {
		Slug string `json:"slug"`
		Role string `json:"role"`
	} `json:"orgs"`
	// Incomplete es lo que el servidor no pudo leer de la cuenta.
	Incomplete []string `json:"incomplete"`
}

// quienEs pregunta por la cuenta del token de s, sin tocar lo guardado.
func (p *peticion) quienEs(s sesion) (cuenta, error) {
	var u cuenta
	r, err := pedir(p.ctx, p.e.Transporte, s.Servidor, http.MethodGet, "/api/v1/user", nil, nil, map[string]string{"Authorization": "Bearer " + s.Token})
	if err != nil {
		return u, err
	}
	if r.estado != http.StatusOK {
		return u, errorAPI(r)
	}
	if json.Unmarshal(r.datos, &u) != nil || u.Handle == "" {
		return u, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	return u, nil
}

func (p *peticion) entrar() error {
	if _, sobra := p.valores["servidor"]; sobra {
		return uso("«entrar» lleva la dirección como argumento, sin --servidor.")
	}
	base, err := servidor(p.args[0])
	if err != nil {
		return err
	}
	// Antes de pedir nada: si no se va a poder guardar, mejor saberlo ya.
	if err := p.alm.preparar(); err != nil {
		return err
	}
	alm := p.alm.de(base)
	if err := alm.preparar(); err != nil {
		return err
	}
	var s sesion
	if p.marcas["con-token"] {
		s, err = p.entrarConToken(base)
	} else {
		s, err = p.entrarConCodigo(base)
	}
	if err != nil {
		return err
	}
	u, err := p.quienEs(s)
	// Un token sin user.read es bueno: no deja leer la cuenta, pero lo demás que lleve funciona. Se entra igual.
	sinPerfil := ""
	if err != nil {
		if !p.marcas["con-token"] || !faltaLeerPerfil(err) {
			if s.Clase == claseDispositivo { // no se va a guardar: que no quede abierta
				p.ocultos.anota(s.Token, s.Refresco)
				if p.revocar(s) != nil {
					p.di("La sesión recién aprobada no se pudo cerrar en %s: ciérrala en Ajustes → Máquinas y claves → Máquinas.", s.Servidor)
				}
			}
			return err
		}
		sinPerfil = err.Error()
		u.Kind = "person"
		if strings.HasPrefix(s.Token, "jh_agt_") {
			u.Kind = "agent"
		}
	}
	soltar, err := alm.cerrojo()
	if err != nil {
		return err
	}
	defer soltar()
	antes, errAntes := alm.leerPropia()
	p.leida = nil
	if err := alm.guardar(s); err != nil {
		return err
	}
	p.avisarSinLlavero(alm)
	if sinPerfil != "" {
		p.di("Entraste en %s. El token no lleva user.read, así que no se puede decir quién eres ni tus organizaciones; lo demás funciona según sus permisos.", s.Servidor)
		p.di("%s", sinPerfil)
	} else {
		p.di("Entraste en %s como @%s.", s.Servidor, linea(u.Handle))
	}
	p.di("Para empezar: «%s guia» enseña lo que puedes hacer y «%s proyectos», lo que ves.", terminalid.Nombre, terminalid.Nombre)
	if u.Kind == "agent" {
		p.di("Lo que tenías a medias: «%s retomar». Para coger trabajo: «%s cola siguiente».", terminalid.Nombre, terminalid.Nombre)
	} else {
		p.di("Si ya tienes un repositorio de git, «%s subir .» desde su carpeta lo sube con su historia a un proyecto nuevo. Lo que le falta a tu cuenta: «%s primeros-pasos».",
			terminalid.Nombre, terminalid.Nombre)
		p.di("Para proponer un cambio a un proyecto ajeno: «%s contribuir organización/proyecto».", terminalid.Nombre)
		p.di("Si te invitaron a un proyecto, acepta antes el enlace en el navegador (crear la cuenta no lo acepta). Después «%s proyecto primeros-pasos organización/proyecto» da las órdenes para traerlo y trabajar en él.", terminalid.Nombre)
	}
	p.avisarJig(s, u.Kind == "agent")
	if errAntes == nil && antes.Clase == claseDispositivo { // la sesión que se reemplaza no debe quedar viva
		p.ocultos.anota(antes.Token, antes.Refresco)
		if p.revocar(antes) != nil {
			p.di("La sesión anterior no se pudo cerrar en %s: ciérrala en Ajustes → Máquinas y claves → Máquinas.", antes.Servidor)
		}
	}
	p.limpiarVieja(s)
	return nil
}

// avisarJig dice, al acabar de entrar, la orden que falta si jig no tiene sesión en el servidor que recibe los repositorios:
// «jh subir» y «jig clone» van con la sesión de jig, no con esta. Solo pregunta; con sesión, o si algo no contesta, calla.
func (p *peticion) avisarJig(s sesion, agente bool) {
	fija, antes := p.fija, p.ctx
	ctx, cancelar := context.WithTimeout(antes, 10*time.Second)
	defer cancelar()
	p.fija, p.ctx = &s, ctx
	defer func() { p.fija, p.ctx = fija, antes }()
	t, err := p.dondeRecibe()
	if err != nil {
		return
	}
	_, err = p.jigAlcanza(t.Remoto, proyectoSonda)
	falta := errors.Is(err, errSinJig)
	// Sin sesión (o caducada) jig contesta con la orden para entrar; otro fallo no es de sesión.
	if !falta && (err == nil || !strings.Contains(err.Error(), "jig login")) {
		return
	}
	entra := p.ordenJig() + " login " + t.Remoto
	if falta {
		entra = "curl -fsSL " + s.Servidor + "/install.sh | sh && ~/.jig/bin/jig login " + t.Remoto
	}
	como := p.tr("al aprobar, marca «Todos en los que tengas un rol» y «Entrar cambios al tronco»")
	if agente {
		como = p.tr("quien responde por ti lo aprueba eligiéndote en «En nombre de»")
	}
	p.di("«%s subir» y «jig clone» necesitan que jig entre también en ese servidor: %s   (%s)", terminalid.Nombre, entra, como)
}

// ordenJig es cómo escribir jig en este terminal: fuera del PATH, con la ruta donde lo deja el instalador.
func (p *peticion) ordenJig() string {
	if _, err := exec.LookPath("jig"); err != nil {
		if casa := p.e.Var("HOME"); casa != "" {
			if _, err := exec.LookPath(filepath.Join(casa, ".jig", "bin", "jig")); err == nil {
				return "~/.jig/bin/jig"
			}
		}
	}
	return "jig"
}

// faltaLeerPerfil dice si el «no» de GET /api/v1/user es por el permiso user.read, con el token ya dado por bueno.
func faltaLeerPerfil(err error) bool {
	var f *falla
	return errors.As(err, &f) && f.estado == http.StatusForbidden && strings.Contains(f.msg, "user.read")
}

func (p *peticion) revocar(s sesion) error {
	r, err := p.formulario(s.Servidor, "/oauth/revoke", url.Values{"client_id": {terminalid.ClientID}, "token": {s.Refresco}}, nil)
	if err != nil {
		return err
	}
	if r.estado != http.StatusOK {
		return errorAPI(r)
	}
	return nil
}

// salir revoca la sesión en el servidor y borra lo guardado, salga como salga lo primero.
func (p *peticion) salir() error {
	alm, err := p.ranura()
	if errors.Is(err, errSinSesion) {
		p.di("No había ninguna sesión guardada.")
		return nil
	} else if err != nil {
		return err
	}
	soltar, err := alm.cerrojo()
	if err != nil {
		return err
	}
	defer soltar()
	s, err := alm.leerPropia()
	if errors.Is(err, errSinSesion) {
		p.di("No había ninguna sesión guardada.")
		return nil
	} else if err != nil { // un archivo roto o abierto también se borra
		if berr := alm.borrar(); berr != nil {
			return berr
		}
		p.di("Se borró la sesión guardada. No se pudo leer, así que no se cerró en el servidor: mira Ajustes → Máquinas y claves → Máquinas.")
		return nil
	}
	p.ocultos.anota(s.Token, s.Refresco)
	var errRevocar error
	if s.Clase == claseDispositivo {
		errRevocar = p.revocar(s)
	}
	if err := alm.borrar(); err != nil {
		return err
	}
	switch {
	case errRevocar != nil:
		return fallo(salidaServidor, "Se borró la sesión de esta máquina, pero no se pudo cerrar en "+s.Servidor+": ciérrala en Ajustes → Máquinas y claves → Máquinas. ("+errRevocar.Error()+")")
	case s.Clase == claseToken:
		p.di("Se borró el token de esta máquina. El token sigue valiendo: revócalo en jighub si ya no lo quieres.")
	default:
		p.di("Sesión cerrada en %s y borrada de esta máquina.", s.Servidor)
	}
	return nil
}

// sesionVigente lee la sesión y, si el token de una persona está por vencer (o es `gastado`, que el servidor ya rechazó),
// pide otro con el cerrojo tomado: otro proceso puede haberlo hecho entretanto.
func (p *peticion) sesionVigente(gastado string) (sesion, error) {
	if p.fija != nil {
		return *p.fija, nil
	}
	alm, err := p.ranura()
	if err != nil {
		return sesion{}, err
	}
	vale := func(s sesion) bool {
		return s.Clase != claseDispositivo || (s.Token != gastado && p.e.Ahora().Add(30*time.Second).Before(s.Vence))
	}
	if c := p.leida; c != nil && c.dir == alm.dir && p.e.Ahora().Before(c.hasta) && vale(c.s) {
		p.ocultos.anota(c.s.Token, c.s.Refresco)
		return c.s, nil
	}
	s, err := alm.leerPropia()
	if errors.Is(err, errSinSesion) && p.destino != "" {
		err = fallo(salidaSesion, "No has entrado en "+p.destino+". Usa: "+terminalid.Nombre+" entrar "+p.destino)
	}
	if err != nil {
		return s, err
	}
	p.ocultos.anota(s.Token, s.Refresco)
	if vale(s) {
		p.recuerda(alm.dir, s)
		return s, nil
	}
	soltar, err := alm.cerrojo()
	if err != nil {
		return s, err
	}
	defer soltar()
	nueva, err := alm.leerPropia()
	if err != nil {
		return nueva, err
	}
	p.ocultos.anota(nueva.Token, nueva.Refresco)
	if nueva.Servidor != s.Servidor {
		return nueva, fallo(salidaSesion, "La sesión cambió de servidor mientras tanto: repite la orden.")
	}
	if vale(nueva) {
		p.recuerda(alm.dir, nueva)
		return nueva, nil
	}
	if len(nueva.Clave) != ed25519.SeedSize {
		return nueva, fallo(salidaSesion, "La sesión guardada no tiene su clave. Vuelve a entrar.")
	}
	// Un Ctrl-C a mitad gastaría el refresco sin guardar el nuevo.
	con := *p
	con.ctx = context.WithoutCancel(p.ctx)
	r, err := con.formulario(nueva.Servidor, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {terminalid.ClientID}, "refresh_token": {nueva.Refresco}},
		ed25519.NewKeyFromSeed(nueva.Clave))
	if err != nil {
		return nueva, err
	}
	var t tokenOAuth
	_ = json.Unmarshal(r.datos, &t)
	if r.estado != http.StatusOK {
		if t.Error == "invalid_grant" {
			return nueva, fallo(salidaSesion, "Tu sesión venció o se revocó. Vuelve a entrar: "+terminalid.Nombre+" entrar "+nueva.Servidor)
		}
		return nueva, errorOAuth(r, t)
	}
	if err := p.deSesion(&nueva, t); err != nil {
		return nueva, err
	}
	p.recuerda(alm.dir, nueva)
	return nueva, alm.guardar(nueva)
}

// api llama a la API con la sesión. `cuerpo` se manda como JSON; devuelve la respuesta 2xx tal cual.
func (p *peticion) api(metodo, ruta string, q url.Values, cuerpo any) ([]byte, error) {
	var raw []byte
	var cab map[string]string
	if cuerpo != nil {
		var err error
		if raw, err = json.Marshal(cuerpo); err != nil {
			return nil, err
		}
		cab = map[string]string{"Content-Type": "application/json"}
	}
	return p.enviar(metodo, ruta, q, raw, cab)
}

// enviar es api con el cuerpo tal como va y sus cabeceras.
func (p *peticion) enviar(metodo, ruta string, q url.Values, raw []byte, extra map[string]string) ([]byte, error) {
	r, err := p.enviarEntero(metodo, ruta, q, raw, extra)
	if err != nil {
		return nil, err
	}
	return r.datos, nil
}

// enviarEntero es enviar con las cabeceras de la respuesta.
func (p *peticion) enviarEntero(metodo, ruta string, q url.Values, raw []byte, extra map[string]string) (*respuesta, error) {
	gastado := ""
	for intento := 0; ; intento++ {
		s, err := p.sesionVigente(gastado)
		if err != nil {
			return nil, err
		}
		cab := map[string]string{}
		maps.Copy(cab, extra)
		cab["Authorization"] = "Bearer " + s.Token
		r, err := pedir(p.ctx, p.e.Transporte, s.Servidor, metodo, ruta, q, raw, cab)
		if err != nil {
			if metodo != http.MethodGet && !sinEnviar(causaDeRed(err)) {
				return nil, fallo(salidaServidor, err.Error()+"\nNo se sabe si llegó: compruébalo antes de repetir.")
			}
			return nil, err
		}
		// Un 401 no hizo nada: se puede repetir una vez con el token recién pedido.
		if r.estado == http.StatusUnauthorized && intento == 0 && s.Clase == claseDispositivo {
			gastado = s.Token
			continue
		}
		if r.estado < 200 || r.estado > 299 {
			return nil, errorAPI(r)
		}
		return r, nil
	}
}
