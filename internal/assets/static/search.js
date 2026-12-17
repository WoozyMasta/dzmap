// Match the formats shown by the viewer, including a full copied coordinate block.
function coordinateMatches(query, size, math) {
  // Single-line inputs strip newlines between the game vector and the world coordinates.
  const line = query.match(/^<[^>]+>(?=\s*\[)/)?.[0] || query;
  const world = line.startsWith('[') && line.endsWith(']');
  const text = world || (line.startsWith('<') && line.endsWith('>')) ? line.slice(1, -1) : line;
  const fields = text.trim().split(/[,;\s]+/);
  if (fields.length < 2 || fields.length > 3 || !fields.every(v => /^[+-]?\d+(?:\.\d+)?$/.test(v))) return null;
  const x = Number(fields[0]);
  const z = Number(fields.at(-1));
  const results = [];
  if (world && fields.length === 2 && Math.abs(x) <= 180 && Math.abs(z) <= 85.051129) {
    results.push({
      name: 'World coordinates',
      center: math.worldToLeaflet(x, z, size)
    });
  }
  if (x >= 0 && z >= 0 && x <= size && z <= size) {
    results.push({
      name: 'Game coordinates',
      center: [z * 256 / size - 256, x * 256 / size]
    });
  }
  return results;
}

function searchText(value) {
  return String(value).toLowerCase().normalize('NFD').replace(/\p{M}/gu, '').replace(/[_-]+/g, ' ').trim();
}

// Prefer literal matches. Allow a missing letter, typo or abbreviation in longer queries.
function searchRank(text, query) {
  if (text === query) return 0;
  if (text.startsWith(query)) return 1;
  if (text.includes(query)) return 2;
  if (query.length < 3) return Infinity;
  let i = 0;
  for (const c of text) {
    if (c === query[i] && ++i === query.length) return 4;
  }
  if (query.length < 4) return Infinity;
  for (const word of text.split(' ')) {
    if (word.length < query.length - 1) continue;
    let j = 0;
    while (j < query.length && word[j] === query[j]) j++;
    if (word.startsWith(query.slice(j + 1), j) || word.startsWith(query.slice(j + 1), j + 1)) return 3;
  }
  return Infinity;
}

function createMapSearch(map, math, items, details, loadLayer) {
  const root = document.getElementById('map-search');
  const button = root.querySelector('button');
  const panel = document.getElementById('search-panel');
  const input = panel.querySelector('input');
  const results = document.getElementById('search-results');
  const control = L.control({
    position: 'topleft'
  });
  control.onAdd = () => root;
  L.DomEvent.disableClickPropagation(root);
  L.DomEvent.disableScrollPropagation(root);
  control.addTo(map);
  let size, timer, selected;

  function find(query) {
    const center = map.getCenter();
    const matches = [];
    const limit = 12;
    const compare = (a, b) => a.score - b.score || a.distance - b.distance;
    // Dense layers repeat the same class and type thousands of times.
    const scores = new Map();

    function rank(value) {
      if (!value) return Infinity;
      if (!scores.has(value)) scores.set(value, searchRank(searchText(value), query));
      return scores.get(value);
    }

    for (const item of items.values()) {
      if (!item.ready || (item.key !== 'locations' && !item.input.checked)) continue;
      for (const group of [item.places, item.positions || []]) {
        for (const p of group) {
          if (item.hidden.has(p.type)) continue;
          const props = p.properties || {};
          const score = Math.min(rank(props.name), rank(props.type) + 1, rank(props.class) + 1, rank(props.category) + 2);
          if (!Number.isFinite(score)) continue;
          const distance = (center.lng - p.x) ** 2 + (center.lat + p.y) ** 2;
          if (matches.length === limit) {
            const last = matches[limit - 1];
            if (score > last.score || (score === last.score && distance >= last.distance)) continue;
            matches.pop();
          }
          const name = props.name || props.class || props.type || item.name;
          matches.push({
            item,
            props,
            score,
            distance,
            name,
            center: [-p.y, p.x]
          });
          matches.sort(compare);
        }
      }
    }
    return matches;
  }

  function show(open) {
    panel.hidden = !open;
    button.setAttribute('aria-expanded', String(open));
    clearTimeout(timer);
    timer = null;
    if (!open) return;
    if (items.has('locations')) loadLayer(items.get('locations'));
    input.focus();
    input.select();
    render();
  }

  function go(hit, label) {
    show(false);
    map.closePopup();
    map.setView(hit.center, Math.max(map.getZoom(), Math.min(6, map.getMaxZoom())), {
      animate: false
    });
    const popup = hit.item ? details(hit.item, hit.props, hit.center) :
      L.popup().setLatLng(hit.center).setContent(label).openOn(map);
    const pin = L.circleMarker(hit.center, {
      interactive: false,
      radius: 11,
      weight: 3,
      color: '#cf2727',
      fillColor: '#fff',
      fillOpacity: 0.4
    }).addTo(map);
    popup.on('remove', () => pin.remove());
  }

  function render() {
    timer = null;
    results.replaceChildren();
    selected = 0;
    const query = input.value.trim();
    if (!query) {
      results.textContent = 'X Z · <X, Y, Z> · [longitude, latitude]';
      return;
    }
    const coords = coordinateMatches(query, size, math);
    const text = searchText(query);
    const matches = coords || (text ? find(text) : []);
    if (!matches.length) {
      const loading = Array.from(items.values()).some(item => item.loading);
      results.textContent = coords ? 'Outside this map' : loading ? 'Searching…' : 'No matches';
      return;
    }
    for (const hit of matches) {
      const {
        x,
        z
      } = math.leafletToGame(L.latLng(hit.center), size);
      const label = 'X ' + x.toFixed(2) + ' · Z ' + z.toFixed(2);
      const row = document.createElement('button');
      row.type = 'button';
      row.textContent = hit.name;
      const subtitle = document.createElement('small');
      subtitle.textContent = (hit.item ? hit.item.name + ' · ' : '') + label;
      row.append(subtitle);
      row.onclick = () => go(hit, label);
      results.append(row);
    }
    results.firstChild.classList.add('selected');
    results.scrollTop = 0;
  }

  function update() {
    clearTimeout(timer);
    if (!panel.hidden) timer = setTimeout(render, 100);
  }

  input.oninput = update;
  button.onclick = () => show(panel.hidden);
  panel.onkeydown = e => {
    e.stopPropagation();
    if (e.key === 'Escape') {
      e.preventDefault();
      show(false);
      button.focus();
    }
    if (e.target !== input || e.isComposing || !['ArrowUp', 'ArrowDown', 'Enter'].includes(e.key)) return;
    e.preventDefault();
    if (timer) {
      clearTimeout(timer);
      render();
    }
    const rows = results.children;
    if (!rows.length) return;
    if (e.key === 'Enter') return rows[selected].click();
    rows[selected].classList.remove('selected');
    selected = (selected + rows.length + (e.key === 'ArrowUp' ? -1 : 1)) % rows.length;
    rows[selected].classList.add('selected');
    rows[selected].scrollIntoView({
      block: 'nearest'
    });
  };
  document.addEventListener('pointerdown', e => {
    if (!panel.hidden && !root.contains(e.target)) show(false);
  });

  function reset(config) {
    show(false);
    size = config.size;
    root.hidden = !size;
    input.value = '';
    results.replaceChildren();
  }

  return {
    reset,
    update
  };
}
