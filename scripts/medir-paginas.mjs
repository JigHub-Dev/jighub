// Mide lo que nota la persona al abrir unas páginas en un móvil medio con red lenta (simulados): cuándo se ve lo
// principal, cuándo responde al primer toque y si algo salta de sitio. Se corre a mano contra una instalación de prueba;
// no forma parte de la construcción ni de las pruebas. Sin dependencias: Node 24 o posterior y un Chrome o Chromium ya
// instalado, al que se le habla por el protocolo DevTools. La red la simula el navegador: no cuenta la negociación de la
// conexión ni reparte el ancho según la prioridad, así que sirve para comparar, no como cifra exacta de un teléfono.
//
//   JIGHUB_SESION_ARCHIVO=<archivo> node scripts/medir-paginas.mjs <dirección> <nombre=/ruta> <nombre=/ruta>…
//
// La primera ruta sirve de «otra página ya visitada» al medir las demás con la caché caliente (y la segunda, para ella).
// La sesión es el valor de la cookie jighub_sesion, en ese archivo o en JIGHUB_SESION; no se imprime.
// Opcionales: CHROME (ejecutable), CHROME_OPCIONES (opciones extra, separadas por espacios), REPETICIONES (5),
// DETALLE=1 (además, la cascada de cada primera visita).
import { spawn } from 'node:child_process';
import { existsSync, readdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import { join } from 'node:path';

const movil = { width: 390, height: 844, deviceScaleFactor: 3, mobile: true };
const agente = 'Mozilla/5.0 (Linux; Android 14; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Mobile Safari/537.36';
const cpu = 4;
const red = { offline: false, latency: 150, downloadThroughput: 1.6e6 / 8, uploadThroughput: 750e3 / 8 };
const sinLimite = { offline: false, latency: 0, downloadThroughput: -1, uploadThroughput: -1 };

const [base, ...pares] = process.argv.slice(2);
const paginas = pares.map((p) => (p.startsWith('/') ? [p, p] : [p.slice(0, p.indexOf('=')), p.slice(p.indexOf('=') + 1)]));
const sesion = (process.env.JIGHUB_SESION_ARCHIVO ? readFileSync(process.env.JIGHUB_SESION_ARCHIVO, 'utf8') : process.env.JIGHUB_SESION ?? '').trim();
if (!base || paginas.length < 2 || !sesion) {
  console.error('uso: JIGHUB_SESION_ARCHIVO=<archivo> node scripts/medir-paginas.mjs <dirección> <nombre=/ruta> <nombre=/ruta>…');
  process.exit(2);
}
const repeticiones = Number(process.env.REPETICIONES || 5);
const url = (ruta) => new URL(ruta, base).href;
const pausa = (ms) => new Promise((ok) => setTimeout(ok, ms));

// Lo que corre dentro de la página desde antes del primer byte: apunta pintados, saltos, tareas largas y el primer toque.
function observar() {
  const m = (window.__medida = { fcp: 0, lcp: 0, lcpEl: '', saltos: [], tareas: [], toque: null });
  const nombre = (n) => {
    if (n && n.nodeType !== 1) n = n.parentElement;
    if (!n) return '(quitado)';
    const clases = [...n.classList].slice(0, 2).join('.');
    return n.tagName.toLowerCase() + (n.id ? '#' + n.id : clases ? '.' + clases : '');
  };
  const mirar = (type, fn) => new PerformanceObserver((l) => l.getEntries().forEach(fn)).observe({ type, buffered: true });
  // Un punto de la pantalla donde tocar no abre ni envía nada.
  const libre = () => {
    const activos = 'a,button,input,label,summary,select,textarea,[role=button],[role=tab],[tabindex],[onclick]';
    for (let y = 130; y < 800; y += 40)
      for (const x of [195, 8, 382]) {
        const e = document.elementFromPoint(x, y);
        if (e && !e.closest(activos)) return { x, y };
      }
    return { x: 4, y: 400 };
  };
  // El toque se mide, pero no hace nada: así la página que se está midiendo no cambia.
  addEventListener('click', (e) => (e.preventDefault(), e.stopImmediatePropagation()), true);
  mirar('paint', (e) => e.name === 'first-contentful-paint' && (m.fcp = e.startTime));
  mirar('largest-contentful-paint', (e) => {
    m.lcp = e.startTime;
    m.lcpEl = nombre(e.element) + (e.url ? ' ' + e.url.split('/').pop() : '');
    if (!m.avisado && window.__pintado) {
      m.avisado = true;
      window.__pintado(JSON.stringify(libre()));
    }
  });
  mirar('layout-shift', (e) => m.saltos.push({ t: e.startTime, v: e.value, els: e.sources.map((s) => nombre(s.node)) }));
  mirar('longtask', (e) => m.tareas.push(e.duration));
  mirar('first-input', (e) => (m.toque = { ms: e.duration, en: e.startTime }));
}

// Nunca el navegador de quien usa la máquina: el Chrome sin interfaz de Playwright, Chromium o el que diga CHROME.
function ejecutable() {
  const cache = join(homedir(), process.platform === 'darwin' ? 'Library/Caches/ms-playwright' : '.cache/ms-playwright');
  const deCache = (existsSync(cache) ? readdirSync(cache) : [])
    .filter((d) => d.startsWith('chromium_headless_shell-'))
    .sort((a, b) => b.split('-')[1] - a.split('-')[1])
    .flatMap((d) => readdirSync(join(cache, d)).map((s) => join(cache, d, s, 'chrome-headless-shell')));
  const posibles = [process.env.CHROME, ...deCache, '/usr/bin/chromium', '/usr/bin/chromium-browser'];
  const hallado = posibles.find((p) => p && existsSync(p));
  if (!hallado) throw new Error('no hay Chrome ni Chromium: indica el ejecutable en CHROME');
  return hallado;
}

async function abrirNavegador() {
  const perfil = mkdtempSync(join(tmpdir(), 'medir-paginas-'));
  const opciones = ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${perfil}`, '--no-first-run', '--no-default-browser-check', '--disable-extensions', '--disable-background-networking'];
  const proceso = spawn(ejecutable(), [...opciones, ...(process.env.CHROME_OPCIONES ?? '').split(' ').filter(Boolean), 'about:blank'], { stdio: 'ignore' });
  // Al salir por un fallo o por una señal, el navegador no se queda abierto.
  process.once('exit', () => proceso.kill('SIGKILL'));
  for (const senal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.once(senal, () => process.exit(130));
  const puerto = join(perfil, 'DevToolsActivePort');
  for (let i = 0; i < 200 && !(existsSync(puerto) && readFileSync(puerto, 'utf8').includes('\n')); i++) await pausa(100);
  const [numero, camino] = readFileSync(puerto, 'utf8').split('\n');
  const ws = new WebSocket(`ws://localhost:${numero}${camino}`);
  await new Promise((ok, mal) => ((ws.onopen = ok), (ws.onerror = mal)));
  const esperas = new Map();
  const oyentes = new Map(); // sessionId → función que recibe sus eventos
  let id = 0;
  ws.onmessage = ({ data }) => {
    const msj = JSON.parse(data);
    if (!msj.id) return oyentes.get(msj.sessionId)?.(msj.method, msj.params);
    const [ok, mal] = esperas.get(msj.id);
    esperas.delete(msj.id);
    msj.error ? mal(new Error(msj.error.message)) : ok(msj.result);
  };
  const orden = (method, params = {}, sessionId) =>
    new Promise((ok, mal) => {
      esperas.set(++id, [ok, mal]);
      ws.send(JSON.stringify({ id, method, params, sessionId }));
    });
  const cerrar = async () => {
    const fin = new Promise((ok) => proceso.once('exit', ok));
    await orden('Browser.close').catch(() => proceso.kill());
    await fin;
    rmSync(perfil, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  };
  return { orden, oyentes, cerrar };
}

// Una visita. Con `antes`, la caché ya trae lo que dejó esa otra página; sin él es la primera visita. Con `conToque` se toca
// la pantalla en cuanto se pinta lo principal. El toque va en una visita aparte porque el navegador deja de apuntar el LCP en
// cuanto alguien toca.
async function visitar(nav, ruta, antes, conToque) {
  const { browserContextId } = await nav.orden('Target.createBrowserContext');
  const { targetId } = await nav.orden('Target.createTarget', { url: 'about:blank', browserContextId });
  const { sessionId } = await nav.orden('Target.attachToTarget', { targetId, flatten: true });
  const cdp = (method, params) => nav.orden(method, params, sessionId);
  let peticiones = new Map();
  let cargada = false;
  let actividad = 0;
  let tocar = null;
  nav.oyentes.set(sessionId, (metodo, p) => {
    if (metodo === 'Network.requestWillBeSent' && !p.request.url.startsWith('data:')) peticiones.set(p.requestId, { url: p.request.url, tipo: p.type, abierta: true, bytes: 0, cache: false });
    const pet = peticiones.get(p.requestId);
    if (metodo === 'Network.requestServedFromCache' && pet) pet.cache = true;
    if (metodo === 'Network.responseReceived' && pet && p.response.fromDiskCache) pet.cache = true;
    if (metodo === 'Network.loadingFinished' && pet) Object.assign(pet, { abierta: false, bytes: p.encodedDataLength });
    if (metodo === 'Network.loadingFailed' && pet) pet.abierta = false;
    if (metodo.startsWith('Network.')) actividad = Date.now();
    if (metodo === 'Page.loadEventFired') cargada = true;
    if (metodo === 'Runtime.bindingCalled' && tocar) tocar(JSON.parse(p.payload));
  });
  // Espera la carga y segundo y medio sin red (los flujos de eventos no cuentan: no terminan).
  const ir = async (destino) => {
    peticiones = new Map();
    cargada = false;
    actividad = Date.now();
    const { errorText } = await cdp('Page.navigate', { url: url(destino) });
    if (errorText) throw new Error(`${destino}: ${errorText}`);
    const hasta = Date.now() + 60000;
    const abiertas = () => [...peticiones.values()].filter((p) => p.abierta && p.tipo !== 'EventSource');
    const quieta = () => cargada && Date.now() - actividad > 1500 && !abiertas().length;
    while (!quieta() && Date.now() < hasta) await pausa(100);
    if (cargada && !quieta()) console.error(`${destino}: la red no se calmó en 60 s (${abiertas().map((p) => p.url).join(' ') || 'peticiones sin parar'})`);
    if (!cargada) throw new Error(`${destino}: no terminó de cargar en 60 s`);
  };
  try {
    await cdp('Page.enable');
    await cdp('Network.enable');
    await cdp('Runtime.enable');
    await cdp('Network.setCookie', { name: 'jighub_sesion', value: sesion, url: base, httpOnly: true, sameSite: 'Lax' });
    await cdp('Emulation.setDeviceMetricsOverride', movil);
    await cdp('Emulation.setTouchEmulationEnabled', { enabled: true });
    await cdp('Network.setUserAgentOverride', { userAgent: agente });
    if (antes) {
      await cdp('Network.emulateNetworkConditions', sinLimite);
      await ir(antes);
      await cdp('Page.navigate', { url: 'about:blank' });
    }
    await cdp('Network.emulateNetworkConditions', red);
    await cdp('Emulation.setCPUThrottlingRate', { rate: cpu });
    if (conToque) await cdp('Runtime.addBinding', { name: '__pintado' });
    await cdp('Page.addScriptToEvaluateOnNewDocument', { source: `(${observar})()` });
    let tocada = Promise.resolve();
    tocar = (punto) => {
      tocar = null;
      tocada = cdp('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [punto] }).then(() => cdp('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] }));
    };
    await ir(ruta);
    await tocada;
    await pausa(300);
    const { result } = await cdp('Runtime.evaluate', {
      returnByValue: true,
      expression: `(() => {
        const n = performance.getEntriesByType('navigation')[0];
        const recursos = performance.getEntriesByType('resource').map((r) => ({ nombre: r.name.replace(location.origin, ''),
          desde: r.startTime, hasta: r.responseEnd, kb: r.transferSize / 1024, frena: r.renderBlockingStatus === 'blocking' }));
        return { ...window.__medida, camino: location.pathname, ttfb: n.responseStart, html: n.responseEnd, listo: n.domContentLoadedEventEnd, recursos };
      })()`,
    });
    const m = result.value;
    if (m.camino !== new URL(ruta, base).pathname) throw new Error(`${ruta}: acabó en ${m.camino} (¿sesión caducada?)`);
    const lista = [...peticiones.values()];
    return { ...m, ...saltos(m.saltos), peticiones: lista.length, deCache: lista.filter((p) => p.cache).length, kb: lista.reduce((s, p) => s + p.bytes, 0) / 1024 };
  } finally {
    nav.oyentes.delete(sessionId);
    await nav.orden('Target.disposeBrowserContext', { browserContextId });
  }
}

