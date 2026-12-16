#!/usr/bin/env python3
"""Reduce el CPython para WASI a lo que usa Diálogo: preparar.py original.zip destino.zip

Quita del intérprete los datos de depuración y de la biblioteca lo que no puede funcionar aislado
(ventanas, red de servidor, procesos) o no sirve para los agentes."""
import sys
import zipfile

FUERA = ("pydoc_data/", "_pyrepl/", "idlelib/", "tkinter/", "turtledemo/", "test/", "ensurepip/", "venv/", "curses/", "dbm/",
         "xmlrpc/", "wsgiref/", "site-packages/", "turtle.py", "webbrowser.py", "multiprocessing/", "lib2to3/", "sysconfig/__main__")


# asyncio se despierta a sí mismo con un par de sockets, que aquí no existen. Sin hilos ni red no le hacen falta.
ASYNCIO = """

# Añadido por Diálogo: en este Python no hay sockets.
BaseSelectorEventLoop._make_self_pipe = lambda self: None
BaseSelectorEventLoop._close_self_pipe = lambda self: None
BaseSelectorEventLoop._write_to_self = lambda self: None
"""


def leb(b, i):
    n = d = 0
    while True:
        n |= (b[i] & 127) << d
        d += 7
        i += 1
        if b[i - 1] < 128:
            return n, i


def aligerar(b):
    out, i = bytearray(b[:8]), 8
    while i < len(b):
        tam, j = leb(b, i + 1)
        if b[i]:  # las secciones 0 son anotaciones: nombres y depuración
            out += b[i:j + tam]
        i = j + tam
    return bytes(out)


with zipfile.ZipFile(sys.argv[1]) as z, zipfile.ZipFile(sys.argv[2], "w", zipfile.ZIP_DEFLATED, compresslevel=9) as s:
    for n in sorted(z.namelist()):
        corto = n.removeprefix("lib/python3.13/")
        if n.endswith("/") or corto.startswith(FUERA) or "__pycache__" in n:
            continue
        b = z.read(n)
        if n == "python.wasm":
            b = aligerar(b)
        if corto == "asyncio/selector_events.py":
            b += ASYNCIO.encode()
        i = zipfile.ZipInfo(n, (2026, 1, 1, 0, 0, 0))
        i.compress_type = zipfile.ZIP_DEFLATED
        s.writestr(i, b)
