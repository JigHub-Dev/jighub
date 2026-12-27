// Passkeys (WebAuthn) para jighub: registro del dueño y entrada. Sin dependencias.
// Los formularios llevan data-passkey="registro", "entrada" o "confirmar"; el resultado se pinta en [data-passkey-estado].
// Delegado en document: sigue funcionando cuando htmx cambia el contenido de la página.
import { tx } from './idioma.js'

  const b64uToBuf = (s) => {
    const p = s.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (s.length % 4)) % 4);
    const bin = atob(p);
    return Uint8Array.from(bin, (c) => c.charCodeAt(0)).buffer;
  };
  const bufToB64u = (buf) => {
    let s = "";
    new Uint8Array(buf).forEach((b) => (s += String.fromCharCode(b)));
    return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  };

  const prepareCreate = (o) => {
    if (window.PublicKeyCredential && PublicKeyCredential.parseCreationOptionsFromJSON) {
      return PublicKeyCredential.parseCreationOptionsFromJSON(o);
    }
    o.challenge = b64uToBuf(o.challenge);
    o.user.id = b64uToBuf(o.user.id);
    (o.excludeCredentials || []).forEach((c) => (c.id = b64uToBuf(c.id)));
    return o;
  };
  const prepareGet = (o) => {
    if (window.PublicKeyCredential && PublicKeyCredential.parseRequestOptionsFromJSON) {
      return PublicKeyCredential.parseRequestOptionsFromJSON(o);
    }
    o.challenge = b64uToBuf(o.challenge);
    (o.allowCredentials || []).forEach((c) => (c.id = b64uToBuf(c.id)));
    return o;
  };
  const toJSON = (cred) => {
    if (cred.toJSON) return cred.toJSON();
    const r = cred.response;
    const out = { id: cred.id, rawId: bufToB64u(cred.rawId), type: cred.type, response: {}, clientExtensionResults: cred.getClientExtensionResults() };
    for (const k of ["clientDataJSON", "attestationObject", "authenticatorData", "signature", "userHandle"]) {
      if (r[k]) out.response[k] = bufToB64u(r[k]);
    }
    return out;
  };

  async function post(url, body) {
    let res;
    try {
      res = await fetch(url, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    } catch {
      throw new Error(tx("No response from the server. Check your connection and try again.", "No hubo respuesta del servidor. Revisa tu conexión y reintenta."));
    }
    const data = await res.json().catch(() => ({}));
    if (res.status === 403 && data.redirect) location.assign(data.redirect); // hace falta «confirma que eres tú»
    if (!res.ok) throw new Error(data.error || tx(`The server responded ${res.status}.`, `El servidor respondió ${res.status}.`));
    return data;
  }

  function explain(err) {
    if (err && err.name === "NotAllowedError") return tx("Verification was canceled or timed out. Try again.", "Se canceló o venció la verificación. Vuelve a intentarlo.");
    if (err && err.name === "InvalidStateError") return tx("That passkey is already registered.", "Esa passkey ya está registrada.");
    if (err && err.name === "SecurityError") return tx("The browser doesn’t allow passkeys at this address: open jighub at the address set in JIGHUB_BASE_URL.", "El navegador no permite passkeys en esta dirección: abre jighub con la dirección configurada en JIGHUB_BASE_URL.");
    // Lo que no es un Error nuestro lo escribe el navegador: en inglés y en sus términos.
    if (err && err.name && err.name !== "Error") return tx("The browser couldn’t complete the passkey. Try again, or use another browser or device.", "El navegador no pudo completar la passkey. Vuelve a intentarlo o usa otro navegador o dispositivo.");
    const m = err && err.message ? err.message : tx("The passkey couldn’t be completed.", "No se pudo completar la passkey.");
    return m.charAt(0).toUpperCase() + m.slice(1) + (/[.!?…]$/.test(m) ? "" : ".");
  }

  // data-passkey="registro" (dueño), "invitado" (alta con invitación) o "agregar" (otra passkey para la cuenta actual).
  // data-inicio y data-fin cambian las rutas; sin ellas son las del registro del dueño.
  async function registro(form) {
    const el = form.elements;
    const val = (n) => (el[n] ? el[n].value : "");
    const opts = await post(form.dataset.inicio || "/registro/inicio", { handle: val("handle"), display_name: val("display_name"), codigo: val("codigo") });
    const cred = await navigator.credentials.create({ publicKey: prepareCreate(opts.publicKey) });
    let fin = form.dataset.fin || "/registro/fin";
    if (val("nombre")) fin += "?nombre=" + encodeURIComponent(val("nombre"));
    return post(fin, toJSON(cred));
  }
  async function entrada() {
    const opts = await post("/entrar/inicio", {});
    const cred = await navigator.credentials.get({ publicKey: prepareGet(opts.publicKey) });
    return post("/entrar/fin", toJSON(cred));
  }

  // data-passkey="confirmar": una de las passkeys de la cuenta, antes de un cambio sensible.
  async function confirmar(form) {
    const opts = await post(form.dataset.inicio, {});
    const cred = await navigator.credentials.get({ publicKey: prepareGet(opts.publicKey) });
    return post(form.dataset.fin, toJSON(cred));
  }

  // Alta: el usuario se comprueba mientras se escribe (data-comprobar lleva la ruta). Al salir del campo se deja corregido.
  let espera;
  async function comprueba(campo, corrige) {
    const v = campo.value;
    const caja = campo.form.querySelector("[data-nombre-estado]");
    const usar = campo.form.querySelector("[data-usar]");
    let r = {};
    if (v.trim()) r = await post(campo.dataset.comprobar, { handle: v }).catch(() => ({}));
    if (campo.value !== v) return;
    caja.textContent = r.texto || "";
    caja.dataset.error = String(r.libre === false);
    usar.hidden = !r.sugerencia;
    usar.value = r.sugerencia || "";
    usar.textContent = r.sugerencia ? tx(`Use “${r.sugerencia}”`, `Usar «${r.sugerencia}»`) : "";
    if (corrige && r.libre) campo.value = r.nombre;
  }
  const comprobable = (ev) => ev.target.dataset && ev.target.dataset.comprobar;
  document.addEventListener("input", (ev) => {
    if (!comprobable(ev)) return;
    clearTimeout(espera);
    espera = setTimeout(() => comprueba(ev.target), 400);
  });
  document.addEventListener("change", (ev) => {
    if (!comprobable(ev)) return;
    clearTimeout(espera);
    comprueba(ev.target, true);
  });
  document.addEventListener("click", (ev) => {
    const usar = ev.target.closest && ev.target.closest("[data-usar]");
    if (!usar) return;
    const campo = usar.form.querySelector("[data-comprobar]");
    campo.value = usar.value;
    comprueba(campo);
    campo.focus();
  });

  document.addEventListener("submit", async (ev) => {
    const form = ev.target.closest && ev.target.closest("form[data-passkey]");
    if (!form) return;
    ev.preventDefault();
    const estado = form.querySelector("[data-passkey-estado]");
    const boton = form.querySelector("button[type=submit]");
    const say = (msg, error) => {
      if (!estado) return;
      estado.textContent = msg;
      estado.dataset.error = error ? "true" : "false";
    };
    if (!window.PublicKeyCredential) {
      say(tx("This browser doesn’t support passkeys. Use a recent one (Safari, Chrome, Firefox or Edge).", "Este navegador no admite passkeys. Usa uno reciente (Safari, Chrome, Firefox o Edge)."), true);
      return;
    }
    if (boton) boton.disabled = true;
    say(tx("Waiting for your passkey…", "Esperando tu passkey…"), false);
    try {
      const kind = form.dataset.passkey;
      const out = await (kind === "entrada" ? entrada() : kind === "confirmar" ? confirmar(form) : registro(form));
      if (kind === "confirmar") {
        // Si había un envío pendiente, lo manda la persona con «Continuar»: nada se reenvía solo.
        const seguir = document.querySelector("form[data-confirmar-seguir]");
        if (seguir) {
          seguir.hidden = false;
          form.closest("section").hidden = true;
          seguir.querySelector("button[type=submit]").focus();
          return;
        }
      }
      say(kind === "agregar" ? tx("Done. Passkey added.", "Listo. Passkey añadida.") : kind === "confirmar" ? tx("Confirmed.", "Confirmado.") : tx("Done. Signing in…", "Listo. Entrando…"), false);
      location.assign(out.redirect || "/proyectos");
    } catch (err) {
      say(explain(err), true);
      if (boton) boton.disabled = false;
      (form.querySelector("input:not([type=hidden])") || boton)?.focus();
    }
  });
