// Drawings use game coordinates [x, z] in metres, including in storage and exports.
function createDrawingTools(map, math, overlays) {
  const names = {
    points: 'Points',
    lines: 'Lines',
    circles: 'Circles',
    polygons: 'Polygons'
  };
  const kinds = Object.keys(names);
  const saved = L.layerGroup().addTo(map);
  const draft = L.layerGroup().addTo(map);
  const handles = L.layerGroup().addTo(map);
  map.createPane('drawings').style.zIndex = '460';
  const buttons = new Map();
  const memory = new Map();
  let config, data, mode, editing, vertices;
  let format = 'JSON';
  const empty = () => ({
    map: config.name,
    points: [],
    lines: [],
    circles: [],
    polygons: []
  });
  const storageKey = () => 'dzmap.drawings.' + config.name;
  const kind = () => mode === 'ruler' ? 'lines' : mode;
  const round = n => Math.round(n * 100) / 100;
  const distance = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]);
  const latlng = ([x, z]) => [z * 256 / config.size - 256, x * 256 / config.size];

  function point(e) {
    const snap = !e.originalEvent?.altKey && overlays.snap(e.latlng);
    return gamePoint(snap || e.latlng);
  }

  function gamePoint(location) {
    const {
      x,
      z
    } = math.leafletToGame(location, config.size);
    return [round(x), round(z)];
  }

  function element(tag, parent, text) {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }

  function action(parent, title, run) {
    const button = element('button', parent, title);
    button.type = 'button';
    button.onclick = run;
    return button;
  }

  const root = element('div');
  root.className = 'drawing-tools';
  const control = L.control({
    position: 'topleft'
  });
  control.onAdd = () => root;
  L.DomEvent.disableClickPropagation(root);
  L.DomEvent.disableScrollPropagation(root);
  control.addTo(map);
  const tools = element('div', root);
  const actions = element('div', root);
  tools.className = actions.className = 'leaflet-bar';
  const panel = element('div', root);
  panel.className = 'drawing-panel';
  panel.hidden = true;

  function tool(parent, title, path, run) {
    const button = action(parent, title, run);
    button.title = title;
    button.setAttribute('aria-label', title);
    button.innerHTML = '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" ' +
      'stroke-linecap="round" stroke-linejoin="round" stroke-width="2" aria-hidden="true"><path d="' + path + '"/></svg>';
    return button;
  }

  for (const [key, title, path] of [
      ['points', 'Points', 'M4 6a2 2 0 1 0 4 0 2 2 0 1 0-4 0M16 9a2 2 0 1 0 4 0 2 2 0 1 0-4 0M8 18a2 2 0 1 0 4 0 2 2 0 1 0-4 0'],
      ['ruler', 'Ruler', 'M2 16 16 2l6 6L8 22zM6 12l3 3m1-7 2 2m2-6 3 3'],
      ['lines', 'Polyline', 'M3 19 9 6l6 12 6-14M2 18h2v2H2zM20 3h2v2h-2z'],
      ['circles', 'Circle', 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 12l6-6M11 12h1v1h-1z'],
      ['polygons', 'Polygon', 'M3 9 12 2l9 7-3 12H6z']
    ]) {
    buttons.set(key, tool(tools, title, path, () => mode === key ? stop() : start(key)));
  }
  const exportButton = tool(actions, 'Export', 'M12 16V3m-5 5 5-5 5 5M3 15v6h18v-6', () => openPanel('Export', exportAll));
  const importButton = tool(actions, 'Import', 'M12 3v13m-5-5 5 5 5-5M3 15v6h18v-6', () => openPanel('Import', importJSON));
  const clear = tool(actions, 'Clear all', 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7', () => {
    if (confirm('Delete all drawings on ' + config.name + '?')) {
      data = empty();
      save();
    }
  });

  function openPanel(title, render) {
    const close = !panel.hidden && panel.dataset.title === title;
    map.closePopup();
    panel.replaceChildren();
    panel.hidden = close;
    if (close) return;
    panel.dataset.title = title;
    const heading = element('header', panel, title);
    action(heading, '×', () => panel.hidden = true).setAttribute('aria-label', 'Close');
    render();
  }

  function parse(text) {
    const value = JSON.parse(text);
    if (value?.map !== config.name) throw Error('Expected map ' + config.name);
    const result = empty();
    const valid = p => Array.isArray(p) && p.length === 2 &&
      p.every(n => Number.isFinite(n) && n >= 0 && n <= config.size);
    for (const key of kinds) {
      const entries = value[key] ?? [];
      if (!Array.isArray(entries)) throw Error('Invalid ' + key);
      for (const entry of entries) {
        if (key === 'circles') {
          if (!valid(entry?.center) || !Number.isFinite(entry.radius) || entry.radius <= 0 ||
            entry.radius > Math.SQRT2 * config.size + 0.01) throw Error('Invalid circle');
          result.circles.push({
            center: entry.center,
            radius: entry.radius
          });
        } else if (key === 'points' ? valid(entry) :
          Array.isArray(entry) && entry.length >= (key === 'lines' ? 2 : 3) && entry.every(valid)) {
          result[key].push(entry);
        } else throw Error('Invalid ' + key);
      }
    }
    return result;
  }

  function importJSON() {
    const file = element('input', panel);
    file.type = 'file';
    file.accept = '.json,application/json';
    const input = element('textarea', panel);
    input.placeholder = 'Paste drawing JSON';
    file.onchange = async () => {
      if (file.files.length) input.value = await file.files[0].text();
    };
    const status = element('small', panel);
    action(panel, 'Add to map', () => {
      try {
        const incoming = parse(input.value);
        if (!kinds.some(k => incoming[k].length)) throw Error('No drawings');
        for (const key of kinds) data[key] = data[key].concat(incoming[key]);
        save();
      } catch (error) {
        status.textContent = error.message;
      }
    });
  }

  function serialize(selection) {
    if (format === 'JSON') return JSON.stringify(selection, null, 2);
    const csv = format === 'CSV';
    const rows = csv ? ['type,id,x,z,radius'] : [];
    let id = 0;
    for (const key of kinds) {
      for (const value of selection[key]) {
        id++;
        const coords = key === 'points' ? [value] : key === 'circles' ? [value.center] : value;
        for (const [x, z] of coords) {
          rows.push(csv ? [key.slice(0, -1), id, x, z, value.radius ?? ''].join(',') : '<' + x + ', 0, ' + z + '>');
        }
      }
    }
    return rows.join('\n');
  }

  function exportControls(parent, selection) {
    const row = element('div', parent);
    row.className = 'drawing-row';
    const select = element('select', row);
    select.setAttribute('aria-label', 'Export format');
    for (const name of ['JSON', 'CSV', 'DayZ']) element('option', select, name);
    select.value = format;
    select.onchange = () => {
      format = select.value;
      try {
        localStorage.setItem('dzmap.export', format);
      } catch {
        /* Storage disabled. */ }
    };
    const copy = action(row, 'Copy', async () => {
      const text = serialize(selection);
      try {
        await navigator.clipboard.writeText(text);
        copy.textContent = 'Copied';
        setTimeout(() => copy.textContent = 'Copy', 1200);
      } catch {
        const area = parent.querySelector('textarea') || element('textarea', parent);
        area.value = text;
        area.select();
      }
    });
    const download = action(row, 'Download', () => {
      const link = element('a');
      link.download = config.name + '.' + (format === 'DayZ' ? 'txt' : format.toLowerCase());
      link.href = URL.createObjectURL(new Blob([serialize(selection)], {
        type: 'text/plain;charset=utf-8'
      }));
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    });
    return () => copy.disabled = download.disabled = !kinds.some(k => selection[k].length);
  }

  function exportAll() {
    const selected = empty();
    for (const key of kinds) {
      if (!data[key].length) continue;
      const label = element('label', panel);
      const input = element('input', label);
      input.type = 'checkbox';
      input.checked = true;
      selected[key] = data[key];
      label.append(names[key], element('span', null, data[key].length));
      input.onchange = () => {
        selected[key] = input.checked ? data[key] : [];
        update();
      };
    }
    const update = exportControls(panel, selected);
  }

  function measure(key, value) {
    if (key === 'points') return 'X ' + value[0] + ' · Z ' + value[1];
    if (key === 'circles') return 'Radius ' + round(value.radius) + ' m';
    let length = 0;
    let area = 0;
    for (let i = 1; i < value.length + (key === 'polygons' ? 1 : 0); i++) {
      const a = value[i - 1];
      const b = value[i % value.length];
      length += distance(a, b);
      area += a[0] * b[1] - b[0] * a[1];
    }
    const label = round(length) + ' m';
    return key === 'polygons' ? label + ' · ' + round(Math.abs(area) / 2) + ' m²' : label;
  }

  function details(key, index, at) {
    panel.hidden = true;
    const value = data[key][index];
    const body = element('div');
    body.className = 'feature-info drawing-info';
    element('strong', body, names[key].slice(0, -1) + ' ' + (index + 1));
    if (key === 'circles') element('div', body, measure('points', value.center));
    element('div', body, measure(key, value));
    if (key === 'lines' && value.length > 2) {
      const segments = element('details', body);
      element('summary', segments, 'Segments (' + (value.length - 1) + ')');
      const list = element('dl', segments);
      for (let i = 1; i < value.length; i++) {
        element('dt', list, i + ' → ' + (i + 1));
        element('dd', list, round(distance(value[i - 1], value[i])) + ' m');
      }
    }
    exportControls(body, {
      ...empty(),
      [key]: [value]
    });
    const row = element('div', body);
    row.className = 'drawing-row';
    action(row, 'Edit', () => start(key, index));
    action(row, 'Delete', () => {
      data[key].splice(index, 1);
      save();
    });
    L.popup({
        className: 'feature-popup',
        autoPanPaddingTopLeft: [55, 90]
      })
      .setLatLng(at).setContent(body).openOn(map);
  }

  function pin(p, label, options = {}) {
    return L.marker(latlng(p), {
      icon: L.divIcon({
        className: 'drawing-pin',
        html: String(label),
        iconSize: [20, 20]
      }),
      ...options
    });
  }

  function shape(key, value, complete) {
    const options = {
      pane: 'drawings',
      interactive: complete && !mode,
      bubblingMouseEvents: false,
      color: complete ? '#006abb' : '#da4622',
      fillOpacity: 0.14,
      weight: 3
    };
    if (key === 'circles') {
      return L.circle(latlng(value.center), {
        ...options,
        radius: value.radius * 256 / config.size
      });
    }
    return (key === 'polygons' ? L.polygon : L.polyline)(value.map(latlng), options);
  }

  function render() {
    saved.clearLayers();
    for (const key of kinds) {
      data[key].forEach((value, i) => {
        if (key === kind() && i === editing) return;
        const layer = key === 'points' ? pin(value, i + 1, {
          interactive: !mode
        }) : shape(key, value, true);
        if (!mode) {
          layer.on('click', e => details(key, i, e.latlng));
          if (key === 'lines' && value.length === 2) {
            layer.bindTooltip(measure(key, value), {
              permanent: true,
              direction: 'center'
            });
          } else {
            layer.bindTooltip(measure(key, value), {
              sticky: true
            });
          }
        }
        layer.addTo(saved);
      });
    }
    clear.disabled = exportButton.disabled = !!mode || !kinds.some(k => data[k].length);
    importButton.disabled = !!mode;
    for (const [key, button] of buttons) button.setAttribute('aria-pressed', String(mode === key));
    map.getContainer().classList.toggle('drawing', !!mode);
  }

  function reset() {
    mode = editing = null;
    vertices = [];
    draft.clearLayers();
    handles.clearLayers();
    panel.hidden = true;
    panel.dataset.title = '';
    map.closePopup();
  }

  function stop() {
    reset();
    map.doubleClickZoom.enable();
    render();
  }

  function save() {
    memory.set(config.name, data);
    stop();
    try {
      localStorage.setItem(storageKey(), JSON.stringify(data));
    } catch {
      openPanel('Storage unavailable', () => element('small', panel, 'Export drawings before leaving this page.'));
    }
  }

  function load(world) {
    config = world;
    data = memory.get(config.name) || empty();
    try {
      const preferred = localStorage.getItem('dzmap.export');
      if (['JSON', 'CSV', 'DayZ'].includes(preferred)) format = preferred;
      const text = localStorage.getItem(storageKey());
      if (text && !memory.has(config.name)) data = parse(text);
    } catch {
      /* Keep in-memory drawings when storage is unavailable. */ }
    stop();
  }

  let undoButton, done, status;

  function start(key, index) {
    reset();
    mode = key;
    editing = index;
    if (editing != null) {
      const value = data[key][index];
      if (key === 'points') vertices = [value];
      else if (key === 'circles') vertices = [value.center, radiusHandle(value.center, value.radius)];
      else vertices = value.slice();
    }
    map.doubleClickZoom.disable();
    render();
    panel.hidden = false;
    panel.replaceChildren();
    const row = element('div', panel);
    row.className = 'drawing-row';
    element('strong', row, buttons.get(mode).title);
    undoButton = action(row, '↶', undo);
    undoButton.title = 'Undo last point (Backspace)';
    undoButton.hidden = editing != null;
    done = action(row, '✓', finish);
    done.title = 'Finish (Enter)';
    action(row, '×', stop).title = 'Cancel (Esc)';
    status = element('div', panel);
    element('small', panel, editing == null ? 'Hold Alt to ignore markers' : 'Drag a handle to move it');
    redraw();
    map.getContainer().focus();
  }

  function circle(points) {
    return {
      center: points[0],
      radius: round(distance(points[0], points[1]))
    };
  }

  // Place the handle towards the farthest corner so it stays inside the map when possible.
  function radiusHandle([x, z], radius) {
    const dx = x < config.size / 2 ? config.size - x : -x;
    const dz = z < config.size / 2 ? config.size - z : -z;
    const scale = radius / Math.hypot(dx, dz);
    return [x + dx * scale, z + dz * scale];
  }

  function preview(cursor) {
    draft.clearLayers();
    const points = cursor && vertices.length ? vertices.concat([cursor]) : vertices;
    if (mode === 'points') {
      status.textContent = editing == null ? vertices.length + ' points' : measure('points', vertices[0]);
      return;
    }
    if (points.length < 2) {
      status.textContent = mode === 'circles' ? (points.length ? 'Set radius' : 'Set center') : 'Click to add points';
      return;
    }
    const key = mode === 'polygons' && points.length < 3 ? 'lines' : kind();
    const value = key === 'circles' ? circle(points) : points;
    shape(key, value, false).addTo(draft);
    status.textContent = measure(key, value);
    if (key === 'lines' && points.length > 2) {
      status.textContent += ' · Last segment ' + round(distance(points.at(-2), points.at(-1))) + ' m';
    }
    if (key === 'circles') shape('lines', points, false).addTo(draft);
  }

  function redraw() {
    handles.clearLayers();
    undoButton.disabled = !vertices.length;
    done.disabled = vertices.length < (mode === 'points' ? 1 : mode === 'polygons' ? 3 : 2);
    if (!done.disabled && mode === 'circles') done.disabled = !circle(vertices).radius;
    vertices.forEach((p, i) => {
      const label = mode === 'points' ? (editing ?? data.points.length) + i + 1 : i + 1;
      const marker = pin(p, label, {
        draggable: true,
        zIndexOffset: 1000
      }).addTo(handles);
      marker.on('click', () => {
        if (mode === 'polygons' && i === 0) finish();
      });
      marker.on('drag', () => {
        const next = gamePoint(marker.getLatLng());
        if (mode === 'circles' && i === 0 && vertices.length === 2) {
          vertices[1] = radiusHandle(next, distance(...vertices));
        }
        vertices[i] = next;
        preview();
      });
      marker.on('dragend', redraw);
    });
    preview();
  }

  function undo() {
    if (editing != null) return;
    vertices.pop();
    redraw();
  }

  function finish() {
    if (done.disabled) return;
    const key = kind();
    const values = key === 'points' ? vertices : [key === 'circles' ? circle(vertices) : vertices];
    if (editing != null) data[key][editing] = values[0];
    else data[key] = data[key].concat(values);
    save();
  }

  function click(e) {
    if (!mode) {
      panel.hidden = true;
      return false;
    }
    if (editing != null) return true;
    const next = point(e);
    if (vertices.length && !distance(vertices.at(-1), next)) return true;
    vertices.push(next);
    redraw();
    if (mode === 'ruler' || mode === 'circles') finish();
    return true;
  }

  map.on('mousemove', e => {
    if (mode && editing == null && vertices.length && mode !== 'points') preview(point(e));
  });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && !panel.hidden) {
      if (mode) stop();
      else panel.hidden = true;
    }
    if (!mode || e.target.matches('input, textarea, select')) return;
    if (e.key === 'Enter' && e.target.matches('button')) return;
    if (e.key === 'Backspace' || e.key === 'Enter') {
      e.preventDefault();
      if (e.key === 'Enter') finish();
      else undo();
    }
  });

  return {
    load,
    click
  };
}
