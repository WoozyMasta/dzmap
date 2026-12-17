// The queue belongs to the server and continues after leaving this page.
(() => {
  function syncTheme() {
    try {
      document.documentElement.dataset.theme = localStorage.getItem('dzmap.theme') === 'light' ? 'light' : 'dark';
    } catch {
      /* Default to dark when storage is disabled. */
    }
  }

  syncTheme();
  window.addEventListener('storage', event => {
    if (event.key === 'dzmap.theme' || event.key === null) syncTheme();
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) syncTheme();
  });

  const confirm = document.getElementById('remove-map');
  const notice = document.getElementById('catalog-notice');
  const rows = document.getElementById('catalog-rows');
  const filter = document.getElementById('catalog-filter');
  const message = document.getElementById('catalog-message');
  const footer = document.getElementById('catalog-status');
  const reload = document.getElementById('catalog-refresh');
  const updateAll = document.getElementById('catalog-update');
  const items = new Map();
  let timer;
  let request = 0;
  let busy = false;
  let selected;

  function size(bytes) {
    if (bytes >= 1073741824) return (bytes / 1073741824).toFixed(2) + ' GiB';
    return bytes >= 1048576 ? (bytes / 1048576).toFixed(1) + ' MiB' : Math.ceil(bytes / 1024) + ' KiB';
  }

  function total(maps, label) {
    const count = maps.length + ' ' + label;
    if (!maps.length || maps.some(m => !m.size)) return count;
    return count + ' (' + size(maps.reduce((sum, m) => sum + m.size, 0)) + ')';
  }

  function contents(cell, layers) {
    const datasets = layers.filter(name => name.endsWith('.geojson'));
    for (const layer of layers) {
      if (layer.endsWith('.geojson')) continue;
      const tag = document.createElement('span');
      tag.textContent = layer === 'satellite' ? 'Sat' : 'Topo';
      cell.append(tag);
    }
    if (!datasets.length) return;
    const details = document.createElement('details');
    const summary = document.createElement('summary');
    summary.textContent = datasets.length + ' GeoJSON';
    details.append(summary, datasets.map(name => name.slice(0, -8)).join(', '));
    cell.append(details);
  }

  async function change(item, remove = false) {
    notice.textContent = '';
    const headers = {
      'X-DZMap-Manage': 'true'
    };
    if (remove) headers['If-Match'] = '"' + item.local.digest + '"';
    const endpoint = remove ? 'maps' : 'downloads';
    try {
      const response = await fetch('/manage/api/' + endpoint + '/' + encodeURIComponent(item.name), {
        method: remove ? 'DELETE' : 'POST',
        headers
      });
      if (remove && [409, 412].includes(response.status)) throw new Error(await response.text());
      if (!response.ok) throw new Error('Cannot ' + (remove ? 'remove ' : 'install ') + item.name +
        '. Refresh the list or check the server logs.');
      if (remove && response.status === 200) notice.textContent = await response.text();
    } catch (error) {
      notice.textContent = error.message;
    }
    await poll();
  }

  confirm.onclose = () => {
    if (confirm.returnValue === 'remove') change(selected, true);
    selected = null;
  };

  function installedActions(cell, item) {
    const open = document.createElement('a');
    open.href = '/' + encodeURIComponent(item.name);
    open.textContent = 'Open';

    const remove = document.createElement('button');
    remove.className = 'remove';
    remove.textContent = 'Remove';
    remove.disabled = busy;
    if (busy) remove.title = 'Wait for downloads to finish';
    remove.onclick = () => {
      selected = item;
      confirm.querySelector('span').textContent = item.name;
      confirm.returnValue = 'cancel';
      confirm.showModal();
    };
    cell.append(open, remove);
  }

  function render(item) {
    let row = items.get(item.name);
    if (!row) {
      row = rows.insertRow();
      for (let i = 0; i < 5; i++) row.insertCell();
      items.set(item.name, row);
    }

    const [title, layers, bytes, status, actions] = row.cells;
    const signature = [item.digest, item.size].join('/');
    if (row.dataset.signature !== signature) {
      row.dataset.signature = signature;
      title.textContent = item.name.charAt(0).toUpperCase() + item.name.slice(1);
      const revision = document.createElement('small');
      revision.textContent = item.revision || item.digest?.slice(7, 19) || '';
      title.append(revision);
      layers.replaceChildren();
      contents(layers, item.layers || []);
      bytes.textContent = item.size ? size(item.size) : '—';
    }

    const key = [item.status, item.position, item.bytes, item.total, item.local?.digest, busy].join('/');
    if (row.dataset.state === key) return;
    row.dataset.state = key;
    status.textContent = {
      installed: 'Up to date',
      update: 'Update available',
      available: 'Not installed',
      loading: 'Checking…',
      local: 'Local only',
      unknown: 'Unknown',
      unavailable: item.local ? 'Unknown' : 'Unavailable',
      queued: 'Queued #' + (item.position || 1),
      downloading: item.local ? 'Updating…' : 'Downloading…',
      failed: item.local ? 'Update failed' : 'Download failed'
    } [item.status] || 'Unknown';
    status.classList.toggle('has-update', item.status === 'update');
    actions.replaceChildren();
    if (item.status === 'downloading') {
      const progress = document.createElement('progress');
      progress.setAttribute('aria-label', 'Downloading ' + item.name);
      let label = 'Preparing…';
      if (item.total) {
        progress.max = item.total;
        progress.value = item.bytes || 0;
        label = size(progress.value) + ' / ' + size(item.total);
      }
      actions.append(progress, label);
    } else if (item.status !== 'queued') {
      const label = {
        available: 'Download',
        update: 'Update',
        failed: 'Retry'
      } [item.status];
      if (label) {
        const action = document.createElement('button');
        action.textContent = label;
        action.onclick = async () => {
          action.disabled = true;
          await change(item);
          action.disabled = false;
        };
        actions.append(action);
      }
      if (item.local) installedActions(actions, item);
    }
  }

  function search() {
    const term = filter.value.trim().toLowerCase();
    let matches = 0;
    for (const [name, row] of items) {
      row.hidden = !name.includes(term);
      if (!row.hidden) matches++;
    }
    if (items.size) message.textContent = matches ? '' : 'No matching maps';
  }

  async function poll(refresh = false) {
    clearTimeout(timer);
    const id = ++request;
    try {
      const response = await fetch('/manage/api/catalog' + (refresh ? '?refresh=1' : ''), {
        cache: 'no-store'
      });
      if (!response.ok) throw new Error('Cannot load map catalog');
      const data = await response.json();
      if (id !== request) return;

      document.getElementById('catalog-source').textContent = data.source;
      const installed = new Map((data.installed || []).map(m => [m.name, m]));
      const byName = new Map((data.maps || []).map(m => [m.name, m]));
      for (const [name, local] of installed) {
        const row = byName.get(name);
        if (!row?.digest) byName.set(name, {
          ...local,
          status: row?.status || (data.loading ? 'loading' : data.failed ? 'unknown' : 'local')
        });
        byName.get(name).local = local;
      }
      const maps = Array.from(byName.values());
      const pending = maps.filter(m => ['queued', 'downloading'].includes(m.status));
      busy = pending.length > 0;
      const updates = maps.filter(m => m.status === 'update').length;
      updateAll.hidden = data.loading || !updates;
      updateAll.textContent = 'Update all (' + updates + ')';
      reload.disabled = data.loading || busy;
      if (items.size !== maps.length || maps.some((m, i) => items.get(m.name) !== rows.rows[i])) {
        items.clear();
        rows.replaceChildren();
      }
      if (!maps.length) {
        message.textContent = data.failed ? 'Catalog unavailable. Check the server logs.' :
          data.loading ? 'Reading registry…' : 'No maps in this repository';
      }
      maps.forEach(render);
      search();
      const allInstalled = maps.every(m => m.local && m.size === m.local.size);
      footer.textContent = [total(maps, 'maps'), allInstalled ? installed.size + ' installed' : total(data.installed || [], 'installed'),
        data.failed ? 'Registry unavailable' : data.loading ? 'Reading manifests…' : '', busy ? pending.length + ' pending' : ''
      ].filter(Boolean).join('  ·  ');
    } catch (error) {
      footer.textContent = error.message;
      updateAll.hidden = true;
      reload.disabled = false;
    } finally {
      if (id === request) timer = setTimeout(poll, busy || reload.disabled ? 650 : 3000);
    }
  }

  filter.oninput = search;
  updateAll.onclick = async () => {
    updateAll.disabled = true;
    notice.textContent = '';
    try {
      const response = await fetch('/manage/api/updates', {
        method: 'POST',
        headers: {
          'X-DZMap-Manage': 'true'
        }
      });
      if (!response.ok) throw new Error('Cannot queue updates. Refresh the list and try again.');
    } catch (error) {
      notice.textContent = error.message;
    }
    await poll();
    updateAll.disabled = false;
  };
  reload.onclick = () => poll(true);
  poll();
})();