// CLS: la peor ventana de saltos (menos de 1 s entre ellos, 5 s como mucho) y el elemento que más pesa.
function saltos(lista) {
  let cls = 0;
  let suma = 0;
  let inicio = 0;
  let ultimo = 0;
  const culpables = new Map();
  for (const s of lista) {
    if (s.t - ultimo > 1000 || s.t - inicio > 5000) [suma, inicio] = [0, s.t];
    suma += s.v;
    ultimo = s.t;
    cls = Math.max(cls, suma);
    for (const e of s.els) culpables.set(e, (culpables.get(e) ?? 0) + s.v);
  }
  return { cls, salta: [...culpables].sort((a, b) => b[1] - a[1]).slice(0, 2).map(([e]) => e).join(', ') };
}

// Milisegundos que tarda el servidor en empezar a contestar, sin la red ni la CPU simuladas.
async function servidor(ruta) {
  const t = performance.now();
  const r = await fetch(url(ruta), { headers: { cookie: `jighub_sesion=${sesion}` }, redirect: 'manual' });
  const ms = performance.now() - t;
  await r.arrayBuffer();
  if (r.status !== 200) throw new Error(`${ruta}: el servidor contestó ${r.status} (¿sesión caducada?)`);
  return ms;
}

const mediana = (v) => {
  const o = [...v].sort((a, b) => a - b);
  return (o[Math.floor((o.length - 1) / 2)] + o[Math.ceil((o.length - 1) / 2)]) / 2;
};

