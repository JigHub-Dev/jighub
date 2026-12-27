"""Mientras la instalación se actualiza o reinicia contesta 502 o 503, o corta la conexión.

El cliente lo aguanta con esperas cortas y crecientes. Una escritura que el servidor pudo haber aplicado no se repite: solo si
no se llegó a conectar, si la respuesta dice que no se hizo (``error.applied`` = "no") o si es una creación con
Idempotency-Key.
"""

from __future__ import annotations

import json
import socket
import ssl
import time
import urllib.error
from typing import Optional, Tuple

_BUDGET = 30.0  # lo que se espera, en total, a que vuelva
_FIRST_PAUSE = 1.0  # la siguiente dobla, hasta _MAX_PAUSE
_MAX_PAUSE = 8.0

DOWN_TEXT = "el servidor no contesta (puede que se esté actualizando o reiniciando): vuelve a intentarlo en un momento"
UNKNOWN_TEXT = "el servidor no contesta y no se sabe si la escritura se aplicó: compruébalo antes de repetirla"


def _reason(error: BaseException) -> object:
    return error.reason if isinstance(error, urllib.error.URLError) else error


def not_sent(error: BaseException) -> bool:
    """La conexión se negó o el nombre no existe: la petición no salió."""
    return isinstance(_reason(error), (ConnectionRefusedError, socket.gaierror, ssl.SSLCertVerificationError))


def is_certificate(error: BaseException) -> bool:
    return isinstance(_reason(error), ssl.SSLCertVerificationError)


def like_restart(error: BaseException) -> bool:
    """Una conexión negada o cortada, no un nombre que no existe ni un plazo que venció."""
    return not isinstance(_reason(error), (socket.gaierror, socket.timeout, TimeoutError))


def explain(text: str, error: BaseException) -> BaseException:
    """Un URLError que dice en claro qué pasa, con el original en ``__cause__``. Un plazo vencido sale como venía."""
    if isinstance(_reason(error), (socket.timeout, TimeoutError)):
        return error
    said = urllib.error.URLError(f"jighub: {text}: {_reason(error)}")
    said.__cause__ = error
    return said


def outage(content: bytes) -> Tuple[bool, bool]:
    """Lo que dice un 502 o un 503: (consta que no se hizo, repetir no es seguro o no sirve)."""
    try:
        error = json.loads(content.decode("utf-8", "replace"))["error"]
        retry = error.get("retry")
        unsafe = isinstance(retry, dict) and retry.get("safe") is False
        return error.get("applied") == "no", unsafe or error.get("code") in ("disk_full", "installation_full")
    except (ValueError, KeyError, TypeError, AttributeError):
        return False, False  # un proxy


class Outage:
    """Cuánto esperar entre los envíos de una llamada mientras la instalación no contesta."""

    def __init__(self, keyed: bool) -> None:
        self._keyed = keyed
        self._start = time.monotonic()
        self._first: Optional[float] = None
        self._waited = 0.0
        self._pause = _FIRST_PAUSE

    def wait(self, asked: float, max_wait: float) -> Optional[float]:
        """None: ya no se repite."""
        if self._first is None:
            self._first = time.monotonic()
        # Con clave, el tope cuenta desde el primer envío: el servidor guarda la clave de uno a medias un minuto por lo menos.
        since = self._start if self._keyed else self._first
        left = _BUDGET - max(self._waited, time.monotonic() - since)
        if left < 1.0 or asked > left or asked > max_wait or max_wait <= 0:
            return None
        seconds = min(max(self._pause, asked), left, max_wait)
        self._pause = min(2 * self._pause, _MAX_PAUSE)
        self._waited += seconds
        return seconds
