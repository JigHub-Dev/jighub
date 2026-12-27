// Un enlace que cambia la página pone su dirección, venga del trozo que venga. Se prueba en un navegador de verdad, con el
// htmx de jighub y los mismos contenedores que hay en las plantillas. Sin Chrome ni Chromium a mano (o en CHROME), se salta.
import test from 'node:test'
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import url from 'node:url'
import * as esbuild from 'esbuild'

const raiz = path.resolve(path.dirname(url.fileURLToPath(import.meta.url)), '../..')

function navegador() {
  const cache = [path.join(os.homedir(), 'Library/Caches/ms-playwright'), path.join(os.homedir(), '.cache/ms-playwright')]
  const sueltos = cache.filter((d) => fs.existsSync(d)).flatMap((d) =>
    fs.readdirSync(d).filter((n) => n.startsWith('chromium_headless_shell-')).sort().reverse().flatMap((n) =>
      fs.readdirSync(path.join(d, n)).map((so) => path.join(d, n, so, 'chrome-headless-shell'))))
  return [process.env.CHROME, ...sueltos, '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/usr/bin/chromium', '/usr/bin/google-chrome'].find((p) => p && fs.existsSync(p))
}

const plantillas = (dir) =>
  fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? plantillas(path.join(dir, e.name)) : /(\.templ|(?<!_templ|_test)\.go)$/.test(e.name) ? [path.join(dir, e.name)] : [])

// Los atributos que un contenedor con hx-get podría pasar a lo de dentro, sacados de las plantillas: un trozo nuevo entra solo.
function contenedores() {
  const hereda = /\b(hx-(?:target|swap|select|push-url|replace-url|include|disinherit))(?:="([^"]*)"|": "([^"]*)")/g
  const vistos = new Map()
  for (const f of plantillas(path.join(raiz, 'internal/web'))) {
    const s = fs.readFileSync(f, 'utf8')
    for (const m of s.matchAll(/(?<![\w-])hx-get=|"hx-get":/g)) {
      let trozo
      if (m[0] === 'hx-get=') {
        const desde = s.slice(0, m.index).search(/<[a-zA-Z][^<]*$/)
        if (desde < 0 || /^<(a|button|input|textarea|select)\b/.test(s.slice(desde))) continue
        trozo = s.slice(desde).split(/>[ \t]*\n/)[0]
      } else trozo = s.slice(s.lastIndexOf('\n', m.index), s.indexOf('}', m.index))
      // Vacío y con destino fuera de sí: nunca tiene enlaces dentro.
      if (/><\/\w+$/.test(trozo) && /hx-target="(?!this)/.test(trozo)) continue
      const atributos = [...trozo.matchAll(hereda)].map((a) => `${a[1]}="${a[2] ?? a[3]}"`).sort().join(' ')
      if (atributos && !vistos.has(atributos)) vistos.set(atributos, path.relative(raiz, f))
    }
  }
  return [...vistos].map(([atributos, archivo]) => ({ atributos, archivo }))
}

