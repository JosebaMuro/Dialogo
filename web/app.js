const $ = (s, root = document) => root.querySelector(s);
const el = (tag, props = {}, ...children) => {
  const n = Object.assign(document.createElement(tag), props);
  n.append(...children.filter((c) => c != null));
  return n;
};
const OTHER = { a: 'b', b: 'a' };
let state, conv = null, pendingNew = false;
const conexion = (id) => state.conexiones.find((c) => c.id === id);

async function api(method, path, body) {
  let res;
  try {
    res = await fetch(`/api/${path}`, {
      method, headers: body ? { 'content-type': 'application/json' } : {}, body: body && JSON.stringify(body),
    });
  } catch { throw new Error('No hay conexión con Diálogo. Comprueba que sigue en marcha.'); }
  const data = await res.json();
  if (!res.ok) throw new Error(data.error);
  return data;
}
const notice = (msg) => {
  for (const n of [$('#aviso'), $('#aviso-modelos')]) { n.textContent = msg || ''; n.hidden = !msg; }
};
const guard = (fn) => async (e) => {
  e?.preventDefault?.();
  try { notice(null); await fn(e); } catch (err) { notice(err.message); }
};

/* Agentes y cuadernos */
for (const side of document.querySelectorAll('.agente')) {
  const id = side.dataset.agente;
  side.append($('#t-agente').content.cloneNode(true));
  $('form', side).onsubmit = guard(async (e) => {
    state.agentes[id] = await api('PUT', `agentes/${id}`, Object.fromEntries(new FormData(e.target)));
    $('details', side).open = false;
    drawAgents();
  });
  const form = $('form', side);
  form.conexion.onchange = guard(() => { form.modelo.value = ''; return listModels(form); });
  $('details', side).ontoggle = guard(() => { if ($('details', side).open) return listModels(form); });
  $('.lista', side).onchange = (e) => { if (e.target.value) form.modelo.value = e.target.value; };
  $('.vaciar', side).onclick = guard(async () => {
    if (confirm(`¿Vaciar el cuaderno de ${state.agentes[id].nombre}? Olvidará todo lo aprendido.`)) await api('DELETE', `agentes/${id}/lecciones`);
  });
}
async function listModels(form) {
  const list = $('.lista', form), id = form.conexion.value;
  const first = (textContent) => list.replaceChildren(el('option', { value: '', textContent }));
  first('Buscando modelos…');
  let ms;
  try { ms = await api('GET', `conexiones/${id}/modelos`); } catch (e) { first('No se pudo cargar la lista'); throw e; }
  if (form.conexion.value !== id) return;
  first(ms.length ? `Elegir entre ${ms.length} modelos` : id === 'local' ? 'Aún no hay modelos: descárgalos en Modelos' : 'Esta conexión no tiene modelos');
  list.append(...ms.map((value) => el('option', { value, textContent: value })));
  if (!form.modelo.value && ms.length) form.modelo.value = ms[0];
}
function drawWho() {
  $('#quien').textContent = ['a', 'b'].map((id) => {
    const g = state.agentes[id];
    return `${g.nombre} usa ${g.modelo} con ${conexion(g.conexion)?.nombre ?? 'una conexión borrada'}.`;
  }).join(' ');
}
function drawAgents() {
  drawWho();
  for (const id of ['a', 'b']) {
    const side = $(`[data-agente=${id}]`), ag = state.agentes[id];
    $('h2', side).textContent = $(`[data-ir=${id}]`).textContent = ag.nombre;
    $('.persona', side).textContent = ag.personalidad;
    $('form', side).conexion.replaceChildren(...state.conexiones.map((c) => el('option', { value: c.id, textContent: c.nombre })));
    for (const k of ['nombre', 'personalidad', 'conexion', 'modelo', 'temperatura']) $('form', side).elements[k].value = ag[k];
    drawNotebook(id);
  }
}
function drawNotebook(id, before = null) {
  const side = $(`[data-agente=${id}]`), list = state.cuadernos[id];
  $('h3', side).textContent = list.length ? `Ha aprendido ${list.length} ${list.length === 1 ? 'cosa' : 'cosas'}` : 'Cuaderno vacío';
  $('.vaciar', side).hidden = !list.length;
  $('.vacio', side).textContent = list.length ? '' : `Aquí apuntará lo que aprenda de ${state.agentes[OTHER[id]].nombre}.`;
  $('ul', side).replaceChildren(...[...list].sort((x, y) => y.actualizada.localeCompare(x.actualizada)).map((l) => {
    const dots = el('span', { className: 'fe', role: 'img', title: `Confianza ${l.confianza} de 5` });
    dots.setAttribute('aria-label', dots.title);
    for (let i = 1; i <= 5; i++) dots.append(el('i', { className: i <= l.confianza ? 'si' : '' }));
    const origin = el('details', {}, el('summary', { textContent: `Se lo dijo ${l.de}` }), el('p', { textContent: `«${l.cita}»` }),
      ...(l.antes ?? []).map((t) => el('p', { textContent: `Antes pensaba: ${t}` })));
    const remove = el('button', { className: 'quitar', textContent: 'Quitar' });
    remove.setAttribute('aria-label', `Quitar: ${l.texto}`);
    remove.onclick = guard(() => api('DELETE', `agentes/${id}/lecciones/${l.id}`));
    const old = before?.get(l.id);
    return el('li', { className: before && old !== l.actualizada ? 'llega' : '' },
      el('p', { textContent: l.texto }), el('footer', {}, dots, origin, remove));
  }));
}

