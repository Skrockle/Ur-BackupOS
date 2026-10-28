// Interactions only; authorization and validation remain in Go.
document.querySelectorAll('form[data-pending]').forEach(form => {
  form.addEventListener('submit', event => {
    if (form.dataset.busy) { event.preventDefault(); return; }
    form.dataset.busy = 'true';
    form.setAttribute('aria-busy', 'true');
    const button = event.submitter;
    if (button) { button.disabled = true; button.setAttribute('aria-label', document.body.dataset.pendingLabel); }
  });
});
window.addEventListener('pageshow', event => { if (event.persisted) window.location.reload(); });
const error = document.querySelector('[data-error]');
if (error) error.focus();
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

document.querySelectorAll('.search').forEach(form => {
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

document.querySelectorAll('[data-preferences]').forEach(controls => { controls.hidden = false; });
