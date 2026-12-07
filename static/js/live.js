function newLiveClientID() {
  const webCrypto = globalThis.crypto;
  if (webCrypto?.randomUUID) return webCrypto.randomUUID();
  if (webCrypto?.getRandomValues) {
    const bytes = new Uint8Array(16);
    webCrypto.getRandomValues(bytes);
    bytes[6] = (bytes[6] & 15) | 64;
    bytes[8] = (bytes[8] & 63) | 128;
    const hex = [...bytes].map(byte => byte.toString(16).padStart(2, '0')).join('');
    return hex.slice(0, 8) + '-' + hex.slice(8, 12) + '-' + hex.slice(12, 16) + '-' + hex.slice(16, 20) + '-' + hex.slice(20);
  }
  return Date.now().toString(36) + '-' + Math.random().toString(36).slice(2) + '-' + Math.random().toString(36).slice(2);
}
window.liveClientID = newLiveClientID();
document.addEventListener('htmx:configRequest', event => {
  event.detail.headers['X-Client-ID'] = window.liveClientID;
});

const liveGrid = document.getElementById('list-grid');
const liveItems = document.getElementById('item-list');
if (liveGrid || liveItems) {
  const listID = Number(liveItems?.dataset.checklist);
  let pending = false;
  let full = false;
  let active = false;
  let timer;
  let localGeneration = 0;
  const changed = new Set();
  window.liveLocalMutation = () => {
    localGeneration++;
    if (active) {
      pending = full = true;
    }
  };
  document.addEventListener('htmx:afterRequest', event => {
    if (event.detail.successful && event.detail.requestConfig?.verb !== 'get') window.liveLocalMutation();
  });

  function schedule() {
    if (timer || active || !pending) return;
    timer = setTimeout(() => {
      timer = null;
      refresh();
    }, 40);
  }

  function sameItem(row, replacement) {
    return row.dataset.text === replacement.dataset.text &&
      row.dataset.notes === replacement.dataset.notes &&
      row.dataset.editor === replacement.dataset.editor &&
      row.querySelector('.item-check').checked === replacement.querySelector('.item-check').checked &&
      row.querySelector('.item-attribution')?.textContent === replacement.querySelector('.item-attribution')?.textContent;
  }

  function queue(event) {
    if (event?.kind === 'restore') {
      location.assign('/profiles');
      return;
    }
    if (liveItems && event && event.kind !== 'profile' && event.list !== listID) return;
    if (liveGrid && event?.kind === 'profile') return;
    pending = true;
    // The overview has no item fragment to target. Reconcile the authoritative
    // grid after every change so wake/reconnect cannot leave card counts stale.
    if (liveGrid) full = true;
    else if (!event || event.kind === 'profile' || !event.list || (liveItems && !event.item)) full = true;
    else changed.add(liveGrid ? 'list-' + event.list : 'item-' + event.item);
    schedule();
  }

  async function refresh() {
    if (!pending || modal.open || document.querySelector('[data-dragging],[data-revealed]')) return;
    active = true;
    pending = false;
    const all = full;
    const generation = localGeneration;
    const items = new Set(changed);
    full = false;
    changed.clear();
    let blocked = false;
    let failed = false;
    try {
      const response = await fetch(liveGrid ? '/lists/grid' : '/lists/' + listID + '/live', {cache: 'no-store'});
      if (response.status === 404 && liveItems) {
        sessionStorage.setItem('checklist-remote-deleted', modal.dataset.remoteDeleted);
        location.assign('/');
        return;
      }
      if (!response.ok || response.redirected) {
        if (response.redirected) location.assign(response.url);
        else {
          pending = full = true;
          failed = true;
        }
        return;
      }
      const page = new DOMParser().parseFromString(await response.text(), 'text/html');
      if (generation !== localGeneration) {
        pending = full = true;
        return;
      }
      const scroll = scrollY;
      if (liveGrid) {
        const fresh = page.querySelector('#list-grid');
        for (const card of liveGrid.querySelectorAll('.list-card')) {
          if (!all && !items.has(card.id)) continue;
          const replacement = fresh.querySelector('#' + card.id);
          if (card.contains(document.activeElement) || card.querySelector('.action-menu[open]')) {
            if (card.outerHTML !== replacement?.outerHTML) blocked = true;
            replacement?.remove();
            continue;
          }
          if (replacement) {
            if (card.outerHTML !== replacement.outerHTML) {
              card.replaceWith(replacement);
              htmx.process(replacement);
            } else replacement.remove();
          } else card.remove();
        }
        for (const card of fresh.querySelectorAll('.list-card')) {
          if (!all && !items.has(card.id)) continue;
          liveGrid.append(card);
          htmx.process(card);
        }
        liveGrid.querySelector('.empty-state')?.remove();
        if (!liveGrid.querySelector('.list-card') && fresh.querySelector('.empty-state')) {
          liveGrid.append(fresh.querySelector('.empty-state'));
        }
      } else {
        const title = page.querySelector('.list-title');
        document.querySelector('.list-header .list-title').textContent = title.textContent;
        document.title = title.textContent + ' · ' + modal.dataset.appName;
        for (const id of ['list-stats', 'list-actions']) {
          const current = document.getElementById(id);
          const replacement = page.getElementById(id);
          if (current && replacement && current.outerHTML !== replacement.outerHTML) {
            current.replaceWith(replacement);
            htmx.process(replacement);
          }
        }
        for (const name of ['incomplete', 'completed']) {
          const current = document.getElementById(name + '-items');
          const fresh = page.getElementById(name + '-items');
          for (const row of [...current.children]) {
            if (!all && !items.has(row.id)) continue;
            const replacement = fresh.querySelector('#' + row.id);
            const draft = noteDrafts.get(row.id) || window.Alpine?.$data(row)?.draft;
            const notesPanel = row.querySelector('.item-notes-panel');
            const protectedRow = row.contains(document.activeElement) ||
              row.hasAttribute('data-revealed') || row.hasAttribute('data-dragging') ||
              (draft && (draft.notes !== draft.base || draft.status === 'saving' || draft.status === 'conflict' || draft.status === 'error')) ||
              (notesPanel && getComputedStyle(notesPanel).display !== 'none');
            if (protectedRow) {
              if (replacement && draft && draft.notes === draft.base && draft.status !== 'saving' &&
                  document.activeElement !== row.querySelector('textarea') && row.dataset.notes !== replacement.dataset.notes) {
                draft.notes = draft.base = row.dataset.notes = replacement.dataset.notes;
              }
              if (replacement && row.querySelector('.item-attribution')?.textContent !== replacement.querySelector('.item-attribution')?.textContent) {
                const attribution = replacement.querySelector('.item-attribution');
                row.querySelector('.item-attribution').replaceWith(attribution);
                row.dataset.editor = replacement.dataset.editor;
                if (draft) draft.editor = replacement.dataset.editor;
              }
              if (!replacement || !sameItem(row, replacement)) blocked = true;
              replacement?.remove();
              continue;
            }
            if (replacement) {
              if (!sameItem(row, replacement)) {
                row.replaceWith(replacement);
                htmx.process(replacement);
              } else replacement.remove();
            } else row.remove();
          }
          for (const row of fresh.querySelectorAll('.item-row')) {
            if (!all && !items.has(row.id)) continue;
            current.append(row);
            htmx.process(row);
          }
        }
        for (const name of ['incomplete', 'completed']) {
          const count = liveItems.querySelector('[data-count="' + name + '"]');
          count.textContent = page.querySelector('[data-count="' + name + '"]').textContent;
        }
        document.getElementById('search-input')?.dispatchEvent(new Event('input'));
      }
      scrollTo({top: scroll, behavior: 'instant'});
    } catch {
      pending = full = true;
      failed = true;
    } finally {
      active = false;
      if (blocked) pending = full = true;
      if (pending && !blocked && !failed) schedule();
    }
  }

  try {
    const deleted = sessionStorage.getItem('checklist-remote-deleted');
    if (deleted) {
      sessionStorage.removeItem('checklist-remote-deleted');
      toast(deleted);
    }
  } catch {}
  let source;
  function connect() {
    source?.close();
    source = new EventSource('/events');
    source.addEventListener('ready', () => {
      liveReconnecting = false;
      showConnectionStatus();
      queue();
    });
    source.addEventListener('change', message => {
      const event = JSON.parse(message.data);
      if (event.origin === window.liveClientID) return;
      queue(event);
    });
    source.addEventListener('error', () => {
      if (source.readyState === EventSource.CLOSED) {
        location.assign('/profiles');
        return;
      }
      liveReconnecting = true;
      showConnectionStatus();
    });
  }
  connect();
  window.addEventListener('online', () => {
    liveReconnecting = true;
    showConnectionStatus();
    connect();
  });
  window.addEventListener('offline', () => source.close());
  window.addEventListener('pageshow', event => { if (event.persisted) connect(); });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') queue();
  });
  modal.addEventListener('close', schedule);
  document.addEventListener('pointerup', schedule);
  document.addEventListener('click', () => { if (pending) queueMicrotask(schedule); });
  window.addEventListener('local-notes-saved', schedule);
  window.addEventListener('pagehide', () => source.close());
}
