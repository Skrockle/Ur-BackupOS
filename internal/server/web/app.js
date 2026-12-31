// What the server sent, before anything below changes it; see the end.
document.querySelectorAll('[data-live]').forEach(part => { part.liveSent = part.outerHTML; });

// The first setup takes the time zone of this browser over.
document.querySelectorAll('[data-browser-zone]').forEach(field => { field.value = Intl.DateTimeFormat().resolvedOptions().timeZone || ''; });

// Interactions only; authorization and validation remain in Go.
// One listener for the document: a live region brings its own forms.
document.addEventListener('submit', event => {
  const form = event.target;
  if (event.defaultPrevented || !form.matches('form[data-pending]')) return;
  if (form.dataset.busy) { event.preventDefault(); return; }
  form.dataset.busy = 'true';
  form.setAttribute('aria-busy', 'true');
  const button = event.submitter;
  if (button) {
    // Disabled submitters are omitted by native serialization. Preserve the
    // one selected command before disabling; the server rejects duplicates.
    if (button.name) {
      const command = document.createElement('input');
      command.type = 'hidden'; command.name = button.name; command.value = button.value;
      form.append(command);
    }
    button.disabled = true; button.setAttribute('aria-label', document.body.dataset.pendingLabel);
  }
});
window.addEventListener('pageshow', event => { if (event.persisted) window.location.reload(); });
const error = document.querySelector('[data-error]');
if (error) { (document.querySelector('[aria-invalid="true"]') || error).focus(); }
// These host-only cookies affect presentation, never authentication or scope.
const preferenceCookie = (name, value) => {
  document.cookie = name + '=' + value + '; Path=/; Max-Age=31536000; Secure; SameSite=Strict';
};
document.querySelectorAll('[data-language]').forEach(button => {
  button.addEventListener('click', () => {
    if (!['de', 'en'].includes(button.dataset.language)) return;
    preferenceCookie('__Host-urbackupos-language', button.dataset.language);
    window.location.reload();
  });
});
document.querySelectorAll('[data-theme-choice]').forEach(button => {
  button.addEventListener('click', () => {
    const theme = button.dataset.themeChoice;
    if (!['dark', 'light', 'system'].includes(theme)) return;
    preferenceCookie('__Host-urbackupos-theme', theme);
    document.documentElement.dataset.theme = theme;
    document.querySelectorAll('[data-theme-choice]').forEach(choice => choice.setAttribute('aria-pressed', String(choice === button)));
  });
});

document.querySelectorAll('[data-palette-choice]').forEach(button => {
  button.addEventListener('click', () => {
    const palette = button.dataset.paletteChoice;
    if (!['kobalt', 'tanne', 'pflaume', 'graphit'].includes(palette)) return;
    preferenceCookie('__Host-urbackupos-palette', palette);
    document.documentElement.dataset.palette = palette;
    document.querySelectorAll('[data-palette-choice]').forEach(choice => choice.setAttribute('aria-pressed', String(choice === button)));
  });
});
// The appearance panel lies over the page: Escape or a click elsewhere closes it.
document.querySelectorAll('.display-settings').forEach(panel => {
  document.addEventListener('click', event => { if (!panel.contains(event.target)) panel.open = false; });
  panel.addEventListener('keydown', event => {
    if (event.key === 'Escape' && panel.open) { panel.open = false; panel.querySelector('summary').focus(); }
  });
});

const searches = root => root.querySelectorAll('.search').forEach(form => {
  const input = form.querySelector('input');
  let composing = false;
  input.addEventListener('compositionstart', () => { composing = true; });
  input.addEventListener('compositionend', () => { composing = false; });
  input.addEventListener('keydown', event => { if (event.key === 'Enter' && (event.isComposing || composing)) event.preventDefault(); });
  const clear = form.querySelector('[data-clear-search]');
  const reset = form.querySelector('.clear-search');
  if (clear && reset) {
    clear.hidden = false;
    reset.hidden = true;
    clear.addEventListener('click', () => {
      input.value = '';
      input.focus();
      window.location.assign(reset.href + '#q');
    });
  }
});
searches(document);

