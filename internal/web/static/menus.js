// Native links, details and selects remain the fallback. One dialog
// hosts the live controls without cloning their state or tab stops.
(() => {
  const panel = document.querySelector('#choices');
  if (!panel?.showModal) return;
  const phone = matchMedia('(max-width: 670px)');
  const options = panel.querySelector('.options');
  const close = panel.querySelector('header button');
  let active, prefix = '', timer;

  function dismiss(focus = true) {
    if (!active) return;
    const {trigger, content, parent} = active;
    active = null;
    panel.close();
    if (parent) parent.append(content);
    options.replaceChildren();
    trigger.setAttribute('aria-expanded', 'false');
    if (focus) trigger.focus({preventScroll:true});
  }
  function position() {
    if (!active || phone.matches) return;
    const anchor = active.trigger.getBoundingClientRect();
    const x = Math.max(8, Math.min(innerWidth - panel.offsetWidth - 8, anchor.right - panel.offsetWidth));
    const below = anchor.bottom + 5;
    const y = below + panel.offsetHeight < innerHeight ? below : Math.max(8, Math.min(anchor.top - panel.offsetHeight - 5, innerHeight - panel.offsetHeight - 8));
    panel.style.inset = y + 'px auto auto ' + x + 'px';
  }
  function items() {
    return [...options.querySelectorAll('a,button:not(:disabled)')].filter(el => el.getClientRects().length);
  }
  function show(trigger, heading, content, parent) {
    dismiss(false);
    active = {trigger, content, parent};
    prefix = '';
    trigger.setAttribute('aria-expanded', 'true');
    panel.querySelector('strong').textContent = heading;
    panel.classList.toggle('directory-dialog', content.querySelector('.directory-links') !== null);
    panel.style.removeProperty('inset');
    options.replaceChildren(content);
    if (phone.matches) panel.showModal();
    else panel.show();
    position();
    const current = items().find(el => el.matches('[aria-current],[aria-pressed=true],[aria-checked=true]'));
    const target = current || items()[0] || close;
    target.focus({preventScroll:true});
    target.scrollIntoView({block:'nearest'});
  }
  panel.addEventListener('cancel', e => { e.preventDefault(); dismiss(); });
  close.onclick = () => dismiss();
  document.addEventListener('pointerdown', e => {
    if (!active || active.trigger.contains(e.target)) return;
    const r = panel.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) dismiss();
  });
  document.addEventListener('focusin', e => {
    if (active && !panel.contains(e.target) && e.target !== active.trigger) dismiss(false);
  });
  document.addEventListener('keydown', e => {
    if (!active) return;
    if (e.key === 'Escape') { e.preventDefault(); dismiss(); return; }
    if (e.target.matches('input,textarea,select') || e.altKey || e.ctrlKey || e.metaKey) return;
    const rows = items(), index = rows.indexOf(e.target);
    if (!rows.length) return;
    let next;
    if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = rows.length - 1;
    else if (e.key === 'ArrowDown') next = (index+1)%rows.length;
    else if (e.key === 'ArrowUp') next = (index+rows.length-1)%rows.length;
    else if (e.key === ' ' && e.target.matches('a')) { e.preventDefault(); e.target.click(); return; }
    else if (e.key.length === 1 && e.key !== ' ') {
      clearTimeout(timer);
      prefix += e.key.toLocaleLowerCase();
      timer = setTimeout(() => { prefix = ''; }, 600);
      next = rows.findIndex(row => row.textContent.trim().toLocaleLowerCase().startsWith(prefix));
    } else return;
    e.preventDefault();
    rows[next]?.focus();
  });
  window.addEventListener('scroll', position, {passive:true});
  window.addEventListener('resize', position);
  phone.addEventListener('change', () => dismiss());
  document.querySelectorAll('details[data-menu]').forEach(parent => {
    const trigger = parent.querySelector('summary'), content = parent.lastElementChild;
    if (!trigger || content === trigger) return;
    trigger.setAttribute('aria-haspopup','dialog');
    trigger.setAttribute('aria-expanded','false');
    trigger.onclick = e => {
      e.preventDefault();
      if (active?.trigger === trigger) { dismiss(); return; }
      const search = content.querySelector('input[type=search]');
      if (search) {
        search.oninput = () => {
          const links = [...content.querySelectorAll('a')];
          for (const link of links) link.hidden = !link.textContent.toLowerCase().includes(search.value.trim().toLowerCase());
          content.querySelector('p').hidden = links.some(link => !link.hidden);
        };
        search.value = ''; search.oninput();
      }
      show(trigger, parent.dataset.menu, content, parent);
    };
  });

  document.querySelectorAll('select[data-view]').forEach(select => {
    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'view-choice';
    trigger.setAttribute('aria-expanded','false');
    trigger.setAttribute('aria-haspopup','dialog');
    const label = select.getAttribute('aria-label') || select.labels[0]?.firstChild.textContent.trim() || select.name;
    function sync() {
      const current = select.selectedOptions[0]?.textContent || '';
      trigger.textContent = current + ' ⌄';
      trigger.setAttribute('aria-label', label + ' · ' + current);
    }
    trigger.onclick = () => {
      if (active?.trigger === trigger) {dismiss();return;}
      const list = document.createElement('div');
      for (const option of select.options) {
        const row = document.createElement('button');
        row.type = 'button';
        row.textContent = option.textContent;
        row.disabled = option.disabled;
        row.setAttribute('aria-pressed',String(option.selected));
        row.onclick = () => {
          dismiss();
          if (option.selected) return;
          select.value = option.value;
          select.dispatchEvent(new Event('change', {bubbles:true}));
          if (select.hasAttribute('data-submit')) select.form.requestSubmit();
        };
        list.append(row);
      }
      show(trigger, label, list);
    };
    select.after(trigger);
    select.hidden = true;
    select.addEventListener('change', sync);
    sync();
  });

  const bar = document.querySelector('.section-menu');
  if (bar) {
    const links = bar.querySelector('.section-links'), directory = bar.querySelector('.directory');
    function fit() {
      directory.hidden = true;
      for (const link of links.children) link.hidden = false;
      links.classList.add('measured');
      directory.hidden = links.scrollWidth <= links.clientWidth;
      if (!directory.hidden) {
        const right = links.getBoundingClientRect().right;
        let clipped = false;
        for (const link of links.children) {
          clipped ||= link.getBoundingClientRect().right > right + .5;
          link.hidden = clipped;
        }
      }
    }
    new ResizeObserver(fit).observe(bar);
    document.fonts.ready.then(fit);
    window.addEventListener('appearance', fit);
  }
  window.zibaChoices = {show, dismiss};
})();