const nav = await abrirNavegador();
const filas = [];
const cascadas = [];
try {
  for (const [i, [nombre, ruta]] of paginas.entries()) {
    const otra = paginas[i === 0 ? 1 : 0][1];
    const tiempos = [];
    await servidor(ruta); // la primera respuesta llena las cachés del servidor: no se cuenta
    for (let r = 0; r < repeticiones; r++) tiempos.push(await servidor(ruta));
    for (const caliente of [false, true]) {
      const visitas = [];
      const toques = [];
      for (let r = 0; r < repeticiones; r++) {
        visitas.push(await visitar(nav, ruta, caliente ? otra : null));
        toques.push((await visitar(nav, ruta, caliente ? otra : null, true)).toque);
      }
      const med = (clave) => mediana(visitas.map((v) => v[clave]));
      const tipica = [...visitas].sort((a, b) => a.lcp - b.lcp)[Math.floor(visitas.length / 2)];
      const freno = tipica.recursos.filter((x) => x.frena).sort((a, b) => b.hasta - a.hasta)[0];
      const corto = (n) => n.split('?')[0].split('/').pop();
      const ms = (x) => Math.round(x);
      filas.push({
        página: nombre,
        caché: caliente ? 'caliente' : 'fría',
        servidor: ms(mediana(tiempos)),
        TTFB: ms(med('ttfb')),
        FCP: ms(med('fcp')),
        LCP: ms(med('lcp')),
        'JS listo': ms(med('listo')),
        toque: ms(mediana(toques.map((t) => t?.ms ?? NaN))),
        'tareas largas (n / peor)': `${mediana(visitas.map((v) => v.tareas.length))} / ${ms(mediana(visitas.map((v) => Math.max(0, ...v.tareas))))}`,
        CLS: med('cls').toFixed(3),
        salta: tipica.salta || '-',
        'pet. (caché)': `${med('peticiones')} (${med('deCache')})`,
        KB: med('kb').toFixed(1),
        'frena el pintado': freno ? `${corto(freno.nombre)} a ${ms(freno.hasta)}` : '-',
        'elemento LCP': tipica.lcpEl,
      });
      if (!caliente) cascadas.push([nombre, tipica, toques]);
      process.stderr.write(`${nombre}, caché ${caliente ? 'caliente' : 'fría'}: hecho\n`);
    }
  }
} finally {
  await nav.cerrar();
}

