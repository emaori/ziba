// Native links, details and selects remain the fallback. One dialog
// hosts the live controls without cloning their state or tab stops.
(() => {
  const panel = document.querySelector('#choices');
  if (!window.zibaUI || !panel?.showModal) return;
  const phone = matchMedia('(max-width: 670px)');
  const options = panel.querySelector('.options');
  const close = panel.querySelector('header button');
  let active, prefix = '', timer;

  function dismiss(focus = true) {
    if (!active) return;
    const {trigger, content, parent} = active;
    active = null;
    if (panel.open) panel.close();
    else if (panel.popover) panel.hidePopover();
    document.body.append(panel);
    if (parent) parent.open = false;
    if (parent) parent.append(content);
    options.replaceChildren();
    trigger.setAttribute('aria-expanded', 'false');
    if (focus) trigger.focus({preventScroll:true});
  }
  function position() {
    if (!active || phone.matches) return;
    const trigger = active.trigger.getBoundingClientRect();
    if (panel.classList.contains('directory-dialog')) panel.style.width = bar.clientWidth + 'px';
    const strip = document.querySelector('.issue-strip');
    const inset = (strip?.getBoundingClientRect().top <= 0 ? strip.offsetHeight : 0) + 8;
    if (trigger.bottom <= inset || trigger.top >= innerHeight) return dismiss(false);
    const below = innerHeight - trigger.bottom - 14;
    const above = trigger.top - inset - 6;
    const flip = below < panel.scrollHeight + 2 && above > below;
    panel.style.maxHeight = Math.max(0, flip ? above : below) + 'px';
    panel.style.left = Math.max(8, trigger.right - panel.offsetWidth) + 'px';
    panel.style.top = (flip ? trigger.top - 6 - panel.offsetHeight : trigger.bottom + 6) + 'px';
    panel.classList.toggle('opens-up', flip);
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
    panel.setAttribute('aria-label',trigger.closest('.extras') ? trigger.getAttribute('aria-label') : heading);
    close.setAttribute('aria-label',trigger.hasAttribute('data-phone-filter')?'Cancel filters':'Close menu');
    panel.classList.toggle('directory-dialog', content.querySelector('.directory-links') !== null);
    panel.removeAttribute('style');
    options.replaceChildren(content);
    if (parent) parent.open = true;
    (parent || trigger.closest('.view-picker,.phone-source,.digest-tools') || document.querySelector('#app')).append(panel);
    if (phone.matches) {
      panel.removeAttribute('popover');
      panel.showModal();
    } else if (panel.showPopover) {
      panel.popover = 'manual';
      panel.showPopover();
    } else panel.show();
    position();
    if (!active) return;
    const current = items().find(el => el.matches('[aria-current],[aria-pressed=true],[aria-checked=true]'));
    const first = options.querySelector('input[type=search]') || items()[0];
    const target = trigger.matches('.view-choice') ? current || first : phone.matches ? close : first;
    target?.focus({preventScroll:true});
    if (target && trigger.matches('.view-choice')) panel.scrollTop = target.offsetTop - (panel.clientHeight-target.offsetHeight)/2;
  }
  // A fling on the handle must not swallow the next tap in Chromium.
  panel.querySelector('.sheet-heading').addEventListener('touchmove', event => {
    if (event.cancelable && event.touches.length === 1 && !event.target.closest('button')) event.preventDefault();
  }, {passive:false});
  // Limit dragging to the heading. Long lists still scroll and links stay tappable.
  document.addEventListener("pointerdown", event => {
    const heading = event.target.closest(".sheet-heading");
    if (!heading || event.target.closest("button") || !event.isPrimary || event.button !== 0) return;
    const panel = heading.closest("dialog");
    const start = event.clientY;
    const pointer = event.pointerId;
    heading.setPointerCapture(pointer);
    function drag(e) {
      if (e.pointerId === pointer) panel.style.translate = "0 " + Math.max(0, e.clientY - start) + "px";
    }
    function release(e) {
      if (e.pointerId !== pointer) return;
      heading.removeEventListener("pointermove", drag);
      heading.removeEventListener("pointerup", release);
      heading.removeEventListener("lostpointercapture", release);
      const shouldDismiss = e.type === "pointerup" && e.clientY - start > Math.min(72, panel.offsetHeight * .25);
      const from = panel.style.translate;
      panel.style.removeProperty("translate");
      if (!from || !panel.open) return;
      if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
        const effect = panel.animate([{ translate: from }, { translate: shouldDismiss ? "0 100%" : "0 0" }], {duration:145,easing:"cubic-bezier(.22,.65,.3,1)"});
        if (shouldDismiss) effect.onfinish = () => { if (panel.open) dismiss(); };
      } else if (shouldDismiss) dismiss();
    }
    heading.addEventListener("pointermove", drag);
    heading.addEventListener("pointerup", release);
    heading.addEventListener("lostpointercapture", release);
  });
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
    const arrow = e.key === 'ArrowDown' || e.key === 'ArrowUp';
    if (!active && arrow && e.target.matches('.digest-tools > .menu-trigger')) {
      e.preventDefault();
      e.target.click();
    }
    if (!active) return;
    if (e.key === 'Escape') { e.preventDefault(); dismiss(); return; }
    if (e.target.matches('input,textarea,select') && !(arrow && e.target.type === 'search')) return;
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const rows = items(), index = rows.indexOf(e.target);
    if (!rows.length) return;
    let next;
    if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = rows.length - 1;
    else if (e.key === 'ArrowDown') next = (index+1)%rows.length;
    else if (e.key === 'ArrowUp') next = index < 0 ? rows.length-1 : (index+rows.length-1)%rows.length;
    else if (e.key === ' ' && e.target.matches('a')) { e.preventDefault(); e.target.click(); return; }
    else if (active.trigger.matches('.view-choice') && e.key.length === 1 && e.key !== ' ') {
      clearTimeout(timer);
      prefix += e.key.toLocaleLowerCase();
      timer = setTimeout(() => { prefix = ''; }, 700);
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
    trigger.setAttribute('aria-controls','choices');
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

  function enhanceSelect(select) {
    if (select.hasAttribute('data-submit') && window.zibaUI.edited(select)) return;
    // A Statistics picker also hides its native Show or Apply action.
    const current = document.activeElement;
    if (current?.matches('[data-apply]') && current.form === select.form) return;
    // Replacing a native control drops focus even when its value is unchanged.
    const focused = current === select;
    const focusVisible = focused && select.matches(':focus-visible');
    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'view-choice menu-trigger';
    trigger.setAttribute('aria-expanded','false');
    trigger.setAttribute('aria-controls','choices');
    trigger.setAttribute('aria-haspopup','dialog');
    const label = select.getAttribute('aria-label') || select.labels[0]?.firstChild.textContent.trim() || select.name;
    function sync() {
      const current = select.selectedOptions[0]?.textContent || '';
      const text = document.createElement('span');
      text.textContent = current;
      trigger.replaceChildren(text,window.zibaUI.icon('down'));
      trigger.setAttribute('aria-label', label + ', ' + current);
    }
    trigger.onclick = () => {
      if (active?.trigger === trigger) {dismiss();return;}
      const list = document.createElement('div');
      for (const option of select.options) {
        const row = document.createElement('button');
        row.type = 'button';
        row.dataset.choice = option.index;
        const text = document.createElement('span');
        text.textContent = option.label;
        row.append(text,window.zibaUI.icon('tick'));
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
    const picker = document.createElement('div');
    picker.className = 'digest-tools view-picker';
    const wrapper = select.closest('label');
    if (wrapper?.classList.contains('list-select')) picker.classList.add('list-select');
    (wrapper || select).replaceWith(picker);
    picker.append(select);
    if (picker.closest('.report-filters')) {
      const field = document.createElement('label');
      trigger.id = 'filter-'+select.name;
      field.htmlFor = trigger.id;
      field.textContent = label;
      picker.append(field);
    }
    picker.append(trigger);
    select.addEventListener('change', sync);
    sync();
    select.hidden = true;
    if (focused) trigger.focus({focusVisible});
  }

  // The calendar and reports have native submit actions. Other pickers
  // are installed by their own controller once it can handle changes.
  document.querySelectorAll('.report-filters select[data-view]').forEach(enhanceSelect);
  const date = document.querySelector('.daypick input[type=date]');
  if (date && !date.form.querySelector('button[type=submit]:focus') &&
      ![...date.form.elements].some(window.zibaUI.edited)) {
    enhanceSelect(date.form.elements.interest);
    date.addEventListener('change', () => date.form.submit());
    date.form.querySelector('button[type=submit]').hidden = true;
  }

  function fitInterestSheet() {
    const viewport = window.visualViewport;
    if (!panel.open || !panel.classList.contains('directory-dialog') || !viewport) return;
    const bottom = viewport.scale===1 ? Math.max(0,innerHeight-viewport.height-viewport.offsetTop) : 0;
    panel.style.setProperty('--keyboard-inset',bottom+'px');
  }
  window.visualViewport?.addEventListener('resize',fitInterestSheet);
  window.visualViewport?.addEventListener('scroll',fitInterestSheet);
  const bar = document.querySelector('.section-menu');
  if (bar) {
    const links = bar.querySelector('.section-links'), directory = bar.querySelector('.directory');
    function fit() {
      links.classList.add('measured');
      const items = [...links.children];
      const focused = document.activeElement;
      for (const link of items) link.hidden = false;
      const gap = parseFloat(getComputedStyle(links).columnGap);
      const widths = items.map(link => Math.max(link.scrollWidth,link.getBoundingClientRect().width));
      directory.hidden = widths.reduce((total,width) => total+width+gap,-gap) <= bar.clientWidth;
      if (directory.hidden) {
        if (active?.parent === directory) dismiss(false);
        if (directory.contains(focused)) items[0]?.focus({preventScroll:true});
        return;
      }
      let remaining = links.clientWidth;
      for (const [i,link] of items.entries()) {
        link.hidden = i > 0 && widths[i] > remaining;
        remaining -= widths[i] + gap;
      }
      if (links.contains(focused) && focused.hidden) directory.querySelector('summary').focus({preventScroll:true});
    }
    new ResizeObserver(fit).observe(bar);
    document.fonts.ready.then(fit);
    window.addEventListener('appearance', fit);
  }
  window.zibaChoices = {show, dismiss, enhanceSelect};
})();