// Without script the text can still be selected and copied by hand.
const copies = root => root.querySelectorAll('[data-copy]').forEach(button => {
  button.hidden = false;
  button.addEventListener('click', async () => {
    const field = document.getElementById(button.dataset.copy);
    try { await navigator.clipboard.writeText(field.value); }
    catch { field.select(); if (!document.execCommand('copy')) return; button.focus(); }
    const label = button.textContent;
    if (label === button.dataset.copied) return;
    button.textContent = button.dataset.copied;
    document.querySelector('[data-live-say]')?.replaceChildren(button.dataset.copied);
    setTimeout(() => { button.textContent = label; }, 4000);
  });
});
copies(document);

document.querySelectorAll('[data-preferences]').forEach(controls => { controls.hidden = false; });
// One shared unsaved-input guard for every configuration form. Domain writes
// still occur only through the server-owned form/session/CSRF transaction.
const configuration = document.querySelector('[data-configuration]');
if (configuration) {
  const dialog = document.querySelector('[data-unsaved-dialog]');
  const fields = [...configuration.querySelectorAll('input:not([type=hidden]),select,textarea')];
  const fieldState = field => field.type === 'checkbox' ? field.checked : field.value;
  const baseline = fields.map(fieldState);
  let submitted = false;
  let destination = null;
  let trigger = null;
  const dirty = () => configuration.dataset.unsaved === 'true' || fields.some((field, index) => fieldState(field) !== baseline[index]);
  configuration.addEventListener('submit', () => { submitted = true; });
  window.addEventListener('beforeunload', event => {
    if (!submitted && dirty()) { event.preventDefault(); event.returnValue = ''; }
  });
  document.addEventListener('click', event => {
    const link = event.target.closest('a[href]');
    if (!link || event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || submitted || !dirty()) return;
    event.preventDefault();
    destination = link.href;
    trigger = link;
    dialog.showModal();
    dialog.querySelector('[data-keep-editing]').focus();
  });
  dialog.querySelector('[data-keep-editing]').addEventListener('click', () => dialog.close());
  dialog.addEventListener('close', () => { if (trigger) trigger.focus(); });
  dialog.querySelector('[data-discard]').addEventListener('click', () => {
    submitted = true;
    dialog.close();
    if (destination) window.location.assign(destination);
  });
}

// Shared multiline fields grow within a bounded document-flow region.
// Browsers bring only the caret into view; the area bar could cover the field.
document.addEventListener('focusin', event => {
  if (event.target.matches('textarea')) event.target.scrollIntoView({ block: 'nearest' });
});
document.querySelectorAll('textarea[data-autogrow]').forEach(field => {
  const fit = () => { field.style.height = 'auto'; field.style.height = Math.min(field.scrollHeight, parseFloat(getComputedStyle(field).maxHeight)) + 'px'; };
  field.addEventListener('input', fit); fit();
});

// Nights: one stop for the Tab key, arrow keys move between the cells, and the
// line below names the cell under the pointer or the focus.
const nights = root => root.querySelectorAll('[data-nights]').forEach(grid => {
  const rows = () => [...grid.querySelectorAll('.nights-row')].map(row => [...row.querySelectorAll('.night')].filter(cell => cell.offsetParent)).filter(row => row.length);
  const stop = cell => { grid.querySelectorAll('.night').forEach(other => { other.tabIndex = other === cell ? 0 : -1; }); };
  const start = () => { const first = rows()[0]; if (first) stop(first[first.length - 1]); };
  const show = event => { const cell = event.target.closest('.night'); if (cell) document.querySelector('[data-night-text]').textContent = cell.getAttribute('aria-label'); };
  grid.addEventListener('mouseover', show);
  grid.addEventListener('focusin', event => { show(event); const cell = event.target.closest('.night'); if (cell) stop(cell); });
  grid.addEventListener('keydown', event => {
    const move = { ArrowLeft: [0, -1], ArrowRight: [0, 1], ArrowUp: [-1, 0], ArrowDown: [1, 0] }[event.key];
    const cell = event.target.closest('.night');
    if (!move || !cell || event.ctrlKey || event.metaKey || event.altKey) return;
    const all = rows();
    const row = all.findIndex(cells => cells.includes(cell));
    const next = (all[row + move[0]] || [])[all[row].indexOf(cell) + move[1]];
    event.preventDefault();
    if (next) next.focus();
  });
  grid.firstStop = start;
  start();
});
nights(document);
['(max-width:1080px)', '(max-width:759.98px)'].forEach(width => window.matchMedia(width).addEventListener('change', () => document.querySelectorAll('[data-nights]').forEach(grid => grid.firstStop())));

