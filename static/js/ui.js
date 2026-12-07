const root = document.documentElement;

if (window.isSecureContext && 'serviceWorker' in navigator) {
  navigator.serviceWorker.register('/service-worker.js', {updateViaCache: 'none'}).catch(() => {});
}

const connectionStatus = document.getElementById('connection-status');
let liveReconnecting = false;
function showConnectionStatus() {
  if (!connectionStatus) return;
  const message = !navigator.onLine ? connectionStatus.dataset.offline :
    (liveReconnecting ? connectionStatus.dataset.reconnecting : '');
  if (connectionStatus.textContent !== message) connectionStatus.textContent = message;
}
window.addEventListener('online', showConnectionStatus);
window.addEventListener('offline', showConnectionStatus);
showConnectionStatus();

function readLocal(key) {
  try { return localStorage.getItem(key); } catch { return null; }
}

function writeLocal(key, value) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {}
}

const appearanceToggle = document.getElementById('appearance-toggle');
if (appearanceToggle) {
  const system = matchMedia('(prefers-color-scheme: dark)');
  const systemAppearance = () => system.matches ? 'dark' : 'light';
  const appearance = () => root.dataset.appearance || systemAppearance();
  const updateAppearance = () => appearanceToggle.setAttribute('aria-pressed', String(appearance() === 'dark'));
  appearanceToggle.addEventListener('click', () => {
    const next = appearance() === 'dark' ? 'light' : 'dark';
    if (next === systemAppearance()) {
      delete root.dataset.appearance;
      writeLocal('checklist-appearance', null);
    } else {
      root.dataset.appearance = next;
      writeLocal('checklist-appearance', next);
    }
    updateAppearance();
  });
  system.addEventListener('change', updateAppearance);
  updateAppearance();
}

const itemList = document.getElementById('item-list');
if (itemList) {
  const storageKey = 'checklist-completed-' + itemList.dataset.checklist;
  let details;

  function arrangeItems() {
    const incomplete = itemList.querySelector('#incomplete-items');
    const completed = itemList.querySelector('#completed-items');
    const currentDetails = itemList.querySelector('.completed-section');
    if (!incomplete || !completed || !currentDetails) return;

    if (details !== currentDetails) {
      details = currentDetails;
      details.open = readLocal(storageKey) !== 'closed';
      details.addEventListener('toggle', () => {
        if (details === currentDetails && !details.dataset.searchOpen) writeLocal(storageKey, details.open ? null : 'closed');
      });
    }

    for (const row of incomplete.querySelectorAll(':scope > .item-row.done')) {
      const focus = row.contains(document.activeElement) ? document.activeElement : null;
      completed.append(row);
      if (focus) (details.open ? focus : details.querySelector('summary')).focus({preventScroll: true});
    }
    for (const row of completed.querySelectorAll(':scope > .item-row:not(.done)')) {
      const focus = row.contains(document.activeElement) ? document.activeElement : null;
      incomplete.append(row);
      if (focus) focus.focus({preventScroll: true});
    }
    for (const [name, group] of [['completed', completed], ['incomplete', incomplete]]) {
      const count = itemList.querySelector('[data-count="' + name + '"]');
      const value = String(group.children.length);
      if (count.textContent !== value) count.textContent = value;
    }
  }

  arrangeItems();
  // HTMX settles the replacement row's final classes after inserting it.
  itemList.addEventListener('htmx:afterSettle', arrangeItems);
  new MutationObserver(records => {
    // Let Alpine initialise new HTMX rows before moving them between sections.
    if (records.some(({target}) => target === itemList || target.classList?.contains('item-group'))) {
      requestAnimationFrame(arrangeItems);
    }
  }).observe(itemList, {childList: true, subtree: true});

  const viewport = window.visualViewport;
  if (viewport) {
    function resizeEntry() {
      const inputFocused = document.activeElement?.matches('.add-item-input');
      const inset = inputFocused && viewport.scale === 1 ? Math.max(0, innerHeight - viewport.height - viewport.offsetTop) : 0;
      root.style.setProperty('--keyboard-inset', inset + 'px');
    }
    viewport.addEventListener('resize', resizeEntry);
    viewport.addEventListener('scroll', resizeEntry);
    document.addEventListener('focusin', resizeEntry);
    document.addEventListener('focusout', () => requestAnimationFrame(resizeEntry));
  }
}
