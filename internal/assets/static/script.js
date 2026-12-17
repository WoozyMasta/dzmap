const themeButton = document.getElementById('theme');

function applyTheme(light) {
  document.documentElement.dataset.theme = light ? 'light' : 'dark';
  themeButton.setAttribute('aria-pressed', String(light));
  themeButton.title = light ? 'Dark theme' : 'Light theme';
}

try {
  applyTheme(localStorage.getItem('dzmap.theme') === 'light');
} catch {
  /* Default to dark when storage is disabled. */
}

themeButton.onclick = () => {
  applyTheme(document.documentElement.dataset.theme !== 'light');
  try {
    localStorage.setItem('dzmap.theme', document.documentElement.dataset.theme);
  } catch {
    /* Storage disabled. */
  }
};

// Average the outermost pixels into eight clockwise stops, starting at north.
function edgeGradient(image) {
  const canvas = document.createElement('canvas');
  const w = canvas.width = image.naturalWidth;
  const h = canvas.height = image.naturalHeight;
  const ctx = canvas.getContext('2d');
  ctx.drawImage(image, 0, 0);
  const pixels = ctx.getImageData(0, 0, w, h).data;
  const stops = Array.from({
    length: 8
  }, () => [0, 0, 0, 0]);

  function side(center, start, step, length) {
    for (let i = 0; i < length; i++) {
      const offset = i < length / 4 ? -1 : i < length * 3 / 4 ? 0 : 1;
      const sum = stops[(center + offset + 8) % 8];
      const p = (start + i * step) * 4;
      if (!pixels[p + 3]) continue;
      sum[0] += pixels[p];
      sum[1] += pixels[p + 1];
      sum[2] += pixels[p + 2];
      sum[3]++;
    }
  }

  side(0, 0, 1, w);
  side(2, w - 1, w, h);
  side(4, w * h - 1, -1, w);
  side(6, w * (h - 1), -w, h);

  const colors = stops.map(([r, g, b, count]) => count ?
    `rgb(${Math.round(r / count)} ${Math.round(g / count)} ${Math.round(b / count)})` : 'var(--bg-map)');
  return `conic-gradient(at var(--origin), ${colors.join(', ')}, ${colors[0]})`;
}

function createMapBackdrop(map) {
  const background = document.createElement('div');
  background.className = 'map-backdrop';
  map.getContainer().prepend(background);
  const cache = new Map();
  let current;

  map.on('move resize', () => {
    const center = map.latLngToContainerPoint([-128, 128]);
    background.style.setProperty('--origin', `${center.x}px ${center.y}px`);
  });

  return url => {
    current = url;
    background.style.backgroundImage = cache.get(url) || '';
    if (cache.has(url)) return;
    const image = new Image();
    image.onload = () => {
      const gradient = edgeGradient(image);
      cache.set(url, gradient);
      if (current === url) background.style.backgroundImage = gradient;
    };
    image.src = url;
  };
}

