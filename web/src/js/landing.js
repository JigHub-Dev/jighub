// Los cambios llegan una sola vez, y solo si la pestaña está a la vista: en segundo plano se ve el estado final.
const portada = document.querySelector('[data-portada]');
const empezar = () => {
  if (document.visibilityState !== 'visible') return;
  document.removeEventListener('visibilitychange', empezar);
  portada.classList.add('llega');
  // Pase lo que pase con la animación (pestaña lenta o congelada), a los 2 s queda el estado final.
  setTimeout(() => portada.classList.remove('llega'), 2000);
};
if (portada) {
  document.addEventListener('visibilitychange', empezar);
  empezar();
}
