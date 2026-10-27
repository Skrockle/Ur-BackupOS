// Interactions only; authorization and validation remain in Go.
document.querySelectorAll('form[data-pending]').forEach(form => {
  form.addEventListener('submit', event => {
    if (form.dataset.busy) { event.preventDefault(); return; }
    form.dataset.busy = 'true';
    form.setAttribute('aria-busy', 'true');
    const button = event.submitter;
    if (button) { button.disabled = true; button.textContent = 'Wird verarbeitet …'; }
  });
});
window.addEventListener('pageshow', event => { if (event.persisted) window.location.reload(); });
const error = document.querySelector('[data-error]');
if (error) error.focus();
