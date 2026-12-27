// El idioma de la página, para los textos del JS y de las islas. El servidor lo pone en <html lang>, y cambiarlo recarga la
// página entera. Los dos textos van juntos donde se usan: tx('Copy', 'Copiar'). La prueba de internal/textos falla si a un
// tx o txn le falta uno.
export const lengua = () => (globalThis.document?.documentElement.lang === 'es' ? 'es' : 'en')

export const tx = (en, es) => (lengua() === 'es' ? es : en)

// cifra escribe un entero como el servidor: «1,234» o, en español, «12.000».
export const cifra = (n) => n.toLocaleString(lengua())

// txn elige la forma de uno o de varios y pone la cifra donde haya «%s».
// Por debajo de mil no hay separador que poner, y toLocaleString cuesta decenas de milisegundos la primera vez en un móvil.
export const txn = (n, en, es) => tx(en, es)[n === 1 ? 0 : 1].replace('%s', n < 1000 ? n : cifra(n))