// Lo que corre en la página. El guion está en <head>, así que sobrevive a los cambios de <body>.
async function escenarios(trozos, menu, cuerpo) {
  const resultados = []
  const espera = (ms) => new Promise((r) => setTimeout(r, ms))
  const hasta = async (cond) => {
    for (let i = 0; i < 80 && !cond(); i++) await espera(25)
  }
  const donde = () => location.pathname + location.search + location.hash
  const pagina = () => document.querySelector('#contenido')?.textContent ?? '(otra cosa)'
  const pon = async (html) => {
    await espera(50)
    history.replaceState(null, '', '/')
    // Un <body> nuevo cada vez: un fallo de la vez anterior pudo dejarlo sin atributos o quitarlo.
    const b = new DOMParser().parseFromString(`<body ${cuerpo}>`, 'text/html').body
    b.innerHTML = html
    for (const n of [...document.documentElement.children]) if (n !== document.head) n.remove()
    document.documentElement.append(b)
    htmx.process(b)
  }
  const pulsa = (sel) => document.querySelector(sel).click()
  const mira = (nombre, url, texto) => {
    const real = `${donde()} «${pagina()}»`
    resultados.push({ nombre, ok: real === `${url} «${texto}»`, detalle: `quedó ${real}; se esperaba ${url} «${texto}»` })
  }
  const llega = async (nombre, url, texto) => {
    await hasta(() => donde() === url && pagina() === texto)
    mira(nombre, url, texto)
  }

  for (const [i, t] of trozos.entries()) {
    await pon(`<main id="contenido">inicio</main><div class="pagina vista-previa sel-lista conm-lista" hx-get="/lista" hx-trigger="jh:nunca" ${t.atributos}><div><a id="e" href="/p/n${i}">enlace</a></div></div>`)
    pulsa('#e')
    await llega(`dentro del trozo de ${t.archivo} (${t.atributos})`, `/p/n${i}`, `n${i}`)
  }

  // El menú de proyectos: al pulsar se cierra, repide la lista y el enlace deja de estar antes de que llegue la página.
  await pon(`<main id="contenido">inicio</main><details class="cab"><summary>proyectos</summary><input id="conm-filtro" name="q">${menu}</div></details>`)
  pulsa('summary')
  // htmx prepara el enlace un momento después de pintarlo: antes, el clic sería una carga normal y se llevaría este guion.
  await hasta(() => document.querySelector('.conm-lista a')?.['htmx-internal-data']?.boosted)
  const enlace = document.querySelector('.conm-lista a')
  enlace.click()
  await llega('el menú de proyectos, que repide su lista al cerrarse', '/p/otro?ms=400', 'otro')
  resultados.push({ nombre: 'la prueba del menú quita el enlace antes de llegar la página', ok: !enlace.isConnected, detalle: 'el enlace seguía' })

  const dos = '<main id="contenido">inicio</main><a id="lento" href="/p/lento?ms=500">a</a><a id="rapido" href="/p/rapido?ms=50">b</a>'
  for (const [primero, segundo] of [['lento', 'rapido'], ['rapido', 'lento']]) {
    await pon(dos)
    pulsa('#' + primero)
    await espera(10)
    pulsa('#' + segundo)
    await espera(900)
    mira(`dos clics seguidos, ${primero} y luego ${segundo}: gana el último`, `/p/${segundo}?ms=${segundo === 'lento' ? 500 : 50}`, segundo)
  }

  await pon('<main id="contenido">inicio</main><a id="e" href="/falla">falla</a>')
  pulsa('#e')
  await espera(400)
  mira('una navegación que falla deja la dirección', '/', 'inicio')

  await pon('<main id="contenido">inicio</main><a id="e" href="/redirige">redirige</a>')
  pulsa('#e')
  await llega('una redirección deja la dirección final', '/p/final', 'final')

  await pon('<main id="contenido">inicio</main><a id="e" href="/p/ancla#L3">ancla</a>')
  pulsa('#e')
  await llega('el ancla del enlace se conserva', '/p/ancla#L3', 'ancla')

  await pon('<main id="contenido">inicio</main><div hx-get="/lista" hx-trigger="jh:nunca" hx-target="this" hx-push-url="false"><div><a id="e" href="/p/no" hx-get="/panel" hx-target="closest div" hx-swap="innerHTML">ver más</a></div></div>')
  pulsa('#e')
  await hasta(() => document.querySelector('#panel'))
  mira('lo que solo repinta un panel no cambia la dirección', '/', 'inicio')

  await pon('<main id="contenido">inicio</main><div hx-get="/lista" hx-trigger="jh:nunca" hx-target="this"><a id="e" href="/p/no">enlace</a></div>')
  let cortado = true
  addEventListener('click', (e) => ((cortado = e.defaultPrevented), e.preventDefault()), { once: true })
  document.querySelector('#e').dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, metaKey: true, ctrlKey: true }))
  resultados.push({ nombre: 'con ⌘ o Ctrl el clic es del navegador', ok: !cortado, detalle: 'htmx se quedó el clic' })

  await fetch('/fin', { method: 'POST', body: JSON.stringify(resultados) })
}

