"""Firma y verificación de las entregas de webhooks de jighub.

Es la misma cuenta que hacen el servidor y el SDK de Go: ``Jighub-Signature: t=<segundos>,v1=<hex>`` con
``v1 = HMAC-SHA256(secreto, "<t>.<cuerpo>")``. La marca de tiempo va dentro de lo firmado: quien recibe rechaza las entregas
viejas (repetición).
"""

from __future__ import annotations

import hashlib
import hmac
import re
import time
from typing import Any, Mapping, Optional, Union

# Cabeceras de cada entrega.
HEADER_EVENT = "Jighub-Event"
HEADER_DELIVERY = "Jighub-Delivery"
HEADER_EVENT_ID = "Jighub-Event-Id"
HEADER_SIGNATURE = "Jighub-Signature"

# Lo más viejo que se acepta por costumbre, en segundos.
DEFAULT_TOLERANCE = 300.0

_MAX_BODY_BYTES = 1 << 20
_INTEGER = re.compile(r"[+-]?[0-9]+")


class WebhookError(Exception):
    """Una entrega que no se debe aceptar. ``reason``: ``malformed``, ``timestamp``, ``mismatch`` o ``too_large``."""

    _MESSAGES = {
        "malformed": "firma mal formada",
        "timestamp": "la marca de tiempo está fuera de la tolerancia",
        "mismatch": "la firma no coincide",
        "too_large": "el cuerpo es demasiado grande",
    }

    def __init__(self, reason: str) -> None:
        super().__init__("jighub: " + self._MESSAGES[reason])
        self.reason = reason


def sign(secret: str, at: float, body: Union[bytes, str]) -> str:
    """Firma un cuerpo con la hora ``at`` (segundos desde 1970). Sirve para probar tu receptor."""
    t = str(int(at // 1))
    return f"t={t},v1={_digest(secret, t, body)}"


def verify(
    secret: str,
    header: Optional[str],
    body: Union[bytes, str],
    *,
    now: Optional[float] = None,
    tolerance: float = DEFAULT_TOLERANCE,
) -> None:
    """Comprueba la cabecera ``Jighub-Signature`` de una entrega y lanza ``WebhookError`` si no vale.

    ``body`` es el cuerpo tal cual llegó (sin volver a codificarlo). ``tolerance`` es lo más viejo (o adelantado) que se
    acepta, en segundos; 0 no comprueba la hora. ``now`` es la hora contra la que comparar (para las pruebas). Una cabecera
    con varias firmas v1 (durante una rotación de secreto) vale si alguna coincide.
    """
    ts = ""
    signatures = []
    for part in (header or "").split(","):
        key, found, value = part.strip().partition("=")
        if not found:
            continue
        if key == "t":
            ts = value
        elif key == "v1":
            signatures.append(value)
    # Un entero de 64 bits, como lo lee el servidor; se firma su forma normal.
    if not _INTEGER.fullmatch(ts) or len(ts) > 40 or not signatures:
        raise WebhookError("malformed")
    seconds = int(ts)
    if not -(1 << 63) <= seconds < (1 << 63):
        raise WebhookError("malformed")

    # Las dos negaciones hacen que una tolerancia o una hora que no son números rechacen en vez de dejar pasar.
    if not tolerance <= 0:
        age = (time.time() if now is None else now) - seconds
        if not abs(age) <= tolerance:
            raise WebhookError("timestamp")
    want = _digest(secret, str(seconds), body).encode()
    matched = False
    for signature in signatures:
        matched = hmac.compare_digest(signature.encode("utf-8", "surrogateescape"), want) or matched
    if not matched:
        raise WebhookError("mismatch")


def verify_request(
    secret: str,
    headers: Mapping[str, str],
    stream: Any,
    *,
    now: Optional[float] = None,
    tolerance: float = DEFAULT_TOLERANCE,
) -> bytes:
    """Lee el cuerpo de una petición entrante (hasta 1 MiB), comprueba su firma y lo devuelve.

    Pensado para ``http.server``: ``verify_request(secreto, self.headers, self.rfile)``. Lee lo que diga ``Content-Length``.
    """
    declared = (headers.get("Content-Length") or "").strip()
    if not (declared.isascii() and declared.isdigit()):
        raise WebhookError("malformed")
    length = int(declared)
    if length > _MAX_BODY_BYTES:
        raise WebhookError("too_large")
    body = stream.read(length)
    verify(secret, headers.get(HEADER_SIGNATURE), body, now=now, tolerance=tolerance)
    return body


def _digest(secret: str, t: str, body: Union[bytes, str]) -> str:
    # Con un secreto vacío (una variable sin poner) cualquiera podría firmar.
    if not secret:
        raise ValueError("jighub: falta el secreto del webhook")
    content = body.encode() if isinstance(body, str) else body
    mac = hmac.new(secret.encode(), t.encode() + b".", hashlib.sha256)
    mac.update(content)
    return mac.hexdigest()
