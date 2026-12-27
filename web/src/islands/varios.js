// Varios archivos en un solo cambio (internal/web/code_varios.templ). Sin Preact. Lo no guardado vive en este navegador, por cuenta y
// proyecto, con el prefijo de conserva.js: así js/envio.js lo borra al cerrar sesión. Todo lo que viene de un archivo se pinta como
// texto (textContent y value), nunca como HTML.

import { tx, txn } from '../js/idioma.js'
import { teclas } from './teclas.js'

const PREFIJO = 'jighub:conserva:'
export const TOPE = 1_500_000 // caracteres de la copia en el navegador
const DIAS = 7

export const claveBorrador = (proyecto, usuario) => `${PREFIJO}varios:${proyecto}:${usuario}`

export function operacion(c) {
  if (c.borrar) return tx('Deleted', 'Se elimina')
  if (!c.orig) return tx('New', 'Nuevo')
  return c.orig === c.ruta ? tx('Edited', 'Editado') : tx(`Moved from ${c.orig}`, `Se mueve desde ${c.orig}`)
}

const vacio = () => ({ motivo: '', notas: '', cambios: [] })

export function leeBorrador(almacen, clave, ahora = Date.now()) {
  try {
    const d = JSON.parse(almacen.getItem(clave) || 'null')
    // una copia estropeada o de otra versión no puede dejar la pantalla sin arrancar: solo entra lo que se sabe pintar
    const vale = (c) => !!c && typeof c.ruta === 'string' && (c.borrar ? typeof c.orig === 'string' : typeof c.texto === 'string')
    const t = (v) => (typeof v === 'string' ? v : '')
    if (d && d.hasta >= ahora && Array.isArray(d.cambios)) return { motivo: t(d.motivo), notas: t(d.notas), cambios: d.cambios.filter(vale) }
    if (d) almacen.removeItem(clave)
  } catch {}
  return vacio()
}

// guardaBorrador devuelve false si no cupo: la copia anterior se queda y quien escribe lo sabe.
export function guardaBorrador(almacen, clave, estado, ahora = Date.now()) {
  try {
    if (!estado.cambios.length && !estado.motivo && !estado.notas) {
      almacen.removeItem(clave)
      return true
    }
    const d = JSON.stringify({ ...estado, hasta: ahora + DIAS * 864e5 })
    if (d.length > TOPE) return false
    almacen.setItem(clave, d)
    return true
  } catch {
    return false
  }
}

const el = (tag, clase, texto) => {
  const n = document.createElement(tag)
  if (clase) n.className = clase
  if (texto !== undefined) n.textContent = texto
  return n
}
const boton = (texto, accion, clase = 'btn') => {
  const b = el('button', clase, texto)
  b.type = 'button'
  b.addEventListener('click', accion)
  return b
}

const montadas = new WeakMap()

