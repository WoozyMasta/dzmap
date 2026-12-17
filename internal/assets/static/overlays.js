// Paths are rasterized once per style. Every point then costs one atlas blit.
function symbolAtlas(white) {
  const size = 48;
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = size * 16;
  const ctx = canvas.getContext('2d');
  const sprites = new Map();

  return (name, color) => {
    const key = name + color;
    if (sprites.has(key)) return sprites.get(key);

    const x = sprites.size % 16 * size;
    const y = Math.floor(sprites.size / 16) * size;
    ctx.save();
    ctx.translate(x + 24, y + 24);
    ctx.beginPath();
    ctx.arc(0, 0, 21, 0, 2 * Math.PI);
    ctx.fillStyle = white ? '#fff' : color;
    ctx.strokeStyle = white ? color : '#fff';
    ctx.lineWidth = 3;
    ctx.fill();
    ctx.stroke();
    ctx.translate(-16, -16);
    ctx.scale(32 / 15, 32 / 15);
    ctx.fillStyle = white ? color : '#fff';
    ctx.fill(new Path2D(mapSymbols[name]));
    ctx.restore();

    const sprite = {
      canvas,
      x,
      y,
      size,
      color
    };
    sprites.set(key, sprite);
    return sprite;
  };
}

// Build one index per zoom in world pixels. A cluster crossing a tile edge is
// drawn twice but computed once, with the same center, count and membership.
function clusterIndex(active, zoom) {
  const scale = 2 ** zoom;
  const spacing = (zoom < 4 ? 72 : zoom < 7 ? 56 : 36) + Math.min(24, (active.length - 1) * 5);
  const columns = Math.ceil(256 * scale / spacing) + 2;
  const cells = new Map();
  for (const item of active) {
    for (const point of item.positions) {
      if (item.hidden.has(point.type)) continue;
      const x = point.x * scale;
      const y = point.y * scale;
      const key = Math.floor(y / spacing) * columns + Math.floor(x / spacing);
      const group = cells.get(key);
      if (!group) {
        cells.set(key, {
          x,
          y,
          first: point,
          count: 1
        });
        continue;
      }
      group.count++;
      group.x += (x - group.x) / group.count;
      group.y += (y - group.y) / group.count;
      if (!group.members) group.members = [group.first];
      group.members.push(point);
    }
  }

  // Combine adjacent cells whose symbols would overlap at their common edge.
  const groups = [];
  for (const key of [...cells.keys()].sort((a, b) => a - b)) {
    const group = cells.get(key);
    if (!group.count) continue;
    for (const offset of [1, columns - 1, columns, columns + 1]) {
      const other = cells.get(key + offset);
      if (!other?.count || Math.hypot(group.x - other.x, group.y - other.y) > 34) continue;
      const n = group.count + other.count;
      group.x += (other.x - group.x) * other.count / n;
      group.y += (other.y - group.y) * other.count / n;
      group.count = n;
      if (!group.members) group.members = [group.first];
      for (const point of other.members || [other.first]) group.members.push(point);
      other.count = 0;
    }
    groups.push(group);
  }

  const tiles = new Map();
  const large = [];
  for (const group of groups) {
    if (group.count > 1) {
      group.layers = new Map();
      for (const p of group.members) group.layers.set(p.item, (group.layers.get(p.item) || 0) + 1);
    }
    const radius = group.count > 1 ? 24 : Math.max(12, group.first.radius * scale + 1);
    if (radius > 512) {
      large.push(group);
      continue;
    }
    const low = n => Math.max(0, Math.floor((n - radius) / 256));
    const high = n => Math.min(scale - 1, Math.floor((n + radius) / 256));
    for (let y = low(group.y); y <= high(group.y); y++) {
      for (let x = low(group.x); x <= high(group.x); x++) {
        const key = y * scale + x;
        if (!tiles.has(key)) tiles.set(key, []);
        tiles.get(key).push(group);
      }
    }
  }
  return {
    tiles,
    large
  };
}

