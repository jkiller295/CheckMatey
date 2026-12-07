const modal = document.getElementById('app-dialog');
let finishDialog;

function showDialog({title, message = '', submit, label, value = '', multiline = false, destructive = false, max = 1024, icon, validate, action}) {
  if (modal.open) return Promise.resolve(null);
  const opener = document.activeElement;
  const menuSummary = opener?.closest('details')?.querySelector('summary');
  const form = modal.querySelector('form');
  const input = modal.querySelector(multiline ? '#dialog-lines' : '#dialog-input');
  const cancel = modal.querySelector('[data-dialog-cancel]');
  const save = modal.querySelector('[data-dialog-submit]');
  const error = modal.querySelector('#dialog-error');
  modal.querySelector('h2').textContent = title;
  modal.querySelector('#dialog-message').textContent = message;
  const emblem = modal.querySelector('#dialog-icon');
  emblem.textContent = icon || (destructive ? '!' : '');
  emblem.hidden = !emblem.textContent;
  for (const field of form.querySelectorAll('input,textarea')) {
    const fieldLabel = form.querySelector('label[for="' + field.id + '"]');
    field.hidden = fieldLabel.hidden = !label || field !== input;
    field.disabled = field.hidden;
    field.required = !field.hidden;
    fieldLabel.textContent = label || '';
  }
  input.value = value;
  input.maxLength = max;
  input.setCustomValidity('');
  input.oninput = () => input.setCustomValidity('');
  error.hidden = true;
  save.textContent = submit;
  save.toggleAttribute('data-destructive', destructive);
  save.disabled = cancel.disabled = false;
  let result = null;
  let busy = false;
  return new Promise(resolve => {
    finishDialog = () => { if (!busy) modal.close(); };
    modal.oncancel = event => { if (busy) event.preventDefault(); };
    modal.onclose = () => {
      const focus = opener?.getClientRects().length ? opener : menuSummary;
      if (focus instanceof HTMLElement && focus.isConnected) focus.focus({preventScroll: true});
      resolve(result);
    };
    form.onsubmit = async event => {
      event.preventDefault();
      if (busy) return;
      const answer = label ? input.value.trim() : true;
      const invalid = label && (!answer ? modal.dataset.error : validate?.(answer));
      if (invalid) {
        input.setCustomValidity(invalid);
        input.reportValidity();
        return;
      }
      if (action) {
        busy = save.disabled = cancel.disabled = true;
        error.hidden = true;
        try {
          await action(answer);
        } catch (failure) {
          error.textContent = failure.message || modal.dataset.error;
          error.hidden = false;
          busy = save.disabled = cancel.disabled = false;
          input.focus();
          return;
        }
        busy = false;
      }
      result = answer;
      modal.close();
    };
    resetSwipes();
    modal.showModal();
    if (destructive) cancel.focus();
    else if (label) { input.focus(); input.select(); }
    else save.focus();
  });
}

modal.querySelector('[data-dialog-cancel]').addEventListener('click', () => finishDialog?.());

const notifications = document.getElementById('toasts');
const notices = new Map();

function toast(message, {error = false, action, label} = {}) {
  const key = action || (error ? 'error:' : 'success:') + message;
  const existing = notices.get(key);
  if (existing) {
    clearTimeout(existing.timer);
    if (!error) existing.timer = setTimeout(existing.dismiss, 3000);
    return;
  }
  if (!action && !error) {
    const ordinary = [...notices.entries()].filter(([key]) => typeof key === 'string' && key.startsWith('success:'));
    if (ordinary.length >= 2) ordinary[0][1].dismiss();
  }
  const entry = document.createElement('div');
  entry.className = error ? 'toast toast-error' : 'toast';
  const text = document.createElement('span');
  text.textContent = message;
  entry.append(text);
  const notice = {dismiss() {
    clearTimeout(notice.timer);
    notices.delete(key);
    entry.remove();
  }};
  notices.set(key, notice);
  if (action || error) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn-ghost-sm';
    button.textContent = action ? label : '×';
    if (error) button.setAttribute('aria-label', modal.dataset.close);
    button.addEventListener('click', async () => {
      notice.dismiss();
      if (action) {
        try { await action(); } catch (failure) { toast(failure.message || modal.dataset.error, {error: true}); }
      }
    });
    entry.append(button);
  }
  notifications.append(entry);
  if (!error) notice.timer = setTimeout(notice.dismiss, action ? 5000 : 3000);
}