export function montar(marca) {
  const raiz = marca.parentElement.querySelector('[data-varios]')
  if (!raiz || montadas.has(marca)) return
  const ac = new AbortController()
  montadas.set(marca, ac)
  const { signal } = ac
  const q = (s) => raiz.querySelector(s)
  const anadir = q('[data-anadir]')
  const lista = q('[data-lista]')
  const editor = q('[data-editor]')
  const destino = q('#va-destino')
  const texto = q('#va-texto')
  const aviso = q('[data-aviso]')
  const choques = q('[data-choques]')
  const vistas = q('[data-cambios]')
  const guardar = q('[data-guardar]')
  const motivo = q('#va-motivo')
  const notas = q('#va-notas')
  const estadoTexto = q('[data-estado]')
  const { proyecto, usuario, punta } = raiz.dataset
  const clave = claveBorrador(proyecto, usuario)
  let estado = leeBorrador(localStorage, clave)
  let actual = null
  let ocupado = false
  let zonaSola = false
  let reemplazar = []
  // Rutas que se confirmó que no llevan claves; vale hasta que cambie algo.
  let claves = []
  let sinCopia = false
  let espera = 0

  const avisa = (t) => {
    aviso.textContent = t
    aviso.hidden = !t
  }

  const guardaYa = () => {
    clearTimeout(espera)
    sinCopia = !guardaBorrador(localStorage, clave, estado)
    if (sinCopia) avisa(tx('The copy couldn’t be saved in this browser (it’s too large or not allowed). Don’t close the tab without saving the change.', 'No se pudo guardar la copia en este navegador (es demasiado grande o no lo permite). No cierres la pestaña sin guardar el cambio.'))
  }
  const guardaLuego = () => {
    clearTimeout(espera)
    espera = setTimeout(guardaYa, 400)
  }
  const caducaVista = () => {
    claves = []
    vistas.replaceChildren()
  }

  const pintaLista = () => {
    lista.replaceChildren(
      ...estado.cambios.map((c) => {
        const li = el('li')
        const elige = boton(c.borrar ? c.orig : c.ruta, () => abre(c), 'va-elige')
        elige.append(' ', el('span', 'va-op', operacion(c)))
        if (c === actual) elige.setAttribute('aria-current', 'true')
        const fuera = boton(tx('Remove', 'Quitar'), () => {
          if (!c.borrar && !confirm(tx(`Remove ${c.ruta} from the change? What you wrote in it is lost.`, `¿Quitar ${c.ruta} del cambio? Se pierde lo que escribiste en él.`))) return
          quita(c)
        })
        fuera.setAttribute('aria-label', tx(`Remove ${c.ruta || c.orig} from the change`, `Quitar ${c.ruta || c.orig} del cambio`))
        li.append(elige, fuera)
        return li
      }),
    )
  }

  const abre = (c) => {
    actual = c && !c.borrar ? c : null
    editor.hidden = !actual
    if (actual) {
      destino.value = actual.ruta
      texto.value = actual.texto
    }
    pintaLista()
  }

  const quita = (c) => {
    estado.cambios = estado.cambios.filter((x) => x !== c)
    if (actual === c) abre(null)
    else pintaLista()
    choques.replaceChildren()
    caducaVista()
    guardaYa()
  }

  const pon = (c) => {
    estado.cambios.push(c)
    caducaVista()
    abre(c)
    guardaYa()
  }

  const anade = async (que, ruta) => {
    ruta = ruta.trim().replace(/^\/+/, '')
    if (!ruta || ocupado) return false
    avisa('')
    const ya = estado.cambios.find((c) => c.ruta === ruta || c.orig === ruta)
    if (ya) {
      if (que !== 'borrar' || ya.borrar) {
        abre(ya)
        return true
      }
      if (!ya.orig) {
        avisa(tx('That file is new: use “Remove”.', 'Ese archivo es nuevo: usa «Quitar».'))
        return false
      }
      if (!confirm(tx(`Delete ${ya.orig}? What you wrote in it is lost.`, `¿Eliminar ${ya.orig}? Se pierde lo que escribiste en él.`))) return false
      estado.cambios = estado.cambios.filter((x) => x !== ya)
      ruta = ya.orig
    }
    if (que === 'crear') {
      pon({ orig: '', ruta, base: Number(punta), hash: '', eol: 'lf', exec: false, texto: '', borrar: false })
      texto.focus()
      return true
    }
    ocupado = true
    estadoTexto.textContent = tx('Opening…', 'Abriendo…')
    try {
      const r = await fetch(`${proyecto}/varios/archivo/${ruta.split('/').map(encodeURIComponent).join('/')}`, { headers: { Accept: 'application/json' }, signal })
      const j = await r.json()
      if (!r.ok) throw new Error(j.error)
      if (que === 'editar' && j.texto === undefined) {
        avisa(`${ruta}: ${j.motivo}`)
        return false
      }
      const c = { orig: j.ruta, ruta: j.ruta, base: j.base, hash: j.hash, eol: j.eol || 'lf', exec: j.exec, texto: que === 'borrar' ? '' : j.texto, borrar: que === 'borrar' }
      if (c.texto.length + JSON.stringify(estado).length > TOPE) {
        avisa(tx('Another file doesn’t fit in the browser copy. Save this change and continue in a new one.', 'No cabe otro archivo en la copia del navegador. Guarda este cambio y sigue en otro.'))
        return false
      }
      pon(c)
      return true
    } catch (e) {
      if (e.name !== 'AbortError') avisa(e.message || tx('Couldn’t open the file.', 'No se pudo abrir el archivo.'))
      return false
    } finally {
      ocupado = false
      estadoTexto.textContent = ''
    }
  }

  const pintaVistas = (j) => {
    const piezas = []
    const zonas = j.zonas?.join(', ')
    if (zonas) piezas.push(el('p', 'nota-zona', tx(`Touches protected zones (${zonas}): it may wait for approval.`, `Toca zonas protegidas (${zonas}): puede quedar esperando una aprobación.`)))
    if (j.zonas_dudosas) piezas.push(el('p', 'nota-zona', j.zonas_dudosas))
    for (const v of j.archivos || []) {
      const caja = el('section', 'caja ed-cambios')
      const cab = el('header', 'caja-cab')
      const nombre = v.desde ? tx(`${v.desde} becomes ${v.ruta}`, `${v.desde} pasa a ${v.ruta}`) : v.ruta
      const cuenta = el('span', 'ed-cuenta')
      cuenta.append(el('span', 'ed-mas', `+${v.mas}`), ' ', el('span', 'ed-menos', `−${v.menos}`))
      cab.append(el('h2', '', `${nombre} (${v.igual ? tx('unchanged', 'sin cambios') : v.op})`), cuenta)
      caja.append(cab)
      if (v.lineas?.length) {
        const diff = el('div', 'ed-diff')
        diff.tabIndex = 0
        diff.setAttribute('role', 'group')
        diff.setAttribute('aria-label', tx(`Changes to ${v.ruta}`, `Cambios de ${v.ruta}`))
        diff.append(...v.lineas.map((l) => el('span', l.c, l.t)))
        caja.append(diff)
      }
      if (v.ocultas) caja.append(el('p', 'ed-vacio', txn(v.ocultas, ['And %s more line that doesn’t fit here.', 'And %s more lines that don’t fit here.'], ['Y %s línea más que no cabe aquí.', 'Y %s líneas más que no caben aquí.'])))
      piezas.push(caja)
    }
    vistas.replaceChildren(...piezas)
  }

  // Lo que no se había tocado toma sin más la versión de ahora; lo demás espera a que la persona decida.
  const pintaChoques = (lista_, enviado) => {
    const piezas = []
    let puestos = false
    for (const x of lista_ || []) {
      const c = estado.cambios.find((y) => y.orig === x.orig)
      if (!c) continue
      const aLaPunta = (nuevo) => {
        Object.assign(c, { base: x.base, hash: x.hash, exec: x.exec, eol: x.eol || c.eol })
        if (nuevo !== undefined) c.texto = nuevo
      }
      if (x.sin_tocar && !c.borrar && c.texto === enviado.get(c.orig) && c.orig === c.ruta) {
        if (x.actual !== undefined) aLaPunta(x.actual)
        else estado.cambios = estado.cambios.filter((y) => y !== c)
        puestos = true
        continue
      }
      const caja = el('section', 'caja ed-conflicto')
      const cab = el('header', 'caja-cab')
      cab.append(el('h2', '', x.ya_no ? tx(`${x.orig} is no longer on the trunk`, `${x.orig} ya no está en el tronco`) : tx(`${x.orig} changed on the trunk`, `${x.orig} cambió en el tronco`)))
      const cuerpo = el('div', 'caja-cuerpo ed-conf-cuerpo')
      cuerpo.append(el('p', '', tx(`You opened it before @${x.base}. Your text is still here.`, `Lo abriste antes de @${x.base}. Tu texto sigue aquí.`)))
      const resuelve = (hacer) => () => {
        hacer()
        abre(estado.cambios.includes(c) ? c : null)
        caja.remove()
        caducaVista()
        guardaYa()
      }
      const acciones = el('div', 'va-acciones')
      if (x.combinado !== undefined) acciones.append(boton(tx('Use the merge of both', 'Usar el combinado de los dos'), resuelve(() => aLaPunta(x.combinado)), 'btn btn-primario'))
      if (x.ya_no && !c.borrar) acciones.append(boton(tx('Create it again with my text', 'Crearlo de nuevo con mi texto'), resuelve(() => Object.assign(c, { orig: '', hash: '', base: x.base }))))
      if (!x.ya_no && c.borrar) acciones.append(boton(tx('Delete anyway', 'Eliminar de todos modos'), resuelve(() => aLaPunta())))
      if (!x.ya_no && !c.borrar && x.hash && !x.hash.startsWith('jig:')) acciones.append(boton(tx('Use my text (replaces the current one)', 'Usar mi texto (sustituye el actual)'), resuelve(() => aLaPunta())))
      acciones.append(boton(tx('Drop my change', 'Quitar mi cambio'), resuelve(() => (estado.cambios = estado.cambios.filter((y) => y !== c)))))
      if (x.actual !== undefined) {
        const d = el('details', 'ed-actual')
        const pre = el('pre', 'ed-actual-texto', x.actual)
        pre.tabIndex = 0
        d.append(el('summary', '', tx('View the current version', 'Ver la versión actual')), pre)
        cuerpo.append(d)
      }
      cuerpo.append(acciones)
      caja.append(cab, cuerpo)
      piezas.push(caja)
    }
    choques.replaceChildren(...piezas)
    if (puestos) {
      abre(estado.cambios.includes(actual) ? actual : null)
      guardaYa()
    }
  }

  const envia = async (accion) => {
    if (ocupado) return
    if (!estado.cambios.length) return avisa(tx('Add at least one file to the change.', 'Añade al menos un archivo al cambio.'))
    ocupado = true
    avisa('')
    const enviado = new Map(estado.cambios.map((c) => [c.orig, c.texto]))
    const salva = accion !== 'revisar'
    estadoTexto.textContent = salva ? tx('Saving…', 'Guardando…') : tx('Comparing with the trunk…', 'Comparando con el tronco…')
    texto.readOnly = destino.readOnly = salva
    try {
      const cuerpo = new URLSearchParams({ accion, motivo: motivo.value, notas: notas.value, cambios: JSON.stringify(estado.cambios) })
      if (zonaSola) cuerpo.set('zona_sola', '1')
      for (const ruta of reemplazar) cuerpo.append('reemplazar', ruta)
      if (claves.length) cuerpo.set('claves', JSON.stringify(claves))
      const r = await fetch(`${proyecto}/varios`, { method: 'POST', headers: { Accept: 'application/json' }, body: cuerpo, redirect: 'error', signal })
      const j = await r.json()
      if (j.href) {
        estado = vacio()
        sinCopia = false
        guardaYa()
        location.assign(j.href)
        return
      }
      zonaSola = !!j.zona_sola || ((!!j.claves || !!j.reemplazar) && zonaSola)
      reemplazar = j.reemplazar || (j.claves ? reemplazar : [])
      if (j.error) avisa(j.error)
      pintaChoques(j.choques, enviado)
      if (j.claves) {
        choques.append(
          boton(tx('These aren’t keys: save anyway', 'No son claves: guardar igual'), () => {
            claves = j.claves
            choques.replaceChildren()
            envia(accion)
          }),
        )
      }
      if (!salva && r.ok) pintaVistas(j)
    } catch (e) {
      if (e.name !== 'AbortError') avisa(tx('The server didn’t answer as expected. What you wrote is still in this browser: press “View changes” before trying again.', 'El servidor no contestó como se esperaba. Lo que escribiste sigue en este navegador: pulsa «Ver cambios» antes de repetir.'))
    } finally {
      ocupado = false
      texto.readOnly = destino.readOnly = false
      estadoTexto.textContent = ''
    }
  }

  anadir.addEventListener(
    'submit',
    async (e) => {
      e.preventDefault()
      const campo = anadir.elements.ruta
      if (await anade(e.submitter?.value || 'editar', campo.value)) campo.value = ''
    },
    { signal },
  )
  guardar.addEventListener(
    'submit',
    (e) => {
      e.preventDefault()
      envia('guardar')
    },
    { signal },
  )
  q('[data-ver]').addEventListener('click', () => envia('revisar'), { signal })
  q('[data-proponer]')?.addEventListener('click', () => guardar.reportValidity() && envia('proponer'), { signal })

  texto.addEventListener(
    'input',
    () => {
      if (!actual) return
      actual.texto = texto.value
      caducaVista()
      guardaLuego()
    },
    { signal },
  )
  destino.addEventListener(
    'input',
    () => {
      if (!actual) return
      actual.ruta = destino.value.trim()
      caducaVista()
      pintaLista()
      guardaLuego()
    },
    { signal },
  )
  motivo.value = estado.motivo
  notas.value = estado.notas
  for (const [campo, nombre] of [[motivo, 'motivo'], [notas, 'notas']])
    campo.addEventListener(
      'input',
      () => {
        estado[nombre] = campo.value
        guardaLuego()
      },
      { signal },
    )

  teclas(texto, () => actual?.ruta || '', signal)
  raiz.addEventListener(
    'keydown',
    (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
        e.preventDefault()
        guardar.requestSubmit()
      }
    },
    { signal },
  )

  window.addEventListener('pagehide', guardaYa, { signal })
  window.addEventListener(
    'beforeunload',
    (e) => {
      if (!sinCopia) return
      e.preventDefault()
      e.returnValue = ''
    },
    { signal },
  )
  // Otra pestaña del mismo proyecto escribió la copia: se toma la suya para no pisarla.
  window.addEventListener(
    'storage',
    (e) => {
      if (e.key !== clave) return
      clearTimeout(espera)
      const ruta = actual?.ruta
      estado = leeBorrador(localStorage, clave)
      motivo.value = estado.motivo
      notas.value = estado.notas
      caducaVista()
      choques.replaceChildren()
      abre(estado.cambios.find((c) => c.ruta === ruta) || null)
    },
    { signal },
  )

  raiz.hidden = false
  const habia = estado.cambios.length
  abre(estado.cambios.find((c) => !c.borrar) || null)
  const pedido = raiz.dataset.abrir
  ;(async () => {
    if (pedido) await anade('editar', pedido)
    if (habia) {
      await envia('revisar') // se avisa antes de guardar si el tronco cambió algo mientras tanto
      estadoTexto.textContent = tx('We restored what you hadn’t saved.', 'Recuperamos lo que no habías guardado.')
    }
  })()
}

export function desmontar(marca) {
  montadas.get(marca)?.abort()
  montadas.delete(marca)
}
