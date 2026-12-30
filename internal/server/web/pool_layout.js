
// Pool layout: picking many disks, and the figures of the selection. Every
// figure comes from the server; without this script the button does the same.
const poolLayout = form => {
  const boxes = part => [...part.querySelectorAll('input[name=serial]')];
  const shown = part => boxes(part).filter(box => !box.closest('label').hidden);
  const search = form.querySelector('[data-disk-search]');
  const input = search && search.querySelector('input');
  const pickers = [...form.querySelectorAll('[data-pick-all]')];
  const part = button => button.closest('[data-disk-size]') || form;
  const number = new Intl.NumberFormat(document.documentElement.lang);
  const count = () => {
    form.querySelectorAll('[data-disk-size]').forEach(size => {
      size.querySelector('[data-size-chosen]').textContent = number.format(boxes(size).filter(box => box.checked).length);
    });
    pickers.forEach(button => {
      const disks = shown(part(button));
      const every = disks.length > 0 && disks.every(box => box.checked);
      const found = Boolean(input && input.value.trim());
      button.textContent = button.dataset[found ? (every ? 'foundNone' : 'found') : (every ? 'none' : 'all')];
      button.disabled = disks.length === 0;
    });
  };

  let running = null, timer = 0;
  const live = () => [...form.querySelectorAll('[data-figures]')];
  const update = async () => {
    const request = running = new AbortController();
    const body = new URLSearchParams(new FormData(form));
    try {
      const answer = await fetch(form.dataset.layout, { method: 'POST', body: body.toString(), headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, credentials: 'same-origin', redirect: 'error', signal: request.signal });
      if (!answer.ok) throw new Error('status');
      const fresh = new DOMParser().parseFromString(await answer.text(), 'text/html');
      if (request !== running) return;
      const focus = document.activeElement && document.activeElement.id;
      live().forEach(old => {
        const next = fresh.getElementById(old.id);
        if (!next) throw new Error('part');
        old.replaceChildren(...next.childNodes);
        old.removeAttribute('aria-busy');
      });
      if (focus && document.activeElement.id !== focus) {
        const again = document.getElementById(focus);
        if (again) again.focus({ preventScroll: true });
      }
    } catch (problem) {
      if (request !== running) return;
      // Never leave figures of an earlier selection standing.
      live().forEach(old => { old.removeAttribute('aria-busy'); });
      form.querySelector('#layout-summary').textContent = form.dataset.failed;
      form.querySelector('#layout-choice').replaceChildren();
    }
  };
  const changed = () => {
    count();
    document.querySelectorAll('[data-plan]').forEach(plan => plan.remove()); // it belongs to the earlier selection
    if (running) running.abort();
    running = null;
    live().forEach(old => old.setAttribute('aria-busy', 'true'));
    clearTimeout(timer);
    timer = setTimeout(update, 60);
  };

  form.addEventListener('change', event => { if (event.target.name) changed(); });
  pickers.forEach(button => {
    button.hidden = false;
    button.addEventListener('click', () => {
      const disks = shown(part(button));
      const all = !disks.every(box => box.checked);
      disks.forEach(box => { box.checked = all; });
      changed();
    });
  });
  if (input) {
    search.hidden = false;
    const none = search.querySelector('[data-no-match]');
    input.addEventListener('keydown', event => { if (event.key === 'Enter') event.preventDefault(); });
    input.addEventListener('input', () => {
      const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
      form.querySelectorAll('[data-disk-size]').forEach(size => {
        boxes(size).forEach(box => {
          const label = box.closest('label');
          label.hidden = !words.every(word => label.textContent.toLowerCase().includes(word));
        });
        size.hidden = shown(size).length === 0;
      });
      none.hidden = shown(form).length > 0;
      count();
    });
  }
  count();
};
document.querySelectorAll('[data-layout]').forEach(poolLayout);
// After a failed run the live view brings the step into the open page.
document.addEventListener('live-shown', event => event.target.querySelectorAll('[data-layout]').forEach(poolLayout));
