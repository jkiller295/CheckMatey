const noteDrafts = new Map();

function notesEditor(row) {
  const key = 'checklist-note:' + itemList.dataset.draftScope + ':' + row.id + ':' + row.dataset.created;
  let draft = noteDrafts.get(row.id);
  if (!draft) {
    draft = {notes: row.dataset.notes, base: row.dataset.notes, editor: row.dataset.editor, status: ''};
    try {
      const saved = JSON.parse(sessionStorage.getItem(key));
      if (saved && saved.notes !== draft.base) {
        draft.notes = saved.notes;
        draft.base = saved.base;
        draft.status = 'error';
        noteDrafts.set(row.id, draft);
      } else if (saved) sessionStorage.removeItem(key);
    } catch {}
  }
  function retain(state) {
    noteDrafts.set(row.id, draft);
    try { sessionStorage.setItem(key, JSON.stringify({notes: state.notes, base: state.base})); } catch {}
  }
  return {
    draft,
    notesOpen: !!draft.notes,
    timer: null,
    saveNotes() {
      retain(this.draft);
      if (this.draft.status === 'conflict') return;
      clearTimeout(this.timer);
      this.draft.status = 'saving';
      this.timer = setTimeout(() => this.flushNotes(), 600);
    },
    retryNotes() {
      if (this.draft.status === 'conflict') this.draft.base = this.draft.remote;
      retain(this.draft);
      this.draft.status = 'saving';
      this.flushNotes();
    },
    async flushNotes() {
      if (this.draft.pending || this.draft.status === 'conflict') return;
      this.draft.pending = true;
      const notes = this.draft.notes;
      let saved = false;
      try {
        const response = await fetch('/items/' + row.id.slice(5) + '/notes', {
          method: 'PATCH',
          headers: {Accept: 'application/json', 'X-Client-ID': window.liveClientID || ''},
          body: new URLSearchParams({notes, previous: this.draft.base})
        });
        if (response.status === 409) {
          this.draft.remote = (await response.json()).notes;
          this.draft.status = 'conflict';
        } else if (!response.ok || response.redirected) {
          this.draft.status = 'error';
        } else {
          this.draft.editor = (await response.json()).editor;
          window.liveLocalMutation?.();
          this.draft.base = notes;
          this.draft.status = 'saved';
          saved = true;
        }
      } catch {
        this.draft.status = 'error';
      } finally {
        this.draft.pending = false;
      }
      if (saved) window.dispatchEvent(new Event('local-notes-saved'));
      if (saved && this.draft.notes !== notes) this.saveNotes();
      else if (saved) {
        noteDrafts.delete(row.id);
        try { sessionStorage.removeItem(key); } catch {}
      }
    }
  };
}

const searchPanel = document.querySelector('.search-panel');
if (searchPanel) {
  const search = searchPanel.querySelector('input');
  document.querySelector('[data-show-search]').addEventListener('click', () => {
    searchPanel.hidden = !searchPanel.hidden;
    if (searchPanel.hidden) {
      search.value = '';
      search.dispatchEvent(new Event('input'));
      searchPanel.querySelector('#search-results')?.replaceChildren();
    } else search.focus();
  });
  if (itemList) {
    function filterItems() {
      const query = search.value.trim().toLowerCase();
      let found = false;
      for (const row of itemList.querySelectorAll('.item-row')) {
        const notes = noteDrafts.get(row.id)?.notes ?? row.querySelector('textarea')?.value ?? row.dataset.notes;
        row.hidden = !row.dataset.text.toLowerCase().includes(query) && !notes.toLowerCase().includes(query);
        if (!row.hidden) found = true;
      }
      searchPanel.querySelector('#no-matches').hidden = !query || found;
      if (query && itemList.querySelector('#completed-items .item-row:not([hidden])')) {
        const details = itemList.querySelector('.completed-section');
        if (!details.open) {
          details.dataset.searchOpen = 'true';
          details.open = true;
        }
      } else {
        const details = itemList.querySelector('.completed-section[data-search-open]');
        if (details) {
          delete details.dataset.searchOpen;
          details.open = false;
        }
      }
    }
    search.addEventListener('input', filterItems);
    itemList.addEventListener('htmx:afterSettle', filterItems);
    if (/^#item-\d+$/.test(location.hash)) {
      const target = document.getElementById(location.hash.slice(1));
      const details = target?.closest('.completed-section');
      if (details) details.open = true;
      target?.scrollIntoView();
    }
  }
}