/* Conversación */
const nearEnd = () => { const m = $('#mensajes'); return m.scrollHeight - m.scrollTop - m.clientHeight < 120; };
const toEnd = () => { const m = $('#mensajes'); m.scrollTop = m.scrollHeight; };

// El texto va tal cual; lo que esté entre ``` se muestra como código, también si aún se está escribiendo.
function fill(node, text) {
  node.replaceChildren(...text.split('```').map((part, i) => i % 2
    ? el('pre', { tabIndex: 0, textContent: part.replace(/^[\w+#.-]*\n/, '').trimEnd() })
    : el('span', { textContent: part.trim() })).filter((n) => n.textContent));
  return node;
}
function messageNode(m) {
  if (m.de === 'repaso') {
    m.cambios ??= [];
    const n = el('li', { className: 'repaso' });
    n.style.setProperty('--c', `var(--${OTHER[m.agente]})`);
    n.append(el('span', {
      textContent: m.fallo ? `${m.nombre} no pudo ordenar sus notas esta vez.`
        : m.cambios.length ? `${m.nombre} lo apunta en su cuaderno:` : `${m.nombre} repasa y no encuentra nada nuevo que apuntar.`,
    }));
    if (m.cambios.length) n.append(el('ul', {}, ...m.cambios.map((c) => el('li', {}, c.texto, el('em', { textContent: ` (${c.tipo})` })))));
    return n;
  }
  const n = el('li', { className: 'turno' }, el('b', { textContent: m.de === 'mod' ? 'Tú' : m.nombre }), fill(el('div', { className: 'cuerpo' }), m.texto));
  n.dataset.de = m.de;
  if (m.via) {
    n.append(m.notas?.length
      ? el('details', { className: 'pie' }, el('summary', { textContent: `${m.via}, con ${m.notas.length} ${m.notas.length === 1 ? 'nota' : 'notas'} de su cuaderno` }), el('ul', {}, ...m.notas.map((t) => el('li', { textContent: t }))))
      : el('div', { className: 'pie', textContent: m.via }));
  }
  return n;
}
function drawStatus() {
  const s = conv.estado, live = s === 'en marcha';
  $('#pausar').hidden = !live;
  $('#seguir').hidden = !(s === 'pausada' || s === 'terminada');
  $('#seguir').textContent = s === 'terminada' ? 'Seguir 10 turnos más' : 'Seguir';
  $('#terminar').hidden = s === 'terminada';
  $('#terminar').textContent = s === 'cerrando' ? 'Cerrar sin repasar' : 'Terminar';
  $('#borrar').hidden = !(s === 'pausada' || s === 'terminada');
  const done = conv.mensajes.filter((m) => m.de === 'a' || m.de === 'b').length;
  $('#actividad').textContent = {
    'en marcha': `Turno ${Math.min(done + 1, conv.turnos)} de ${conv.turnos}`, pausando: 'Se pausará al acabar este turno',
    pausada: `En pausa, ${done} de ${conv.turnos} turnos`, cerrando: 'Último repaso antes de cerrar', terminada: `Terminada, ${done} turnos`,
  }[s];
  if (conv.error) notice(`${conv.error} Pulsa Seguir para reintentarlo.`);
}
function drawConversation() {
  $('#crear').hidden = !!conv;
  $('#charla').hidden = !conv;
  $('#nueva').hidden = !conv;
  $('#titulo').textContent = conv ? conv.tema : 'Diálogo';
  if (!conv) return;
  $('#mensajes').replaceChildren(...conv.mensajes.map(messageNode));
  $('#exportar').href = `/api/conversaciones/${conv.id}/texto`;
  drawStatus();
  toEnd();
}
function drawHistory() {
  $('#historial').hidden = !state.conversaciones.length;
  $('#historial').replaceChildren(el('option', { value: '', textContent: 'Guardadas' }),
    ...state.conversaciones.map((c) => el('option', { value: c.id, textContent: c.tema.slice(0, 60) })));
  $('#historial').value = conv?.id ?? '';
}
async function show(id) {
  conv = id ? await api('GET', `conversaciones/${id}`) : null;
  drawConversation();
  drawHistory();
}
async function refresh() {
  state = await api('GET', 'estado');
  drawAgents();
  drawHistory();
}

$('#crear').onsubmit = guard(async (e) => {
  pendingNew = true;
  const button = $('button', e.target);
  button.disabled = true;
  try {
    const { id } = await api('POST', 'conversaciones', Object.fromEntries(new FormData(e.target)));
    state = await api('GET', 'estado');
    await show(id);
    $('#tema').value = '';
  } finally { button.disabled = false; pendingNew = false; }
});
$('#historial').onchange = guard((e) => show(e.target.value));
$('#nueva').onclick = guard(() => show(null));
for (const action of ['pausar', 'seguir', 'terminar']) {
  $(`#${action}`).onclick = guard(() => api('POST', `conversaciones/${conv.id}/${action}`, {}));
}
$('#decir').onsubmit = guard(async (e) => {
  await api('POST', `conversaciones/${conv.id}/decir`, Object.fromEntries(new FormData(e.target)));
  e.target.reset();
});
$('#borrar').onclick = guard(async () => {
  if (!confirm('¿Borrar esta conversación? Lo aprendido se queda en los cuadernos.')) return;
  await api('DELETE', `conversaciones/${conv.id}`);
  state = await api('GET', 'estado');
  await show(null);
});

/* Modelos y conexiones */
const dlg = $('#modelos');
const num = (n) => n.toLocaleString('es', { maximumFractionDigits: n < 10 ? 1 : 0 });
const button = (textContent, fn) => Object.assign(el('button', { type: 'button', textContent }), { onclick: guard(fn) });
const buttons = (...bs) => el('div', { className: 'botones' }, ...bs);
async function assign(ids, conexionId, modelo) {
  for (const id of ids) state.agentes[id] = await api('PUT', `agentes/${id}`, { ...state.agentes[id], conexion: conexionId, modelo });
  drawAgents();
}
function measures(m) {
  const med = state.motor.mediciones[m.nombre];
  if (!med) return el('p', { className: 'suave', textContent: 'Al usarlo por primera vez se medirá qué motor va más rápido.' });
  const t = el('table', {}, el('tr', {}, ...['Motor', 'Lee', 'Escribe', 'Turno típico'].map((textContent) => el('th', { textContent }))));
  med.orden.forEach((o, i) => t.append(el('tr', { className: i || o.error ? '' : 'gana' }, el('td', { textContent: o.nombre }),
    ...(o.error ? [Object.assign(el('td', { textContent: `No funciona: ${o.error}` }), { colSpan: 3 })]
      : [`${num(o.lee)} tok/s`, `${num(o.escribe)} tok/s`, `${num(o.turno)} s`].map((textContent) => el('td', { textContent }))))));
  return t;
}
function drawEngine() {
  const { motor } = state, f = motor.fase;
  $('#fase').hidden = !f.activa;
  $('#fase p').textContent = f.texto;
  if (f.avance >= 0) $('#fase progress').value = f.avance; else $('#fase progress').removeAttribute('value');
  if (f.error) notice(f.error);
  const e = motor.equipo;
  $('#equipo').textContent = !e ? 'Mirando qué hardware hay…'
    : [e.cpu, e.ram && `${num(e.ram / 1024)} GB de memoria`, ...e.gpus.map((g) => g.nombre), e.npu && `NPU: ${e.npu}`].filter(Boolean).join(', ')
      + `. Se probarán: ${motor.variantes.map((v) => v.nombre).join(', ') || 'ninguno, este sistema no tiene motor local'}.` + (e.avisos ?? []).map((a) => ` ${a}`).join('');
  const names = state.agentes;
  $('#instalados').replaceChildren(...(motor.modelos.length ? motor.modelos.map((m) => {
    const big = (motor.variantes ?? []).filter((v) => v.mb > 35).reduce((n, v) => n + v.falta, 0);
    return el('li', {}, el('div', { textContent: `${m.nombre}, ${num(m.gb)} GB` }), measures(m), buttons(
      button(`Usar con ${names.a.nombre}`, () => assign(['a'], 'local', m.nombre)),
      button(`Usar con ${names.b.nombre}`, () => assign(['b'], 'local', m.nombre)),
      button('Usar con los dos', () => assign(['a', 'b'], 'local', m.nombre)),
      button(big ? `Medir todos los motores (descarga ${num(big)} MB)` : 'Medir de nuevo', () => api('POST', 'motor/medir', { modelo: m.nombre, completa: true })),
      big ? button('Medir solo Vulkan y CPU', () => api('POST', 'motor/medir', { modelo: m.nombre, completa: false })) : null,
      m.propio ? button('Borrar', async () => { if (confirm(`¿Borrar ${m.nombre} de este equipo?`)) await api('DELETE', `modelos/${encodeURIComponent(m.nombre)}`); }) : null));
  }) : [el('li', { className: 'suave', textContent: 'Aún no hay ninguno. Descarga uno de la lista.' })]));
  const have = new Set(motor.modelos.map((m) => m.nombre));
  $('#catalogo').replaceChildren(...motor.catalogo.filter((c) => !have.has(c.url.split('/').pop())).map((c) => el('li', {},
    el('div', { textContent: `${c.nombre}, ${num(c.gb)} GB. ${c.nota}.` + (e?.ram && e.ram < c.ram ? ' Irá justo de memoria en este equipo.' : '') }),
    buttons(button('Descargar', () => api('POST', 'modelos', { enlace: c.url }))))));
  $('#donde').textContent = `Las descargas van a ${motor.carpeta}. También puedes copiar ahí tus ficheros .gguf.`;
  $('#rutas').replaceChildren(...motor.rutas.map((x) => el('li', {}, el('div', { textContent: x }), buttons(button('Dejar de usar', () => api('DELETE', `rutas?ruta=${encodeURIComponent(x)}`))))));
}
function connectionForm(c) {
  const f = el('form', {},
    el('label', {}, 'Nombre', el('input', { name: 'nombre', required: true, maxLength: 40, value: c.nombre ?? '' })),
    el('label', {}, 'Dirección', el('input', { name: 'url', required: true, value: c.url ?? '', placeholder: 'https://openrouter.ai/api/v1', autocapitalize: 'off' })),
    el('label', {}, 'Clave', el('input', { name: 'clave', type: 'password', autocomplete: 'off', placeholder: c.tieneClave ? 'Guardada. Escribe otra para cambiarla' : 'Déjala vacía si no hace falta' })));
  const save = el('button', { className: 'principal', textContent: 'Guardar conexión' });
  f.append(buttons(save, button('Cancelar', drawConnections)));
  f.onsubmit = guard(async (e) => {
    state.conexiones = await api('PUT', `conexiones/${c.id ?? 'nueva'}`, Object.fromEntries(new FormData(f)));
    drawConnections(); drawAgents();
  });
  return f;
}
function drawConnections() {
  $('#conexiones').replaceChildren(...state.conexiones.filter((c) => !c.fija).map((c) => {
    const li = el('li', {}), result = el('span', { className: 'suave' });
    li.append(el('div', { textContent: `${c.nombre}, ${c.url}${c.tieneClave ? ', con clave' : ''}` }), buttons(
      button('Cambiar', () => li.replaceChildren(connectionForm(c))),
      button('Probar', async () => {
        result.textContent = 'Probando…';
        try { result.textContent = `Funciona: ${(await api('GET', `conexiones/${c.id}/modelos`)).length} modelos`; } catch (e) { result.textContent = e.message; }
      }),
      button('Borrar', async () => {
        if (!confirm(`¿Borrar la conexión ${c.nombre}?`)) return;
        state.conexiones = await api('DELETE', `conexiones/${c.id}`);
        drawConnections(); drawAgents();
      })), result);
    return li;
  }));
}
$('#abrir-modelos').onclick = () => { notice(conv?.error); drawEngine(); drawConnections(); dlg.showModal(); };
$('.cerrar', dlg).onclick = () => dlg.close();
$('#fase button').onclick = guard(() => api('POST', 'motor/parar', {}));
$('#otra-conexion').onclick = () => $('#conexiones').append(el('li', {}, connectionForm({})));
for (const id of ['por-enlace', 'por-ruta']) {
  $(`#${id}`).onsubmit = guard(async (e) => { await api('POST', 'modelos', Object.fromEntries(new FormData(e.target))); e.target.reset(); });
}
// La aplicación de Android reconoce estas direcciones y abre la pantalla de permisos o se cierra.
$('#carpeta-movil').onclick = () => { location.href = 'dialogo://carpeta'; };
$('#panel').onclick = guard(async () => {
  const b = $('#panel');
  b.disabled = true;
  b.textContent = 'Arrancando…';
  try {
    const p = await api('POST', 'freellm/panel', {});
    location.href = `dialogo://panel?url=${encodeURIComponent(p.url)}&ficha=${encodeURIComponent(p.ficha)}`;
  } finally { b.disabled = false; b.textContent = 'Abrir panel'; }
});
$('#usar-dentro').onclick = guard(() => assign(['a', 'b'], 'incluido', 'auto'));
$('#salir').onclick = guard(async () => {
  if (state.android) { location.href = 'dialogo://salir'; return; }
  await api('POST', 'salir', {});
  es.close();
  document.body.replaceChildren(el('p', { className: 'fin', textContent: 'Diálogo está cerrado. Ya puedes cerrar esta pestaña.' }));
});

const view = (v) => {
  document.body.dataset.vista = v;
  for (const b of document.querySelectorAll('[data-ir]')) b.setAttribute('aria-current', b.dataset.ir === v);
};
for (const b of document.querySelectorAll('[data-ir]')) b.onclick = () => view(b.dataset.ir);
view('charla');

/* En directo */
const mine = (id) => conv && conv.id === id;
const dropDraft = () => $('#borrador')?.remove();
// Al volver de la pantalla de permisos del móvil puede haber modelos nuevos.
document.addEventListener('visibilitychange', async () => {
  if (document.hidden || !state) return;
  try { state.motor = await api('GET', 'motor'); if (dlg.open) drawEngine(); } catch {}
});

let es;
function connect() {
  es = new EventSource('/api/eventos');
  const on = (name, fn) => es.addEventListener(name, (e) => fn(JSON.parse(e.data)));
  let first = true;
  es.onopen = async () => { // tras un corte, se recupera lo que pasó mientras tanto
    if (first) { first = false; return; }
    try { await refresh(); if (conv && !pendingNew) await show(conv.id); notice(conv?.error ?? null); } catch (e) { notice(e.message); }
  };
  es.onerror = () => notice('Se ha perdido la conexión. Reintentando…');
  on('hablando', ({ conversacion, agente, texto }) => {
    if (!mine(conversacion)) return;
    const stick = nearEnd();
    let d = $('#borrador');
    if (!d) {
      d = messageNode({ de: agente, nombre: state.agentes[agente].nombre, texto: '' });
      d.id = 'borrador';
      $('#mensajes').append(d);
    }
    fill($('.cuerpo', d), texto || '…');
    if (stick) toEnd();
  });
  on('mensaje', ({ conversacion, mensaje }) => {
    if (!mine(conversacion) || conv.mensajes.some((m) => m.id === mensaje.id)) return;
    const stick = nearEnd();
    conv.mensajes.push(mensaje);
    if (mensaje.de === 'mod' && $('#borrador')) $('#borrador').before(messageNode(mensaje));
    else { dropDraft(); $('#mensajes').append(messageNode(mensaje)); }
    if (conv.estado === 'en marcha') drawStatus();
    if (stick) toEnd();
  });
  on('repasando', ({ conversacion, agente }) => {
    if (mine(conversacion)) $('#actividad').textContent = `${state.agentes[agente].nombre} repasa lo que ha oído`;
  });
  on('cuaderno', ({ agente, lecciones }) => {
    const before = new Map(state.cuadernos[agente].map((l) => [l.id, l.actualizada]));
    state.cuadernos[agente] = lecciones;
    drawNotebook(agente, before);
  });
  on('motor', (m) => { state.motor = m; if (dlg.open) drawEngine(); });
  on('fase', (f) => {
    state.motor.fase = f;
    if (dlg.open) drawEngine();
    if (conv?.estado === 'en marcha' && f.activa) {
      $('#actividad').textContent = f.avance >= 0 ? `${f.texto}: ${Math.round(f.avance * 100)} %` : f.texto;
    } else if (conv?.estado === 'en marcha') drawStatus();
  });
  on('aviso', ({ texto }) => notice(texto));
  on('estado', ({ id, ...rest }) => {
    if (!mine(id)) return;
    Object.assign(conv, rest);
    if (rest.estado !== 'en marcha' && rest.estado !== 'pausando') dropDraft();
    if (rest.estado === 'en marcha') notice(null);
    drawStatus();
  });
}

guard(async () => {
  await refresh();
  $('#modos').append(...state.modos.map(({ id, nombre }, i) =>
    el('label', {}, el('input', { type: 'radio', name: 'modo', value: id, checked: i === 0 }), el('span', { textContent: nombre }))));
  $('#carpeta-movil').hidden = !state.android;
  $('#dentro').hidden = !state.incluido;
  connect();
  await show(state.activa);
})();