function clusterBadge(ctx, group, x, y, white) {
  const mixed = group.layers.size > 1;
  const color = mixed ? '#202731' : group.first.item.color;
  const label = String(group.count);
  const radius = 13 + Math.min(7, (label.length - 1) * 2);
  ctx.beginPath();
  ctx.arc(x, y, radius + 3, 0, Math.PI * 2);
  ctx.fillStyle = color + '42';
  ctx.fill();
  ctx.beginPath();
  ctx.arc(x, y, radius, 0, Math.PI * 2);
  ctx.fillStyle = white ? '#fff' : color;
  ctx.strokeStyle = white ? color : '#fff';
  ctx.lineWidth = 2;
  ctx.fill();
  ctx.stroke();
  if (mixed) {
    let angle = -Math.PI / 2;
    ctx.lineWidth = 3.5;
    for (const [item, count] of group.layers) {
      const end = angle + Math.PI * 2 * count / group.count;
      ctx.strokeStyle = item.color;
      ctx.beginPath();
      ctx.arc(x, y, radius - 1.5, angle, end);
      ctx.stroke();
      angle = end;
    }
  }
  ctx.fillStyle = white ? color : '#fff';
  ctx.font = 'bold 12px system-ui, sans-serif';
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  ctx.fillText(label, x, y, radius * 2 - 5);
  ctx.lineWidth = 1;
}