async function requestWithDuplicates(url, method, body, confirmLabel) {
  while (true) {
    const response = await fetch(url, {method, body, headers: {'HX-Request': 'true', 'X-Client-ID': window.liveClientID || ''}});
    if (response.status !== 409 || !response.headers.get('Content-Type')?.includes('application/json')) return response;
    const duplicates = await response.json();
    const {duplicateTitle, duplicateMessage, addAnyway} = modal.dataset;
    const decision = await showDialog({title: duplicateTitle, message: duplicateMessage + ' ' + duplicates.join(', '), submit: confirmLabel || addAnyway});
    if (!decision) return null;
    for (const duplicate of duplicates) body.append('allow_duplicate', duplicate);
  }
}

async function submitFragment(url, method, body, target, confirmLabel = '', success = '') {
  const response = confirmLabel
    ? await requestWithDuplicates(url, method, body, confirmLabel)
    : await fetch(url, {method, body, headers: {'HX-Request': 'true', 'X-Client-ID': window.liveClientID || ''}});
  if (!response) return;
  const redirect = response.headers.get('HX-Redirect') || (response.redirected ? response.url : '');
  if (redirect) {
    if (success) {
      try { sessionStorage.setItem('checklist-saved', success); } catch {}
    }
    location.assign(redirect);
    return;
  }
  const text = await response.text();
  if (!response.ok) {
    const error = new DOMParser().parseFromString(text, 'text/html').querySelector('.error-msg');
    throw new Error(error?.textContent || modal.dataset.error);
  }
  window.liveLocalMutation?.();
  if (target) htmx.swap(target, text, {swapStyle: 'outerHTML'}, {contextElement: target});
  if (success) toast(success);
}

try {
  const success = sessionStorage.getItem('checklist-saved');
  if (success) {
    sessionStorage.removeItem('checklist-saved');
    toast(success);
  }
} catch {}

document.addEventListener('click', async event => {
  const button = event.target.closest('[data-input-action]');
  if (!button) return;
  const {inputAction, title, label, submit, value, field, target, method, success} = button.dataset;
  if (field === 'text' && method === 'PUT') {
    if (button.disabled) return;
    const answer = await showDialog({title, label, submit, value});
    if (answer === null) return;
    button.disabled = true;
    try {
      await submitFragment(inputAction, method, new URLSearchParams({text: answer}), target, submit);
    } catch (error) {
      toast(error.message || modal.dataset.error, {error: true});
    } finally {
      button.disabled = false;
    }
    return;
  }
  showDialog({title, label, submit, value, max: inputAction === '/profiles' ? 80 : 1024,
    action: answer => submitFragment(inputAction, method || 'POST', new URLSearchParams({[field]: answer}), target, '', success)});
});

const confirmed = new WeakSet();
document.addEventListener('htmx:confirm', event => {
  const button = event.detail.elt;
  if (!button.dataset.confirm || confirmed.has(button)) return;
  event.preventDefault();
  const {confirm, subject, title, submit} = button.dataset;
  showDialog({title, submit, destructive: true, message: subject ? confirm + ' ' + subject : confirm})
    .then(answer => {
      if (!answer || !button.isConnected) return;
      confirmed.add(button);
      event.detail.issueRequest(true);
      confirmed.delete(button);
    });
});

document.addEventListener('submit', event => {
  const form = event.target;
  if (!form.matches('.restore-form')) return;
  event.preventDefault();
  if (form.dataset.pending) return;
  const {title, confirm, submit, confirmLabel} = form.dataset;
  showDialog({title, message: confirm, submit, label: confirmLabel, destructive: true,
    validate: answer => answer === 'RESTORE' ? '' : confirmLabel,
    action: async () => {
    form.dataset.pending = 'true';
    try { await submitFragment(form.action, 'POST', new FormData(form), null, '', form.dataset.success); }
    finally { delete form.dataset.pending; }
  }});
});

document.addEventListener('htmx:afterRequest', event => {
  if (event.detail.failed) toast(modal.dataset.error, {error: true});
});
document.addEventListener('htmx:beforeRequest', event => {
  const success = event.detail.elt.dataset.success;
  if (success) event.detail.xhr.addEventListener('load', () => {
    if (event.detail.xhr.status >= 200 && event.detail.xhr.status < 300) toast(success);
  }, {once: true});
});

document.querySelector('[data-backup]')?.addEventListener('click', async event => {
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  const link = event.currentTarget;
  if (link.dataset.pending) return;
  link.dataset.pending = 'true';
  try {
    const response = await fetch(link.href);
    const filename = response.headers.get('Content-Disposition')?.match(/filename="([^"]+)"/)?.[1];
    if (!response.ok || !filename) throw new Error();
    const url = URL.createObjectURL(await response.blob());
    const download = document.createElement('a');
    download.href = url;
    download.download = filename;
    download.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast(link.dataset.backup);
  } catch {
    toast(modal.dataset.error, {error: true});
  } finally {
    delete link.dataset.pending;
  }
});