const CHROME = navegador()

test('un enlace que cambia la página pone su dirección', { skip: !CHROME && 'no hay Chrome ni Chromium', timeout: 90000 }, async (t) => {
  const trozos = contenedores()
  assert.ok(trozos.length >= 5, 'no se encontraron los contenedores de las plantillas')
  const cuerpo = fs.readFileSync(path.join(raiz, 'internal/web/ui/shell.templ'), 'utf8').match(/^\s*<body (hx-boost[^>]*)>/m)[1]
  const menu = fs.readFileSync(path.join(raiz, 'internal/web/ui/nav.templ'), 'utf8').match(/<div class="conm-lista"[^>]*>/)[0]
  const { outputFiles } = await esbuild.build({
    stdin: { contents: "import '../src/js/htmx.js'; import '../src/js/morph.js'", resolveDir: path.join(raiz, 'web/test') },
    bundle: true, write: false, format: 'iife', logLevel: 'silent',
  })
  const portada = `<!doctype html><meta charset="utf-8"><head><title>t</title><script src="/app.js"></script><script>
document.addEventListener('click', (e) => e.target.closest('.cab a[href]') && (e.target.closest('details').open = false))
const roto = (e) => fetch('/fin', { method: 'POST', body: JSON.stringify([{ nombre: 'el guion de la prueba', ok: false, detalle: String(e) }]) })
addEventListener('load', () => setTimeout(() => (${escenarios})(${JSON.stringify(trozos)}, ${JSON.stringify(menu)}, ${JSON.stringify(cuerpo)}).catch(roto)))
</script></head><body ${cuerpo}></body>`

  let termina
  const fin = new Promise((r) => (termina = r))
  const srv = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://x')
    const manda = (status, html, tipo = 'text/html; charset=utf-8') => {
      res.writeHead(status, { 'Content-Type': tipo })
      res.end(html)
    }
    if (u.pathname === '/') return manda(200, portada)
    if (u.pathname === '/app.js') return manda(200, outputFiles[0].text, 'text/javascript')
    if (u.pathname === '/lista' || u.pathname === '/proyectos/conmutador') return manda(200, '<ul><li><a href="/p/otro?ms=400">otro</a></li></ul>')
    if (u.pathname === '/panel') return manda(200, '<p id="panel">panel</p>')
    if (u.pathname === '/redirige') return res.writeHead(302, { Location: '/p/final' }).end()
    if (u.pathname.startsWith('/p/')) {
      const n = u.pathname.slice(3)
      return setTimeout(() => manda(200, `<!doctype html><head><title>${n}</title></head><body><main id="contenido">${n}</main></body>`), Number(u.searchParams.get('ms')) || 0)
    }
    if (u.pathname === '/fin') {
      let b = ''
      req.on('data', (d) => (b += d))
      return req.on('end', () => (res.end(), termina(JSON.parse(b))))
    }
    manda(500, '<p>fallo</p>')
  })
  await new Promise((r) => srv.listen(0, '127.0.0.1', r))
  const perfil = fs.mkdtempSync(path.join(os.tmpdir(), 'jh-enlaces-'))
  const proceso = spawn(CHROME, ['--headless=new', '--no-first-run', '--disable-gpu', '--remote-debugging-port=0', `--user-data-dir=${perfil}`, `http://127.0.0.1:${srv.address().port}/`], { stdio: 'ignore' })
  const cerrado = new Promise((r) => proceso.on('exit', r))
  t.after(async () => {
    proceso.kill()
    await cerrado
    srv.closeAllConnections()
    srv.close()
    fs.rmSync(perfil, { recursive: true, force: true, maxRetries: 3 })
  })
  const resultados = await fin
  const mal = resultados.filter((r) => !r.ok).map((r) => `${r.nombre}: ${r.detalle}`)
  assert.deepEqual(mal, [], `${mal.length} de ${resultados.length} fallan`)
  t.diagnostic(`${resultados.length} comprobaciones, ${trozos.length} formas de contenedor`)
})