console.log(`Móvil ${movil.width}×${movil.height}, CPU ×${cpu}, ${red.downloadThroughput * 8 / 1e6} Mb/s de bajada, ${red.uploadThroughput * 8 / 1e3} kb/s de subida, ${red.latency} ms de ida y vuelta. Mediana de ${repeticiones}. Tiempos en ms.\n`);
const columnas = Object.keys(filas[0]);
console.log(`| ${columnas.join(' | ')} |\n|${columnas.map(() => '---').join('|')}|`);
for (const f of filas) console.log(`| ${columnas.map((c) => f[c]).join(' | ')} |`);
if (process.env.DETALLE) {
  for (const [nombre, v, toques] of cascadas) {
    const toque = toques.map((t) => (t ? `${Math.round(t.en)}+${Math.round(t.ms)}` : 'sin dato')).join(' ');
    console.log(`\n${nombre}: HTML completo a ${Math.round(v.html)}, FCP ${Math.round(v.fcp)}, LCP ${Math.round(v.lcp)}; toques (momento+respuesta): ${toque}`);
    for (const r of v.recursos) console.log(`  ${String(Math.round(r.desde)).padStart(5)} → ${String(Math.round(r.hasta)).padStart(5)}  ${r.kb.toFixed(1).padStart(6)} KB ${r.frena ? 'frena' : '     '} ${r.nombre.slice(0, 90)}`);
  }
}
