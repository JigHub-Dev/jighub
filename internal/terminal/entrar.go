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
	p.di("Abre %s/dispositivo en tu navegador y escribe este código:\n\n    %s\n\nComprueba allí qué pide antes de aprobar. Esperando...", base, d.UserCode)
	espera := time.Duration(min(max(d.Interval, 5), 60)) * time.Second
	limite := p.e.Ahora().Add(time.Duration(min(max(d.ExpiresIn, 60), 900)) * time.Second)
	for {
		if err := p.e.Dormir(p.ctx, espera); err != nil {
			return s, err
		}
		if p.e.Ahora().After(limite) {
			return s, fallo(salidaSesion, "El código venció sin aprobarse. Vuelve a entrar.")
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
		case t.Error == "access_denied" || t.Error == "expired_token":
			return s, fallo(salidaSesion, linea(t.Description)+" ("+linea(t.Error)+")")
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
	Token  *struct {
		Permissions []string  `json:"permissions"`
		ProjectIDs  []string  `json:"project_ids"`
		ExpiresAt   time.Time `json:"expires_at"`
	} `json:"token"`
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
	base, err := servidor(p.args[0])
	if err != nil {
		return err
	}
	// Antes de pedir nada: si no se va a poder guardar, mejor saberlo ya.
	if err := p.alm.preparar(); err != nil {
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
	if err != nil {
		return err
	}
	soltar, err := p.alm.cerrojo()
	if err != nil {
		return err
	}
	defer soltar()
	antes, errAntes := p.alm.leer()
	if err := p.alm.guardar(s); err != nil {
		return err
	}
	p.di("Entraste en %s como @%s.", s.Servidor, linea(u.Handle))
	if errAntes == nil && antes.Clase == claseDispositivo { // la sesión que se reemplaza no debe quedar viva
		p.ocultos.anota(antes.Token, antes.Refresco)
		if p.revocar(antes) != nil {
			p.di("La sesión anterior no se pudo cerrar en %s: ciérrala en Ajustes, Máquinas.", antes.Servidor)
		}
	}
	return nil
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
	soltar, err := p.alm.cerrojo()
	if err != nil {
		return err
	}
	defer soltar()
	s, err := p.alm.leer()
	if errors.Is(err, errSinSesion) {
		p.di("No había ninguna sesión guardada.")
		return nil
	} else if err != nil { // un archivo roto o abierto también se borra
		if berr := p.alm.borrar(); berr != nil {
			return berr
		}
		p.di("Se borró la sesión guardada. No se pudo leer, así que no se cerró en el servidor: mira Ajustes, Máquinas.")
		return nil
	}
	p.ocultos.anota(s.Token, s.Refresco)
	var errRevocar error
	if s.Clase == claseDispositivo {
		errRevocar = p.revocar(s)
	}
	if err := p.alm.borrar(); err != nil {
		return err
	}
	switch {
	case errRevocar != nil:
		return fallo(salidaServidor, "Se borró la sesión de esta máquina, pero no se pudo cerrar en "+s.Servidor+": ciérrala en Ajustes, Máquinas. ("+errRevocar.Error()+")")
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
	s, err := p.alm.leer()
	if err != nil {
		return s, err
	}
	p.ocultos.anota(s.Token, s.Refresco)
	vale := func(s sesion) bool {
		return s.Clase != claseDispositivo || (s.Token != gastado && p.e.Ahora().Add(30*time.Second).Before(s.Vence))
	}
	if vale(s) {
		return s, nil
	}
	soltar, err := p.alm.cerrojo()
	if err != nil {
		return s, err
	}
	defer soltar()
	nueva, err := p.alm.leer()
	if err != nil {
		return nueva, err
	}
	p.ocultos.anota(nueva.Token, nueva.Refresco)
	if nueva.Servidor != s.Servidor {
		return nueva, fallo(salidaSesion, "La sesión cambió de servidor mientras tanto: repite la orden.")
	}
	if vale(nueva) {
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
	return nueva, p.alm.guardar(nueva)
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
			if metodo != http.MethodGet {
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
		return r.datos, nil
	}
}