function createViewer(data, project) {
  // --- CONFIGURATION & CONSTANTS ---
  const CONFIG = {
    tileSize: 256,
    minZoom: 0,
    extraZoom: 3,
    baseBounds: [
      [0, 0],
      [-256, 256]
    ],
    maxBounds: [
      [100, -100],
      [-356, 356]
    ],
    errorTile: 'data:image/webp;base64,UklGRkIAAABXRUJQVlA4WAoAAAAQAAAAAAAAAAAAQUxQSAgAAAAAAFYAMQAAQUYDNQAA'
  };

  const DOM = {
    map: document.getElementById('map'),
    // New Select Elements
    selectContainer: document.getElementById('mapSelect'),
    selectTrigger: document.getElementById('selectTrigger'),
    selectText: document.getElementById('selectedText'),
    selectOptions: document.getElementById('selectOptions'),

    steamLink: document.getElementById('steamLink'),
    btnTop: document.getElementById('btn-top'),
    btnSat: document.getElementById('btn-sat'),
    valGame: document.getElementById('val-game'),
    valWorld: document.getElementById('val-world')
  };

  DOM.steamLink.querySelector('path').setAttribute('d', steamSymbol);

  // --- STATE MANAGEMENT ---
  const state = {
    maps: {},
    currentMap: null,
    selectedMapName: null,
    layerType: 'topographic',
    tileLayer: null
  };

  // --- MAP INITIALIZATION ---
  const map = L.map(DOM.map, {
    crs: L.CRS.Simple,
    minZoom: CONFIG.minZoom,
    maxBounds: CONFIG.maxBounds,
    maxBoundsViscosity: 0.8,
    zoomControl: false,
    attributionControl: false
  });

  L.control.attribution({
    position: 'bottomright',
    prefix: mapCredit(project, '')
  }).addTo(map);

  // Size Control
  const SizeControl = L.Control.extend({
    options: {
      position: 'bottomleft'
    },
    onAdd: function () {
      this._div = L.DomUtil.create('div', 'map-size-control');
      this._div.style.display = 'none';
      return this._div;
    },
    update: function (text) {
      if (!this._div) return;
      this._div.innerHTML = text || '';
      this._div.style.display = text ? 'block' : 'none';
    }
  });
  const sizeControl = new SizeControl();
  map.addControl(sizeControl);

  // --- MATH HELPERS ---
  const MathUtils = {
    gameToWorld: (gameX, gameZ, mapSize) => {
      if (!mapSize) return {
        lat: 0,
        lon: 0
      };
      const PI = Math.PI;
      const lon = (gameX * (360.0 / mapSize)) - 180.0;
      const mercatorY = (gameZ * ((2.0 * PI) / mapSize)) - PI;
      const latRad = (2.0 * Math.atan(Math.exp(mercatorY))) - (PI * 0.5);
      return {
        lat: latRad * (180.0 / PI),
        lon
      };
    },

    worldToLeaflet: (lon, lat, mapSize) => {
      if (!mapSize) return [0, 0];
      const PI = Math.PI;
      const gameX = (lon + 180.0) / (360.0 / mapSize);
      const latRad = lat * (PI / 180.0);
      const mercatorY = Math.log(Math.tan((PI * 0.25) + (latRad * 0.5)));
      const gameZ = (mercatorY + PI) / ((2.0 * PI) / mapSize);
      const ratio = mapSize / 256;
      return [(gameZ / ratio) - 256, gameX / ratio];
    },

    leafletToGame: (latlng, mapSize) => {
      if (!mapSize) return {
        x: 0,
        z: 0
      };
      const ratio = mapSize / 256;
      let x = latlng.lng * ratio;
      let z = (256 + latlng.lat) * ratio;
      x = Math.max(0, Math.min(mapSize, x));
      z = Math.max(0, Math.min(mapSize, z));
      return {
        x,
        z
      };
    }
  };

  // --- CORE LOGIC ---

  // Leaflet expects HTML. Only create links for public HTTPS credits.
  function mapCredit(credit, prefix = '© ') {
    if (!credit?.name) return '';
    const link = /^https:\/\//i.test(credit.url || '');
    const el = document.createElement(link ? 'a' : 'span');
    if (link) {
      el.href = credit.url;
      el.target = '_blank';
      el.rel = 'noopener noreferrer';
    }
    el.textContent = prefix + credit.name;
    return link ? el.outerHTML : el.innerHTML;
  }

  const backdrop = createMapBackdrop(map);
  const overlays = createOverlays(map, MathUtils, mapCredit);
  L.control.zoom({
    position: 'topleft'
  }).addTo(map);
  const tools = createDrawingTools(map, MathUtils, overlays);

  function loadActiveMap(updateHistory = true) {
    const mapName = state.selectedMapName;
    if (!mapName || !state.maps[mapName]) return;

    const config = state.maps[mapName];
    const changed = config !== state.currentMap;
    state.currentMap = config;

    // 1. Update UI Selector Text
    DOM.selectText.textContent = formatMapName(config.name);

    // Highlight active option in custom select
    document.querySelectorAll('.option').forEach(opt => {
      opt.classList.toggle('selected', opt.dataset.value === mapName);
    });

    // 2. Validate & Switch Layers
    validateLayerAvailability(config);

    // 3. UI Info Updates
    updateUI(config);
    updateURL(mapName, state.layerType, updateHistory);

    // 4. Load Tile Layer
    const layer = config.layer_info?.[state.layerType];
    const actualLimit = layer?.zoom || config.zoom || 8;
    const displayLimit = actualLimit + CONFIG.extraZoom;
    map.setMaxZoom(displayLimit);

    if (state.tileLayer) map.removeLayer(state.tileLayer);

    const base = `/maps/${mapName}/${state.layerType}`;
    backdrop(base + '/0/0/0.webp');
    state.tileLayer = L.tileLayer(base + '/{z}/{x}/{y}.webp', {
      tileSize: CONFIG.tileSize,
      noWrap: true,
      tms: false,
      minZoom: CONFIG.minZoom,
      maxNativeZoom: actualLimit,
      maxZoom: displayLimit,
      bounds: CONFIG.baseBounds,
      attribution: mapCredit(layer),
      errorTileUrl: CONFIG.errorTile
    }).addTo(map);

    if (changed) {
      map.fitBounds(CONFIG.baseBounds);
    }
    updateZoomVisibility();

    if (changed) {
      overlays.load(config);
      tools.load(config);
    }
  }

  function validateLayerAvailability(config) {
    const hasTopo = !config.no_topographic;
    const hasSat = !config.no_satellite;

    DOM.btnTop.classList.toggle('disabled', !hasTopo);
    DOM.btnSat.classList.toggle('disabled', !hasSat);

    if (state.layerType === 'topographic' && !hasTopo && hasSat) {
      state.layerType = 'satellite';
    } else if (state.layerType === 'satellite' && !hasSat && hasTopo) {
      state.layerType = 'topographic';
    }

    DOM.btnTop.classList.toggle('active', state.layerType === 'topographic');
    DOM.btnSat.classList.toggle('active', state.layerType === 'satellite');
  }

  function updateUI(config) {
    const steamUrl = getSteamUrl(config.id);
    if (steamUrl) {
      DOM.steamLink.href = steamUrl;
      DOM.steamLink.classList.remove('disabled');
    } else {
      DOM.steamLink.removeAttribute('href');
      DOM.steamLink.classList.add('disabled');
    }

    if (config.size && config.size > 0) {
      const km = Math.round(config.size / 1000);
      const area = Math.round((config.size / 1000) ** 2);
      sizeControl.update(`${km}x${km}km (${area}km²)`);
    } else {
      sizeControl.update('');
    }
  }

  function updateURL(mapName, layerType, doPushState) {
    const path = `/${mapName}/${layerType}`;
    const view = {
      map: mapName,
      type: layerType
    };
    if (doPushState && window.location.pathname !== path) {
      window.history.pushState(view, '', path);
    } else {
      // Going back to "/" should restore this entry, even after switching maps.
      window.history.replaceState(view, '');
    }
    try {
      localStorage.setItem('dzmap.view', JSON.stringify(view));
    } catch {
      /* Storage disabled. */
    }
  }

  function updateZoomVisibility() {
    const zoom = Math.floor(map.getZoom());
    const container = map.getContainer();
    container.className = container.className.replace(/\bview-level-\d+\b/g, '');
    const level = Math.min(zoom, 4);
    container.classList.add(`view-level-${level}`);
  }

  function getSteamUrl(id) {
    if (!id) return null;
    return id < 100000000 ?
      `https://store.steampowered.com/app/${id}/` :
      `https://steamcommunity.com/sharedfiles/filedetails/?id=${id}`;
  }

  function formatMapName(name) {
    return name.charAt(0).toUpperCase() + name.slice(1);
  }

  // --- CUSTOM SELECT LOGIC ---

  function toggleSelect() {
    DOM.selectContainer.classList.toggle('open');
  }

  function closeSelect() {
    DOM.selectContainer.classList.remove('open');
  }

  function renderMapOptions(data) {
    DOM.selectOptions.innerHTML = '';

    if (!data || data.length === 0) {
      DOM.selectText.textContent = "No Maps";
      return;
    }

    data.forEach(m => {
      const el = document.createElement('div');
      el.className = 'option';
      el.dataset.value = m.name;
      el.textContent = formatMapName(m.name);

      if (m.index !== undefined && m.index !== null) {
        el.classList.add('primary');
      }

      el.addEventListener('click', (e) => {
        e.stopPropagation(); // Prevents bubbling to container click
        if (state.selectedMapName !== m.name) {
          state.selectedMapName = m.name;
          loadActiveMap(true);
        }
        closeSelect();
      });

      DOM.selectOptions.appendChild(el);
    });
  }

  // Event Listener for clicking outside
  document.addEventListener('click', (e) => {
    if (!DOM.selectContainer.contains(e.target)) {
      closeSelect();
    }
  });

  DOM.selectTrigger.addEventListener('click', toggleSelect);

  // --- GLOBAL EXPORTS ---

  window.setLayerType = (type) => {
    if (state.currentMap) {
      if (type === 'topographic' && state.currentMap.no_topographic) return;
      if (type === 'satellite' && state.currentMap.no_satellite) return;
    }
    state.layerType = type;
    loadActiveMap(true);
  };

  // --- MAP EVENTS ---

  map.on('zoomend', updateZoomVisibility);

  map.on('mousemove', (e) => {
    if (state.currentMap && state.currentMap.size) {
      const g = MathUtils.leafletToGame(e.latlng, state.currentMap.size);
      const w = MathUtils.gameToWorld(g.x, g.z, state.currentMap.size);
      DOM.valGame.textContent = `<${g.x.toFixed(1)}, 0, ${g.z.toFixed(1)}>`;
      DOM.valWorld.textContent = `[${w.lon.toFixed(6)}, ${w.lat.toFixed(6)}]`;
    } else {
      DOM.valGame.textContent = "N/A";
      DOM.valWorld.textContent = "N/A";
    }
  });

  map.on('click', (e) => {
    if (tools.click(e)) return;
    if (overlays.activate(e.latlng)) return;
    if (!state.currentMap || !state.currentMap.size) return;
    const g = MathUtils.leafletToGame(e.latlng, state.currentMap.size);
    const w = MathUtils.gameToWorld(g.x, g.z, state.currentMap.size);
    const mapName = formatMapName(state.currentMap.name);

    const textToCopy = `<${g.x.toFixed(2)}, 0, ${g.z.toFixed(2)}>\n[${w.lon.toFixed(6)}, ${w.lat.toFixed(6)}]\n${mapName}`;

    navigator.clipboard.writeText(textToCopy).then(() => {
      const popup = L.popup({
        className: 'copied-popup',
        closeButton: false,
        autoClose: true,
        closeOnClick: true
      }).setLatLng(e.latlng).setContent("Copied!").openOn(map);
      setTimeout(() => popup.remove(), 2000);
    });
  });

  window.addEventListener('popstate', (event) => {
    if (event.state && event.state.map) {
      state.selectedMapName = event.state.map;
      if (event.state.type) state.layerType = event.state.type;
      loadActiveMap(false);
    } else {
      parseUrlAndLoad();
    }
  });

  // --- INITIALIZATION ---

  function parseUrlAndLoad() {
    const parts = window.location.pathname.split('/').filter(p => p.length > 0);
    let saved;
    try {
      saved = JSON.parse(localStorage.getItem('dzmap.view'));
    } catch {
      /* Ignore missing or invalid preferences. */
    }
    const name = parts[0]?.toLowerCase() || saved?.map;
    const mapToLoad = state.maps[name]?.name || Object.keys(state.maps)[0];
    const type = parts[1]?.toLowerCase() || saved?.type;
    state.layerType = type === 'satellite' ? 'satellite' : 'topographic';

    if (mapToLoad) {
      state.selectedMapName = mapToLoad;
      loadActiveMap(false);
    }
  }

  state.maps = Object.create(null);
  data.forEach(m => state.maps[m.name] = m);
  renderMapOptions(data);
  parseUrlAndLoad();
}

document.addEventListener('DOMContentLoaded', async () => {
  const response = await fetch('/api/maps', {
    cache: 'no-store'
  });
  if (!response.ok) throw new Error('Cannot read installed maps');

  const data = await response.json();
  document.body.classList.toggle('no-maps', !data.length);
  document.getElementById('manage-maps').hidden = response.headers.get('X-DZMap-Manage') !== 'true';
  if (data.length && window.L) {
    createViewer(data, {
      name: ['DZMap', response.headers.get('X-DZMap-Version')].filter(Boolean).join(' '),
      url: response.headers.get('X-DZMap-URL')
    });
  }
});

window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload();
});