const entryForm = document.querySelector('.add-item-form');
if (entryForm) {
  const input = entryForm.elements.text;
  const options = document.getElementById('item-suggestions');
  let notes = '';
  let entryPending = false;
  let suggestions = [];
  let selectedOption = -1;
  let suggestionTimer, suggestionRequest;
  let suggestionVersion = 0;

  function showSuggestions(entries) {
    suggestions = entries;
    selectedOption = -1;
    options.replaceChildren();
    input.removeAttribute('aria-activedescendant');
    entries.forEach((entry, index) => {
      const option = document.createElement('div');
      option.id = 'suggestion-' + index;
      option.setAttribute('role', 'option');
      option.setAttribute('aria-selected', 'false');
      option.textContent = entry.Text;
      if (entry.Notes) {
        const hint = document.createElement('small');
        hint.textContent = entryForm.dataset.suggestionNotes;
        option.append(hint);
      }
      option.addEventListener('mousedown', event => event.preventDefault());
      option.addEventListener('click', () => chooseSuggestion(index));
      options.append(option);
    });
    options.hidden = entries.length === 0;
    input.setAttribute('aria-expanded', String(!options.hidden));
  }

  function clearSuggestions() {
    suggestionVersion++;
    clearTimeout(suggestionTimer);
    suggestionRequest?.abort();
    showSuggestions([]);
  }

  function chooseSuggestion(index) {
    const entry = suggestions[index];
    input.value = entry.Text;
    notes = entry.Notes;
    clearSuggestions();
    input.focus({preventScroll: true});
  }

  input.addEventListener('input', () => {
    notes = '';
    clearSuggestions();
    const q = input.value.trim();
    if (!q) return;
    const version = suggestionVersion;
    suggestionTimer = setTimeout(async () => {
      suggestionRequest = new AbortController();
      try {
        const response = await fetch('/suggestions?' + new URLSearchParams({q}), {signal: suggestionRequest.signal});
        if (response.ok && !response.redirected) {
          const entries = await response.json();
          if (version === suggestionVersion) showSuggestions(entries);
        }
      } catch {}
    }, 200);
  });

  input.addEventListener('keydown', event => {
    if (event.key === 'Escape') {
      clearSuggestions();
      return;
    }
    if (!suggestions.length) return;
    if (event.key === 'Enter' && selectedOption >= 0) {
      event.preventDefault();
      chooseSuggestion(selectedOption);
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (selectedOption < 0) selectedOption = event.key === 'ArrowDown' ? 0 : suggestions.length - 1;
      else selectedOption = (selectedOption + (event.key === 'ArrowDown' ? 1 : suggestions.length - 1)) % suggestions.length;
      for (const [index, node] of Array.from(options.children).entries()) node.setAttribute('aria-selected', String(index === selectedOption));
      const option = options.children[selectedOption];
      input.setAttribute('aria-activedescendant', option.id);
      option.scrollIntoView({block: 'nearest'});
    }
  });

  document.addEventListener('click', event => { if (!entryForm.contains(event.target)) clearSuggestions(); });

  async function sendEntries(body, bulk = false) {
    if (entryPending) return null;
    entryPending = true;
    const add = entryForm.querySelector('button[type="submit"]');
    add.disabled = true;
    try {
      const response = await requestWithDuplicates(entryForm.action, 'POST', body);
      if (!response) return null;
      if (response.redirected || response.headers.has('HX-Redirect')) {
        location.assign(response.headers.get('HX-Redirect') || response.url);
        return null;
      }
      if (!response.ok) {
        toast(response.status === 400 ? (await response.text()).trim() : modal.dataset.error, {error: true});
        return false;
      }
      const incomplete = document.getElementById('incomplete-items');
      window.liveLocalMutation?.();
      const settled = new Promise(resolve => incomplete.addEventListener('htmx:afterSettle', resolve, {once: true}));
      htmx.swap(incomplete, await response.text(), {swapStyle: 'beforeend'});
      await settled;
      await new Promise(requestAnimationFrame);
      const last = incomplete.lastElementChild;
      if (last) {
        const viewportBottom = window.visualViewport
          ? window.visualViewport.offsetTop + window.visualViewport.height : innerHeight;
        const bottom = getComputedStyle(entryForm).position === 'fixed'
          ? Math.min(viewportBottom, entryForm.getBoundingClientRect().top) : viewportBottom;
        const overflow = last.getBoundingClientRect().bottom - bottom + 8;
        if (overflow > 0) scrollBy({top: overflow, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth'});
      }
      if (bulk) toast(entryForm.dataset.bulkAdded.replace('{count}', response.headers.get('X-Items-Added')));
      return true;
    } catch {
      toast(modal.dataset.error, {error: true});
      return false;
    } finally {
      entryPending = add.disabled = false;
    }
  }

  entryForm.addEventListener('submit', async event => {
    event.preventDefault();
    const text = input.value;
    clearSuggestions();
    if (await sendEntries(new URLSearchParams({text, notes})) && input.value === text) {
      input.value = notes = '';
      input.focus({preventScroll: true});
    }
  });

  let bulkDraft = '';
  document.querySelector('[data-bulk-entry]').addEventListener('click', async () => {
    if (entryPending) return;
    const {bulkTitle, bulkLabel, insert} = entryForm.dataset;
    const lines = await showDialog({title: bulkTitle, label: bulkLabel, submit: insert, multiline: true, max: 16384, value: bulkDraft});
    if (lines === null) return;
    bulkDraft = lines;
    if (await sendEntries(new URLSearchParams({lines}), true)) bulkDraft = '';
  });

  document.addEventListener('item-deleted', event => {
    const {deleted, undo, undoError} = entryForm.dataset;
    const name = new URLSearchParams('name=' + event.detail.name).get('name');
    toast(deleted + ': ' + name, {label: undo, action: async () => {
      const response = await fetch('/lists/' + itemList.dataset.checklist + '/undo', {
        method: 'POST', body: new URLSearchParams({key: event.detail.key}), headers: {'HX-Request': 'true', 'X-Client-ID': window.liveClientID || ''}
      });
      if (!response.ok || response.redirected || response.headers.has('HX-Redirect')) throw new Error(undoError);
      window.liveLocalMutation?.();
      htmx.swap('#incomplete-items', await response.text(), {swapStyle: 'beforeend'});

    }});
  });
}
const swipeMinimum = .20;
const swipeLongRight = .65;
const swipeLongLeft = .50;
let gesture, revealed, suppressClick;

function resetSwipe(row) {
  if (!row) return;
  delete row.dataset.swipe;
  delete row.dataset.swipeFull;
  delete row.dataset.dragging;
  delete row.dataset.revealed;
  row.style.removeProperty('--swipe-offset');
  if (revealed === row) revealed = null;
}

function resetSwipes() {
  resetSwipe(gesture?.row);
  resetSwipe(revealed);
  gesture = null;
}

function swipeAction(row, dx) {
  if (!row.clientWidth) return '';
  const distance = Math.abs(dx) / row.clientWidth;
  if (distance < swipeMinimum) return '';
  if (dx < 0) return 'delete';
  if (distance >= swipeLongRight) return 'edit';
  const completion = row.querySelector('.item-check,[data-swipe-completion]');
  if (!completion || completion.disabled) return '';
  return completion.checked || row.classList.contains('is-complete') ? 'reopen' : 'complete';
}

function runSwipe(row, selector) {
  resetSwipe(row);
  const control = row.querySelector(selector);
  if (!control || control.disabled) return;
  if (selector !== '.item-check,[data-swipe-completion]') {
    // Menu buttons may be hidden. Restore focus to the visible overflow control.
    row.querySelector('.action-menu summary').focus({preventScroll: true});
  }
  control.click();
}

document.addEventListener('pointerdown', event => {
  if (!event.isPrimary) { resetSwipes(); return; }
  suppressClick = null;
  const row = event.target.closest('[data-swipeable]');
  if (revealed && (revealed !== row || !event.target.closest('[data-swipe-action]'))) {
    const dismissingSame = revealed === row;
    resetSwipe(revealed);
    if (dismissingSame) {
      suppressClick = row;
      setTimeout(() => { if (suppressClick === row) suppressClick = null; }, 400);
      return;
    }
  }
  if (modal.open || !row || event.pointerType === 'mouse' ||
      event.target.closest('input,textarea,select,button:not(.item-text-btn),.action-menu,a:not(.card-link),[contenteditable],.item-notes-panel') ||
      (row.querySelector('[hx-disabled-elt]:disabled:not([hidden])') ||
       (!row.classList.contains('is-empty') && row.querySelector('[data-swipe-completion]:disabled')))) return;
  gesture = {row, id: event.pointerId, x: event.clientX, y: event.clientY, active: false};
});

document.addEventListener('pointermove', event => {
  if (!gesture || gesture.id !== event.pointerId) return;
  const {row, x, y} = gesture;
  const dx = event.clientX - x;
  const dy = event.clientY - y;
  if (!gesture.active) {
    if (Math.abs(dy) > 10 && Math.abs(dy) >= Math.abs(dx)) { gesture = null; return; }
    if (Math.abs(dx) < 12 || Math.abs(dx) < Math.abs(dy) * 1.3) return;
    gesture.active = true;
    if (row.isConnected && row.hasPointerCapture(event.pointerId) === false) row.setPointerCapture(event.pointerId);
    row.dataset.dragging = '';
  }
  const width = row.clientWidth;
  const action = swipeAction(row, dx);
  row.dataset.swipe = action;
  if (action === 'delete' && -dx >= width * swipeLongLeft) row.dataset.swipeFull = '';
  else delete row.dataset.swipeFull;
  row.style.setProperty('--swipe-offset', Math.max(-width * .7, Math.min(width * .7, dx)) + 'px');
});

function finishSwipe(event, cancelled) {
  if (!gesture || gesture.id !== event.pointerId) return;
  const {row, active, x} = gesture;
  gesture = null;
  if (!active || cancelled || !row.isConnected) { resetSwipe(row); return; }
  suppressClick = row;
  setTimeout(() => { if (suppressClick === row) suppressClick = null; }, 400);
  const dx = event.clientX - x;
  const action = swipeAction(row, dx);
  if (action === 'delete' && -dx < row.clientWidth * swipeLongLeft) {
    revealed = row;
    delete row.dataset.dragging;
    delete row.dataset.swipeFull;
    row.dataset.revealed = '';
    row.dataset.swipe = 'delete';
    row.style.setProperty('--swipe-offset', '-104px');
  } else if (action === 'delete') runSwipe(row, '[data-confirm]');
  else if (action === 'edit') runSwipe(row, '[data-input-action][data-method="PUT"]');
  else if (action) runSwipe(row, '.item-check,[data-swipe-completion]');
  else resetSwipe(row);
}

document.addEventListener('pointerup', event => {
  const action = event.target.closest('[data-swipe-action]');
  if (action && action.closest('[data-swipeable]') === revealed && event.pointerType !== 'mouse') {
    runSwipe(revealed, '[data-confirm]');
    return;
  }
  finishSwipe(event, false);
});
document.addEventListener('pointercancel', event => finishSwipe(event, true));
document.addEventListener('lostpointercapture', event => {
  if (event.target === gesture?.row) finishSwipe(event, true);
});
window.addEventListener('blur', resetSwipes);
document.addEventListener('htmx:beforeCleanupElement', event => {
  if (event.target.contains(gesture?.row) || event.target.contains(revealed)) resetSwipes();
});
document.addEventListener('click', event => {
  const row = event.target.closest('[data-swipeable]');
  if (suppressClick && row === suppressClick && event.isTrusted && !event.target.closest('[data-swipe-action]')) {
    event.preventDefault();
    event.stopPropagation();
    suppressClick = null;
    return;
  }
  if (revealed && !revealed.contains(event.target)) resetSwipe(revealed);
  if (revealed && row === revealed && event.target.closest('[data-swipe-action]')) {
    runSwipe(row, '[data-confirm]');
  } else if (row?.classList.contains('list-card') &&
      !event.target.closest('a,button,.action-menu,.swipe-actions') && !window.getSelection()?.toString()) {
    row.querySelector('.card-link').click();
  }
}, true);

const wakeButton = document.querySelector('[data-wake-lock]');
if (wakeButton && window.isSecureContext && navigator.wakeLock?.request) {
  let enabled = false;
  let pending = false;
  let lock;
  wakeButton.hidden = false;

  function showWakeState() {
    const active = Boolean(lock && !lock.released);
    wakeButton.textContent = wakeButton.dataset[active ? 'active' : enabled ? 'paused' : 'idle'];
    wakeButton.setAttribute('aria-pressed', String(active));
  }

  async function requestWakeLock() {
    if (!enabled || pending || lock || document.visibilityState !== 'visible') return;
    pending = true;
    try {
      const acquired = await navigator.wakeLock.request('screen');
      if (!enabled || document.visibilityState !== 'visible') await acquired.release();
      else {
        lock = acquired;
        acquired.addEventListener('release', () => {
          if (lock === acquired) lock = null;
          showWakeState();
        }, {once: true});
      }
    } catch {
      if (enabled && document.visibilityState === 'visible') {
        enabled = false;
        toast(wakeButton.dataset.denied, {error: true});
      }
    } finally {
      pending = false;
      showWakeState();
    }
  }

  function releaseWakeLock() {
    const acquired = lock;
    lock = null;
    acquired?.release().catch(() => {});
    showWakeState();
  }

  wakeButton.addEventListener('click', () => {
    enabled = !enabled;
    if (enabled) { showWakeState(); requestWakeLock(); }
    else releaseWakeLock();
  });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') requestWakeLock();
    else releaseWakeLock();
  });
  window.addEventListener('pagehide', () => {
    enabled = false;
    releaseWakeLock();
  });
}