// Search over the computers and pages the server listed for this viewer.
// Nothing typed here is sent or stored.
const palette = document.querySelector('[data-find-dialog]');
if (palette) {
  const input = palette.querySelector('input');
  const items = [...palette.querySelectorAll('[data-href]')];
  const none = palette.querySelector('[data-find-none]');
  const button = document.querySelector('[data-find]');
  let found = [], current = 0;
  const mark = index => {
    current = index;
    items.forEach(item => item.setAttribute('aria-selected', String(item === found[index])));
    if (found[index]) { input.setAttribute('aria-activedescendant', found[index].id); found[index].scrollIntoView({ block: 'nearest' }); }
    else input.removeAttribute('aria-activedescendant');
  };
  const search = () => {
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    found = items.filter(item => words.every(word => item.textContent.toLowerCase().includes(word))).slice(0, 12);
    items.forEach(item => { item.hidden = !found.includes(item); });
    none.hidden = found.length > 0;
    mark(0);
  };
  const open = () => {
    if (document.querySelector('dialog[open]')) return;
    input.value = ''; palette.showModal(); search(); input.focus();
  };
  const go = item => { if (item) { palette.close(); window.location.assign(item.dataset.href); } };
  button.hidden = false;
  if (/Mac|iPhone|iPad/.test(navigator.platform)) button.querySelector('kbd').textContent = '⌘ K';
  button.addEventListener('click', open);
  document.addEventListener('keydown', event => {
    if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === 'k') { event.preventDefault(); open(); }
  });
  input.addEventListener('input', search);
  input.addEventListener('keydown', event => {
    if (event.isComposing) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (found.length) mark((current + (event.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length);
    }
    if (event.key === 'Enter') { event.preventDefault(); go(found[current]); }
  });
  palette.addEventListener('click', event => {
    if (event.target === palette) palette.close();
    else go(event.target.closest('[data-href]'));
  });
}

// The server refuses a file that does not fit in the middle of the upload; the
// browser then shows no answer. So the size is checked before.
document.querySelectorAll('input[type=file][data-max-bytes]').forEach(input => {
  const form = input.form;
  const hint = document.getElementById(input.getAttribute('aria-describedby'));
  const check = () => {
    const size = [...input.files].reduce((sum, file) => sum + file.size, 0);
    return !input.files.length ? input.dataset.missing : size > Number(input.dataset.maxBytes) ? input.dataset.tooLarge : '';
  };
  const show = problem => {
    hint.textContent = problem;
    if (problem) input.setAttribute('aria-invalid', 'true'); else input.removeAttribute('aria-invalid');
  };
  input.addEventListener('change', () => show(check()));
  form.addEventListener('submit', event => {
    if (input.files.length > 1) { // the server joins the parts as they come
      const sorted = new DataTransfer();
      [...input.files].sort((a, b) => a.name < b.name ? -1 : 1).forEach(file => sorted.items.add(file));
      input.files = sorted.files;
    }
    const problem = check();
    show(problem);
    if (problem) { event.preventDefault(); event.stopImmediatePropagation(); input.focus(); }
  }, true);
});

document.querySelectorAll('[data-print]').forEach(button => { button.hidden = false; button.addEventListener('click', () => window.print()); });

