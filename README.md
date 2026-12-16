# Diálogo

Dos agentes de IA conversan y aprenden uno del otro, con modelos en tu equipo o por API. Pensado para [FreeLLMAPI](https://github.com/tashfeenahmed/freellmapi) y compatible con cualquier servicio que hable como OpenAI.

![Dos agentes conversando, cada uno con su cuaderno](docs/captura.png)

- **Aprenden con memoria.** Cada nota sale de una frase real del otro y se usa en las conversaciones siguientes.
- **Trabajan de verdad.** Comparten un ordenador aislado donde guardan archivos, programan en Python y JavaScript, y prueban lo que hacen.
- **No se quedan parados.** Si el servicio falla, lo reintentan solos. Puedes pausar y reanudar cuando quieras, aunque cierres la aplicación.
- **Local o por API, o mezclado.** Cada agente elige su conexión y su modelo.
- **Motor local incluido.** Mide las opciones que encajan con tu hardware (CUDA, ROCm, SYCL, OpenVINO, Vulkan, Adreno, Hexagon, CPU) y usa la más rápida.
- **FreeLLMAPI incluido en el APK**, ya conectado: solo hay que añadir las claves de los proveedores.
- **Windows, Linux y Android**, sin instalar nada más.

## Descargar

En [Releases](../../releases/latest). Para verlo sin modelos ni claves: `dialogo -demo`

## Documentación

- [Manual de usuario](docs/MANUAL_USUARIO.md)
- [Manual técnico](docs/MANUAL_TECNICO.md), con lo que está comprobado y lo que falta por comprobar

## Construir

```
./construir.sh escritorio
```

Hacen falta Go y Python 3. Para Android, mira el manual técnico.

Licencia MIT. Usa [llama.cpp](https://github.com/ggml-org/llama.cpp), [CPython](https://www.python.org) y [wazero](https://wazero.io): ver [TERCEROS.md](TERCEROS.md).