function createOverlays(map, math, credit) {
  const panel = document.getElementById('overlays');
  const button = document.getElementById('btn-overlays');
  const list = document.getElementById('overlay-list');
  const updateLayers = bindToggleAll(panel.querySelector('header .toggle-all'), list, ':scope > div > label > input');
  const themes = new Map([
    ['locations', ['Locations', 'marker', '#524782']],
    ['water', ['Water', 'well_pump_manual', '#105eac']],
    ['buildings', ['Buildings', 'home', '#775438']],
    ['poi', ['Points of interest', 'information', '#524782']],
    ['vehicles', ['Vehicles', 'car', '#a2450e']],
    ['spawns', ['Player spawns', 'marker', '#15675e']],
    ['events', ['Events', 'star', '#a2450e']],
    ['animals', ['Animals', 'zoo', '#716032']],
    ['infected', ['Infected', 'cemetery', '#913657']],
    ['vegetation', ['Vegetation', 'tree_broadleaved', '#1a693a']],
    ['zones', ['Zones', 'danger', '#b32942']],
    ['tiers', ['Loot tiers', 'commercial', '#51459d']]
  ]);
  const symbols = new Map(Object.entries({
    water_tower: 'water_tower',
    water_trough: 'water_tap',
    water_spring: 'drinking-water',
    water_truck: 'car',
    fuel_station: 'fuel',
    lighthouse: 'lighthouse',
    church: 'place-of-worship',
    hospital: 'hospital',
    medic: 'hospital',
    medicalcenter: 'hospital',
    police: 'police',
    policestation: 'police',
    industrial: 'industry',
    garage: 'warehouse',
    farm: 'barn',
    firefighter: 'fire-station',
    firestation: 'fire-station',
    hunting: 'campsite',
    camp: 'campsite',
    helicrash: 'heliport',
    vehicleboat: 'harbor',
    vehiclebus: 'bus',
    volcanic: 'volcano',
    fern: 'park',
    trailmap: 'information',
    watertower: 'water_tower',
    volcano: 'volcano'
  }));
  const items = new Map();
  const search = createMapSearch(map, math, items, details, loadLayer);
  const filters = new Map();
  const pane = map.createPane('mapSymbols');
  pane.style.zIndex = '450';
  pane.style.pointerEvents = 'none';
  let requests;
  let white = false;
  try {
    white = localStorage.getItem('dzmap.symbols') === 'white';
    const saved = JSON.parse(localStorage.getItem('dzmap.filters') || '{}');
    for (const [key, filter] of Object.entries(saved)) {
      if (typeof filter?.enabled !== 'boolean' || !Array.isArray(filter.hidden)) continue;
      filters.set(key, {
        enabled: filter.enabled,
        hidden: new Set(filter.hidden)
      });
    }
  } catch {
    /* Keep defaults if storage is unavailable or malformed. */
  }

  function saveFilters() {
    try {
      const saved = Object.create(null);
      for (const [key, filter] of filters) {
        saved[key] = {
          enabled: filter.enabled,
          hidden: [...filter.hidden]
        };
      }
      localStorage.setItem('dzmap.filters', JSON.stringify(saved));
    } catch {
      /* Keep the in-memory selection. */
    }
  }

  list.addEventListener('change', saveFilters);

  let sprite = symbolAtlas(white);
  const title = text => String(text).replaceAll('_', ' ').replace(/^./, c => c.toUpperCase());

  function icon(item, type) {
    const name = symbols.get(type) || item.icon;
    const color = name === 'hospital' ? '#a72752' : name === 'fuel' ? '#a2450e' :
      name === 'water_tower' ? '#105eac' : item.color;
    return sprite(name, color);
  }

  function previewIcon(item, type, remember = false) {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 48;
    canvas.setAttribute('aria-hidden', 'true');
    const draw = () => {
      const s = icon(item, type);
      const ctx = canvas.getContext('2d');
      ctx.clearRect(0, 0, 48, 48);
      ctx.drawImage(s.canvas, s.x, s.y, 48, 48, 0, 0, 48, 48);
    };
    if (remember) item.previews.push(draw);
    draw();
    return canvas;
  }

  function details(item, properties, center, back) {
    const props = properties || {};
    const body = document.createElement('div');
    body.className = 'feature-info';
    const heading = document.createElement('strong');
    heading.append(previewIcon(item, props.type), props.name || title(props.type || item.key));
    body.append(heading);
    const fields = document.createElement('dl');
    body.append(fields);

    function field(name, value) {
      if (value == null || value === '') return;
      const key = document.createElement('dt');
      const detail = document.createElement('dd');
      key.textContent = name;
      detail.textContent = String(value);
      fields.append(key, detail);
    }
    const position = math.leafletToGame({
      lat: center[0],
      lng: center[1]
    }, item.size);
    const x = position.x.toFixed(2);
    const z = position.z.toFixed(2);
    field('Layer', item.name);
    if (props.name) field('Type', title(props.type || item.key));
    if (props.category && props.category !== props.type) field('Category', title(props.category));
    field('Class', props.class);
    if (props.radius > 0) field('Radius', props.radius + ' m');
    for (const [key, value] of Object.entries(props)) {
      if (['type', 'category', 'class', 'name', 'radius', 'x', 'z', 'color'].includes(key)) continue;
      if (Array.isArray(value)) field(title(key), value.join(', '));
      else if (typeof value !== 'object') field(title(key), value);
    }
    field('Game X, Z', x + ', ' + z);
    field('Source', item.source?.name);
    const copy = document.createElement('button');
    copy.type = 'button';
    copy.textContent = 'Copy coordinates';
    copy.onclick = async () => {
      const text = '<' + x + ', 0, ' + z + '>';
      try {
        await navigator.clipboard.writeText(text);
        copy.textContent = 'Copied';
      } catch {
        copy.textContent = text;
      }
    };
    body.append(copy);
    if (back) {
      const returnButton = document.createElement('button');
      returnButton.type = 'button';
      returnButton.textContent = 'Back to cluster';
      returnButton.onclick = back;
      body.append(returnButton);
    }
    return L.popup({
        className: 'feature-popup',
        maxWidth: 310,
        offset: [0, -8],
        closeOnClick: !back
      })
      .setLatLng(center).setContent(body).openOn(map);
  }

  function locations(item, features) {
    for (const f of features) {
      if (f.geometry.type !== 'Point') continue;
      const label = document.createElement('span');
      label.textContent = f.properties?.name || '';
      const type = String(f.properties?.type || 'village').replace(/[^a-z0-9_-]/gi, '');
      const [lon, lat] = f.geometry.coordinates;
      const center = math.worldToLeaflet(lon, lat, item.size);
      item.places.push({
        x: center[1],
        y: -center[0],
        properties: f.properties
      });
      L.marker(center, {
        keyboard: false,
        bubblingMouseEvents: false,
        icon: L.divIcon({
          className: 'map-label type-' + type,
          html: label,
          iconSize: [200, 30],
          iconAnchor: [100, 15]
        })
      }).on('click', () => details(item, f.properties, center)).addTo(item.layer);
    }
  }

  // A single canvas layer keeps distinct themes from obscuring one another.
  let active = [];
  let level;
  let index;
  let pending;
  let inspected;
  const menuRadius = 112;
  const canvases = new Map();
  const grid = L.gridLayer({
    pane: 'mapSymbols',
    noWrap: true,
    bounds: [
      [-256, 0],
      [0, 256]
    ],
    className: 'symbol-grid',
    updateWhenIdle: true
  });
  grid.on('tileunload', e => canvases.delete(e.tile));
  grid.createTile = ({
    x,
    y,
    z
  }) => {
    const canvas = document.createElement('canvas');
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    canvas.width = canvas.height = Math.round(256 * dpr);
    const ctx = canvas.getContext('2d');
    ctx.scale(dpr, dpr);
    if (level !== z) {
      index = clusterIndex(active, z);
      level = z;
    }
    const scale = 2 ** z;
    const groups = (index.tiles.get(y * scale + x) || []).concat(index.large);
    const tile = {
      ctx,
      x,
      y,
      scale,
      groups
    };
    canvases.set(canvas, tile);
    drawTile(tile);
    return canvas;
  };

  function covered(group, area) {
    return group === area.group || (area.menu &&
      Math.hypot(group.x - area.group.x, group.y - area.group.y) <= menuRadius);
  }

  function drawTile({
    ctx,
    x,
    y,
    scale,
    groups
  }) {
    ctx.clearRect(0, 0, 256, 256);
    for (const group of groups) {
      if (inspected?.scale === scale && covered(group, inspected)) continue;
      const px = group.x - x * 256;
      const py = group.y - y * 256;
      if (group.count > 1) {
        clusterBadge(ctx, group, px, py, white);
        continue;
      }
      const s = icon(group.first.item, group.first.type);
      const radius = group.first.radius * scale;
      if (radius > 4) {
        ctx.beginPath();
        ctx.arc(px, py, radius, 0, 2 * Math.PI);
        ctx.fillStyle = s.color + '25';
        ctx.strokeStyle = s.color;
        ctx.fill();
        ctx.stroke();
      }
      ctx.drawImage(s.canvas, s.x, s.y, s.size, s.size, px - 12, py - 12, 24, 24);
    }
  }

  // Only repaint the canvases intersecting the menu, including across tile edges.
  function inspect(group, menu) {
    const previous = inspected;
    inspected = group && {
      group,
      menu,
      scale: 2 ** level
    };
    const area = inspected || previous;
    if (!area) return;
    for (const tile of canvases.values()) {
      if (tile.scale === area.scale && tile.groups.some(g => covered(g, area))) drawTile(tile);
    }
  }

  function refresh() {
    if (pending) return;
    pending = requestAnimationFrame(() => {
      pending = null;
      selection?.remove();
      clearHover();
      level = index = null;
      active = [...items.values()].filter(item => item.positions && item.input.checked && item.ready);
      if (!active.length) grid.remove();
      else if (map.hasLayer(grid)) grid.redraw();
      else grid.addTo(map);
    });
  }

  function bindToggleAll(control, container, selector) {
    const anyChecked = () => container.querySelector(selector + ':checked') !== null;
    const update = () => {
      control.textContent = anyChecked() ? 'Hide all' : 'Select all';
    };
    control.onclick = event => {
      event.preventDefault();
      const checked = !anyChecked();
      for (const input of container.querySelectorAll(selector)) {
        if (input.checked === checked) continue;
        input.checked = checked;
        input.onchange();
      }
      saveFilters();
      update();
    };
    container.addEventListener('change', update);
    update();
    return update;
  }

  function points(item, features) {
    const positions = [];
    const counts = new Map();
    for (const f of features) {
      const [lon, lat] = f.geometry.coordinates;
      const [north, x] = math.worldToLeaflet(lon, lat, item.size);
      const type = String(f.properties?.type || item.key);
      const radius = Math.max(0, Math.min(256, (+f.properties?.radius || 0) * 256 / item.size));
      counts.set(type, (counts.get(type) || 0) + 1);
      positions.push({
        item,
        x,
        y: -north,
        type,
        radius,
        properties: f.properties
      });
    }
    item.positions = positions;
    // A type hidden on another map must remain selectable even if it's the only one here.
    if (counts.size > 1 || item.hidden.has(positions[0].type)) {
      const details = document.createElement('details');
      const summary = document.createElement('summary');
      summary.textContent = 'Filter types (' + counts.size + ')';
      const control = document.createElement('button');
      control.type = 'button';
      control.className = 'toggle-all';
      summary.append(control);
      details.append(summary);
      for (const [type, count] of [...counts].sort(([a], [b]) => a.localeCompare(b))) {
        const label = document.createElement('label');
        const input = document.createElement('input');
        input.type = 'checkbox';
        input.checked = !item.hidden.has(type);
        input.onchange = () => {
          if (input.checked) item.hidden.delete(type);
          else item.hidden.add(type);
          refresh();
        };
        label.append(input, previewIcon(item, type, true), title(type) + ' (' + count + ')');
        details.append(label);
      }
      item.row.append(details);
      bindToggleAll(control, details, 'input');
    }
  }

  function render(item, features) {
    if (item.key === 'locations') {
      locations(item, features);
      return;
    }
    const markers = [];
    const shapes = [];
    for (const f of features) {
      if (f.geometry.type === 'Point') markers.push(f);
      else shapes.push(f);
    }
    if (markers.length) points(item, markers);
    if (shapes.length) {
      L.geoJSON(shapes, {
        coordsToLatLng: ([lon, lat]) => L.latLng(math.worldToLeaflet(lon, lat, item.size)),
        style: f => {
          const color = f.properties?.color;
          return {
            weight: 1,
            fillOpacity: 0.22,
            color: /^#[0-9a-f]{6}$/i.test(color) ? color : item.color
          };
        },
        onEachFeature: (f, layer) => {
          const name = f.properties?.name;
          if (!name) return;
          const center = layer.getBounds().getCenter();
          item.places.push({
            x: center.lng,
            y: -center.lat,
            properties: f.properties
          });
          const label = document.createElement('span');
          label.textContent = name;
          layer.bindTooltip(label, {
            sticky: true
          });
        }
      }).addTo(item.layer);
    }
  }

  function toggle(item) {
    if (!item.input.checked) item.layer.remove();
    else if (item.ready) item.layer.addTo(map);
    else return loadLayer(item);
    if (item.positions) refresh();
  }

  async function loadLayer(item) {
    if (item.loading || item.ready) return;
    const {
      input,
      layer,
      status
    } = item;
    item.loading = true;
    status.textContent = 'Loading…';
    const signal = requests.signal;
    try {
      const response = await fetch(item.url, {
        signal
      });
      if (!response.ok) throw new Error('HTTP ' + response.status);
      const data = await response.json();
      if (signal.aborted) return;
      if (!data.features?.length) {
        items.delete(item.key);
        item.row.remove();
        updateLayers();
        return;
      }
      render(item, data.features);
      item.ready = true;
      status.textContent = data.features.length.toLocaleString();
      if (input.checked) {
        layer.addTo(map);
        if (item.positions) refresh();
      }
    } catch (error) {
      if (signal.aborted) return;
      layer.clearLayers();
      item.places.length = 0;
      input.checked = false;
      updateLayers();
      status.textContent = 'Retry';
      console.warn('Failed to load ' + item.key, error);
    } finally {
      item.loading = false;
      if (!signal.aborted) search.update();
    }
  }

  function load(config) {
    search.reset(config);
    map.closePopup();
    requests?.abort();
    requests = new AbortController();
    items.forEach(item => item.layer.remove());
    items.clear();
    grid.remove();
    active = [];
    index = level = null;
    clearHover();
    list.replaceChildren();
    const files = config.datasets || [];
    button.disabled = !files.length;
    if (button.disabled) show(false);
    const order = [...themes.keys()];
    const rank = key => themes.has(key) ? order.indexOf(key) : order.length;
    const keys = files.map(file => file.replace(/\.geojson$/, ''));
    for (const key of keys.sort((a, b) => rank(a) - rank(b))) {
      const [name, symbol, color] = themes.get(key) || [title(key), 'marker', '#524782'];
      const row = document.createElement('div');
      const label = document.createElement('label');
      const input = document.createElement('input');
      const status = document.createElement('small');
      const file = key + '.geojson';
      if (!filters.has(key)) filters.set(key, {
        enabled: key === 'locations',
        hidden: new Set()
      });
      const filter = filters.get(key);
      const item = {
        row,
        input,
        key,
        name,
        status,
        color,
        source: config.layer_info?.[file],
        icon: symbol,
        previews: [],
        places: [],
        hidden: filter.hidden,
        layer: L.layerGroup([], {
          attribution: credit(config.layer_info?.[file])
        }),
        size: config.size || 256,
        url: '/maps/' + encodeURIComponent(config.name) + '/' + encodeURIComponent(file)
      };
      items.set(key, item);
      input.type = 'checkbox';
      input.checked = filter.enabled;
      input.onchange = () => {
        filter.enabled = input.checked;
        toggle(item);
      };
      status.setAttribute('aria-live', 'polite');
      label.append(input, previewIcon(item, null, true), name, status);
      row.append(label);
      list.append(row);
      if (input.checked) toggle(item);
    }
    updateLayers();
  }

  function show(open) {
    panel.hidden = !open;
    button.setAttribute('aria-expanded', String(open));
  }

  button.onclick = () => show(panel.hidden);
  document.addEventListener('click', e => {
    if (!button.contains(e.target) && !panel.contains(e.target)) show(false);
  });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && !panel.hidden) {
      show(false);
      button.focus();
    }
  });
  for (const radio of panel.querySelectorAll('input[name=symbols]')) {
    radio.checked = radio.value === (white ? 'white' : 'color');
    radio.onchange = () => {
      white = radio.value === 'white';
      selection?.remove();
      try {
        localStorage.setItem('dzmap.symbols', radio.value);
      } catch {
        /* Storage disabled. */
      }
      sprite = symbolAtlas(white);
      items.forEach(item => {
        item.previews.forEach(draw => draw());
      });
      if (map.hasLayer(grid)) grid.redraw();
    };
  }

  function findGroup(latlng) {
    if (!index || level !== map.getZoom()) return;
    const scale = 2 ** level;
    const x = latlng.lng * scale;
    const y = -latlng.lat * scale;
    const key = Math.floor(y / 256) * scale + Math.floor(x / 256);
    let hit;
    let distance = Infinity;
    for (const group of (index.tiles.get(key) || []).concat(index.large)) {
      const d = Math.hypot(x - group.x, y - group.y);
      if (d < distance && d <= (group.count > 1 ? 20 : 13)) {
        hit = group;
        distance = d;
      }
    }
    return hit;
  }

  const hint = document.createElement('div');
  hint.className = 'symbol-hint';
  hint.hidden = true;
  map.getContainer().append(hint);
  let hovered;
  let selection;
  const highlights = L.layerGroup().addTo(map);

  // The menu moves the icons only. Draw coverage at the original map positions.
  function highlight(points, focus = false) {
    highlights.clearLayers();
    const scale = 2 ** level;
    for (const point of points) {
      const radius = point.radius * scale;
      if (!selection && radius < 4) continue;
      const center = [-point.y, point.x];
      const color = icon(point.item, point.type).color;
      const options = {
        pane: 'mapSymbols',
        interactive: false,
        color
      };
      if (radius > 0) {
        L.circleMarker(center, {
            ...options,
            radius,
            weight: focus ? 2 : 1,
            fillOpacity: 0.12
          })
          .addTo(highlights);
      }
      L.circleMarker(center, {
        ...options,
        radius: focus ? 5 : 3,
        weight: 1.5,
        color: '#fff',
        fillColor: color,
        fillOpacity: 1
      }).addTo(highlights);
    }
  }

  function select(popup, group, points, focus = false) {
    selection = popup;
    inspect(group, !focus);
    highlight(points, focus);
    popup.on('remove', () => {
      if (selection !== popup) return;
      selection = null;
      inspect(null);
      highlights.clearLayers();
    });
  }

  map.on('zoomstart', () => selection?.remove());

  function clearHover() {
    if (!selection) highlights.clearLayers();
    hovered = null;
    hint.hidden = true;
    map.getContainer().classList.remove('symbol-hover');
  }

  map.on('mouseout movestart zoomstart', clearHover);
  map.on('mousemove', e => {
    if (selection) return;
    const group = findGroup(e.latlng);
    if (!group) {
      if (hovered) clearHover();
      return;
    }
    if (group !== hovered) {
      hovered = group;
      highlight(group.members || []);
      map.getContainer().classList.add('symbol-hover');
      hint.replaceChildren();
      if (group.count === 1) {
        hint.textContent = group.first.properties?.name || title(group.first.type);
      } else {
        for (const [item, count] of group.layers) {
          const line = document.createElement('div');
          const number = document.createElement('strong');
          number.textContent = count.toLocaleString();
          line.append(previewIcon(item), item.name, number);
          hint.append(line);
        }
      }
      hint.hidden = false;
    }
    const size = map.getSize();
    const {
      x,
      y
    } = e.containerPoint;
    hint.style.left = (x + 24 + hint.offsetWidth < size.x ? x + 24 : x - hint.offsetWidth - 24) + 'px';
    hint.style.top = Math.max(4, Math.min(y - 12, size.y - hint.offsetHeight - 8)) + 'px';
  });

  function clusterMenu(group, center, page = 0) {
    const limit = 10;
    const pages = Math.ceil(group.count / limit);
    const ring = document.createElement('div');
    ring.className = 'cluster-ring';
    const caption = document.createElement('div');
    caption.className = 'cluster-caption';
    caption.hidden = true;
    ring.append(caption);

    function control(label, action, parent = ring) {
      const button = document.createElement('button');
      button.type = 'button';
      button.setAttribute('aria-label', label);
      button.onclick = action;
      parent.append(button);
      return button;
    }

    const close = control('Close cluster', () => map.closePopup());
    close.className = 'cluster-close';
    close.textContent = '×';
    if (pages > 1) {
      const nav = document.createElement('div');
      nav.className = 'cluster-pages';
      ring.append(nav);
      const step = delta => clusterMenu(group, center, (page + pages + delta) % pages);
      control('Previous points', () => step(-1), nav).textContent = '‹';
      nav.append((page + 1) + ' / ' + pages);
      control('Next points', () => step(1), nav).textContent = '›';
    }

    const members = group.members.slice(page * limit, (page + 1) * limit);
    members.forEach((point, i) => {
      const {
        item,
        type,
        properties
      } = point;
      const name = properties?.name || title(type);
      const position = math.leafletToGame({
        lat: -point.y,
        lng: point.x
      }, item.size);
      const label = name + (point.radius ? ' · R ' + properties.radius + ' m' : '') +
        ' · ' + position.x.toFixed(1) + ', ' + position.z.toFixed(1);
      const button = control(label, () => {
        const card = details(item, properties, [-point.y, point.x], () => clusterMenu(group, center, page));
        select(card, group, [point], true);
      });
      const angle = 2 * Math.PI * i / members.length - Math.PI / 2;
      button.className = 'cluster-point';
      button.style.left = 110 + 86 * Math.cos(angle) + 'px';
      button.style.top = 110 + 86 * Math.sin(angle) + 'px';
      button.append(previewIcon(item, type));
      button.onmouseenter = button.onfocus = () => {
        if (selection !== popup) return;
        caption.textContent = label;
        caption.hidden = false;
        highlight([point], true);
      };
      button.onmouseleave = button.onblur = () => {
        if (selection !== popup) return;
        caption.hidden = true;
        highlight(members);
      };
    });

    const popup = L.popup({
      className: 'cluster-popup',
      closeButton: false,
      closeOnClick: false,
      minWidth: 220,
      maxWidth: 220,
      offset: [0, 110],
      autoPanPaddingTopLeft: [8, 120],
      autoPanPaddingBottomRight: [8, 110]
    }).setLatLng(center).setContent(ring).openOn(map);
    select(popup, group, members);
  }

  function activate(latlng) {
    if (selection) {
      selection.remove();
      return true;
    }
    const hit = findGroup(latlng);
    if (!hit) return false;
    clearHover();
    const scale = 2 ** level;
    const center = [-hit.y / scale, hit.x / scale];
    if (hit.count === 1) {
      details(hit.first.item, hit.first.properties, center);
    } else if (level < map.getMaxZoom()) {
      map.setView(center, Math.min(level + 2, map.getMaxZoom()));
    } else {
      clusterMenu(hit, center);
    }
    return true;
  }

  return {
    load,
    snap(latlng) {
      const group = findGroup(latlng);
      if (group?.count === 1) return L.latLng(-group.first.y, group.first.x);
    },
    activate
  };
}