// Every page with parts that change (data-live) asks for itself and replaces
// only the parts that differ. The question is read-only and does not keep the
// session alive. It waits longer the longer nothing happens, and not at all in
// a hidden tab. What somebody types, selects or has opened stays as it is.
const liveView = document.body.dataset.liveView;
if (liveView && document.querySelector('[data-live]:not(h1)')) {
  // Without a limit a question hangs for minutes when the power went away.
  const first = 2000, slow = 30000, limit = 10000;
  // The answer to a form: a reload shows the page and sends nothing again.
  if (location.pathname + location.search !== liveView) history.replaceState(null, '', liveView);
  const say = document.querySelector('[data-live-say]'), away = document.querySelector('[data-live-away]'), ended = document.querySelector('[data-live-ended]');
  let delay = first, timer = 0, asking = false, missed = 0;
  const plan = () => { clearTimeout(timer); if (!document.hidden) timer = setTimeout(ask, delay); };
  const fields = 'input:not([type=hidden]),textarea,select';
  const changed = field => field.type === 'file' ? field.files.length > 0 : field.type === 'checkbox' || field.type === 'radio' ? field.checked !== field.defaultChecked : field.tagName === 'SELECT' ? field.selectedIndex !== Math.max(0, [...field.options].findIndex(option => option.defaultSelected)) : field.value !== field.defaultValue;
  const inUse = part => {
    const selection = document.getSelection();
    return !!part.querySelector('[data-busy]') || part.contains(document.activeElement) && document.activeElement.matches(fields) || [...part.querySelectorAll(fields)].some(changed) || !!selection && !selection.isCollapsed && selection.containsNode(part, true);
  };
  const name = element => element.tagName + '|' + (element.id || element.getAttribute('href') || element.textContent.trim());
  const swap = (old, next) => {
    const open = [...old.querySelectorAll('details')].map(details => details.open);
    const scrolled = [...old.querySelectorAll('.table-wrap')].map(wrap => wrap.scrollLeft);
    const focus = old.contains(document.activeElement) ? name(document.activeElement) : '';
    old.replaceWith(document.adoptNode(next));
    searches(next);
    copies(next);
    nights(next);
    next.querySelectorAll('details').forEach((details, index) => { if (index in open) details.open = open[index]; });
    next.querySelectorAll('.table-wrap').forEach((wrap, index) => { wrap.scrollLeft = scrolled[index] || 0; });
    if (focus) [...next.querySelectorAll('a,button,summary,[tabindex]')].find(element => name(element) === focus)?.focus({ preventScroll: true });
  };
  const show = text => {
    const answer = new DOMParser().parseFromString(text, 'text/html');
    let news = false;
    answer.querySelectorAll('[data-live]').forEach(next => {
      const old = document.querySelector('[data-live="' + next.dataset.live + '"]');
      const sent = next.outerHTML;
      if (!old || old.liveSent === sent || inUse(old)) return;
      // What the page came with stays until somebody leaves it: the answer to
      // a form is not part of the state.
      if ('liveKeep' in old.dataset && !old.liveCame && !next.textContent.trim()) return;
      next.liveCame = true;
      if (next.dataset.liveText && next.dataset.liveText !== old.dataset.liveText) say.textContent = next.dataset.liveText;
      next.liveSent = sent;
      swap(old, next);
      news = true;
    });
    // data-live-busy names the seconds if the usual pace makes no sense.
    const paces = [...answer.querySelectorAll('[data-live-busy]')].map(part => Number(part.dataset.liveBusy) * 1000 || first);
    delay = paces.length ? Math.min(...paces) : news ? first : Math.min(delay * 1.5, slow);
  };
  const ask = async () => {
    if (asking) return;
    asking = true;
    try {
      const answer = await fetch(liveView, { headers: { 'X-Ubos-Live': '1' }, redirect: 'manual', cache: 'no-store', signal: AbortSignal.timeout(limit) });
      if (answer.type === 'opaqueredirect' || answer.status === 401) {
        // Signed out by time, or after a restart: the page leads to the
        // sign-in and back. What somebody typed stays until they leave.
        if (![...document.querySelectorAll(fields)].some(changed)) location.assign(liveView);
        else { away.hidden = true; ended.hidden = false; ended.querySelector('a').href = liveView; }
        return;
      }
      if (answer.status >= 500) throw new Error('no answer');
      missed = 0;
      away.hidden = true;
      if (answer.ok) show(await answer.text()); else delay = slow;
    } catch {
      if (++missed > 1) away.hidden = false;
      delay = missed < 12 ? 5000 : slow;
    } finally { asking = false; }
    plan();
  };
  document.addEventListener('visibilitychange', () => { delay = first; if (document.hidden) clearTimeout(timer); else ask(); });
  plan();
}
