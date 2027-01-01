(() => {
  const narrow = matchMedia('(max-width:670px)');
  const reduced = matchMedia('(prefers-reduced-motion:reduce)');
  const strip = document.querySelector('.issue-strip');
  const queue = document.querySelector('[data-queue]');
  const inset = () => (strip?.offsetHeight || 0) + 10;
  const motion = (el,frames,duration) => {
    if (!reduced.matches && el.animate) return el.animate(frames, {duration,easing:'cubic-bezier(.22,.65,.3,1)'}).finished.catch(() => {});
  };
  if (strip) new ResizeObserver(() => document.documentElement.style.setProperty('--strip-height',strip.offsetHeight + 'px')).observe(strip);

  // The full copy stays measurable but inert while a clipped preview is visible.
  const expanded = new Set(history.state?.summaries || []);
  function fitParagraph(p,lines) {
    const words = p.textContent.trim().split(/\s+/);
    const height = Math.round(parseFloat(getComputedStyle(p).lineHeight)*lines);
    let lo = 0, hi = words.length;
    while (lo < hi) {
      const mid = Math.ceil((lo+hi)/2);
      p.textContent = words.slice(0,mid).join(' ') + '…';
      if (p.offsetHeight <= height) lo = mid;
      else hi = mid-1;
    }
    p.textContent = words.slice(0,lo).join(' ') + '…';
  }
  function display(fold,open) {
    const toggle = fold.querySelector('.summary-toggle');
    const panel = fold.querySelector('.summary-window');
    fold.querySelector('.summary-excerpt').hidden = open;
    panel.classList.toggle('folded',!open);
    panel.inert = !open;
    const pinned = open && !toggle.hidden;
    if (pinned && fold.firstElementChild !== toggle) fold.prepend(toggle);
    if (!pinned && fold.lastElementChild !== toggle) fold.append(toggle);
    toggle.setAttribute('aria-expanded',String(open));
    toggle.textContent = open ? 'Collapse summary ↑' : 'Show full summary ↓';
  }
  function measure(copy) {
    if (!copy.clientWidth) return;
    const fold = copy.closest('.summary-fold'), excerpt = fold.querySelector('.summary-excerpt');
    const toggle = fold.querySelector('.summary-toggle');
    let limit = narrow.matches ? 5 : 10;
    const paragraphs = [...copy.children];
    const lines = paragraphs.map(p => Math.round(p.offsetHeight / parseFloat(getComputedStyle(p).lineHeight)));
    toggle.hidden = lines.reduce((sum,n) => sum+n,0) <= limit;
    excerpt.replaceChildren();
    if (!toggle.hidden) {
      excerpt.classList.add('measuring');
      excerpt.hidden = false;
      for (const [i,p] of paragraphs.entries()) {
        const part = p.cloneNode(true);
        excerpt.append(part);
        if (lines[i] >= limit) { fitParagraph(part,limit); break; }
        limit -= lines[i];
      }
      excerpt.classList.remove('measuring');
    }
    display(fold,toggle.hidden || expanded.has(toggle.getAttribute('aria-controls')));
  }
  const sizes = new ResizeObserver(entries => entries.forEach(entry => measure(entry.target)));
  const measureAll = () => document.querySelectorAll('.summary-copy').forEach(measure);
  document.querySelectorAll('.summary-copy').forEach(copy => sizes.observe(copy));
  narrow.addEventListener('change',measureAll);
  window.addEventListener('appearance',measureAll);
  document.fonts.ready.then(measureAll);
  document.addEventListener('click',e => {
    const toggle = e.target.closest('.summary-toggle');
    if (!toggle) return;
    const fold = toggle.closest('.summary-fold');
    const id = toggle.getAttribute('aria-controls');
    const open = !expanded.has(id);
    const height = fold.offsetHeight;
    if (open) { expanded.add(id); fold.dataset.y = toggle.getBoundingClientRect().top; }
    else expanded.delete(id);
    display(fold,open);
    const y = open ? inset() : Math.max(inset(),Math.min(innerHeight-55,Number(fold.dataset.y)||innerHeight/2));
    toggle.focus({preventScroll:true});
    const top = (open ? fold : toggle).getBoundingClientRect().top;
    if (!open || top < inset() || top > innerHeight/2) scrollBy(0,top-y);
    history.replaceState({...history.state,summaries:[...expanded]},'');
    motion(fold,[{height:height+'px',overflow:'clip'},{height:fold.offsetHeight+'px',overflow:'clip'}],open?240:180);
  });
  function displayNewsletter(body,open) {
    const row = body.closest('article');
    const action = row.querySelector('.inline-newsletter');
    body.open = open;
    for (const trigger of [row.querySelector('[data-newsletter]'),action]) {
      trigger.setAttribute('aria-expanded',String(open));
    }
    action.textContent = open ? 'Hide newsletter' : 'Read newsletter';
  }
  document.querySelectorAll('[data-newsletter]').forEach(link => {
    const body = document.getElementById(link.hash.slice(1));
    if (!body) return;
    const action = link.closest('article').querySelector('.inline-newsletter');
    body.querySelector('summary').hidden = true;
    action.hidden = false;
    link.setAttribute('aria-controls',body.id);
    displayNewsletter(body,body.open);
    link.onclick = action.onclick = e => {
      e.preventDefault();
      displayNewsletter(body,!body.open);
      if (e.currentTarget === action && body.open) body.scrollIntoView({block:'start'});
    };
  });

  // One write in flight prevents out-of-order responses or a disappearing
  // Undo target. Commit the visual change only after an exact acknowledgement.
  let pending = false, previous;
  function updateCount(delta) {
    const read = document.querySelector('[data-read]');
    if (read) {
      read.textContent = Number(read.textContent)+delta;
      strip.querySelector('progress').value = Number(read.textContent);
    }
    const unread = document.querySelector('[data-unread]');
    if (unread) unread.textContent = Number(unread.textContent)-delta;
    const rows = queue.querySelectorAll('[data-article]').length;
    queue.querySelector('[data-completed]').hidden = rows !== 0;
    const more = document.querySelector('[data-more]');
    if (more) {
      const url = new URL(more.href);
      url.searchParams.set('offset',Number(queue.dataset.offset)+rows);
      more.href = url.href;
    }
    const top = document.querySelector('.back-to-top');
    if (top) top.hidden = !rows;
  }
  function headline(row) {
    return row?.querySelector('h2 a,h2:not(:has(a))');
  }
  // Keep the focus outline clear of both the sticky strip and the viewport
  // edge. Long notices can scroll away above their buttons.
  function reveal(node,first=node,last=node) {
    node.focus({preventScroll:true});
    keepVisible(first,last);
  }
  function keepVisible(first,last=first) {
    const top = first.getBoundingClientRect().top;
    const bottom = last.getBoundingClientRect().bottom;
    const lower = innerHeight-10;
    if (top < inset() || bottom-top > lower-inset()) scrollBy(0,top-inset());
    else if (bottom > lower) scrollBy(0,bottom-lower);
  }
  // The mark chooses focus once. A new line wrap or zoom can move that
  // same control out of view. Release it on intentional scrolling, not on
  // browser anchoring or our own scroll adjustments.
  function followReadFocus(target,notice) {
    const controller = new AbortController();
    const options = {signal:controller.signal,passive:true};
    let frame;
    function settle() {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        frame = requestAnimationFrame(() => {
          if (document.activeElement === target) keepVisible(target);
          else release();
        });
      });
    }
    const observer = new ResizeObserver(settle);
    function release() {
      controller.abort();
      observer.disconnect();
      cancelAnimationFrame(frame);
    }
    for (const element of [strip,queue,notice,target.closest('h2')]) {
      if (element) observer.observe(element);
    }
    window.addEventListener('resize',settle,options);
    document.fonts.addEventListener('loadingdone',settle,options);
    target.addEventListener('blur',release,options);
    window.addEventListener('pagehide',release,options);
    window.addEventListener('wheel',e => { if (!e.ctrlKey && e.deltaY) release(); },options);
    window.addEventListener('touchmove',e => { if (e.touches.length === 1) release(); },options);
    window.addEventListener('keydown',e => {
      if (['PageUp','PageDown','Home','End','ArrowUp','ArrowDown',' '].includes(e.key)) release();
    },options);
  }
  async function clear(row,form) {
    row.inert = true;
    await motion(row,[{opacity:1},{opacity:0}],85);
    // The previous notice may be this article's immediate sibling.
    previous?.remove();
    const next = row.nextElementSibling;
    const original = next?.getBoundingClientRect().top;
    const notice = document.createElement('div');
    notice.className = 'read-notice';
    const message = document.createElement('span');
    message.setAttribute('role','status');
    const title = row.querySelector('h2').cloneNode(true);
    title.querySelector('.visually-hidden')?.remove();
    message.textContent = 'Marked read · ' + title.textContent;
    const undo = document.createElement('button'), dismiss = document.createElement('button');
    undo.textContent = 'Undo'; dismiss.textContent = 'Dismiss';
    notice.append(message,undo,dismiss);
    previous = notice;
    row.replaceWith(notice);
    updateCount(1);
    const nextHeadline = next?.matches('[data-article]') ? headline(next) : null;
    const room = innerHeight-10-inset();
    if (nextHeadline && nextHeadline.getBoundingClientRect().bottom-notice.getBoundingClientRect().top <= room) {
      reveal(nextHeadline,notice,nextHeadline);
      const shift = Math.min(innerHeight*.3,original-next.getBoundingClientRect().top,
        innerHeight-10-nextHeadline.getBoundingClientRect().bottom);
      if (shift > 0) motion(next,[{transform:'translateY('+shift+'px)'},{transform:'none'}],170);
    } else {
      reveal(undo,undo,dismiss);
    }
    followReadFocus(document.activeElement,notice);
    motion(notice,[{opacity:0},{opacity:1}],150);
    dismiss.onclick = () => {
      if (pending) return;
      notice.remove();
      previous = null;
      const fallback = nextHeadline || headline(queue.querySelector('[data-article]:last-of-type')) || document.querySelector('main');
      if (fallback) { if (fallback.matches('main')) fallback.tabIndex = -1; reveal(fallback); }
    };
    undo.onclick = () => write(form,form.action.replace(/archive$/,'unarchive'),notice,() => {
      const y = notice.getBoundingClientRect().top;
      notice.replaceWith(row);
      previous = null;
      row.inert = false;
      updateCount(-1);
      row.querySelectorAll('.summary-copy').forEach(measure);
      const restored = headline(row);
      scrollBy(0,restored.getBoundingClientRect().top-Math.max(inset(),Math.min(y,innerHeight*.45)));
      reveal(restored);
      const large = row.offsetHeight > innerHeight*.7 || restored.getBoundingClientRect().top < inset()+16;
      motion(row,[{opacity:0,transform:large?'none':'translateY(-16px)'},{opacity:1,transform:'none'}],large?160:220);
    });
  }
  async function write(form,url,host,success) {
    if (pending) return;
    pending = true;
    host.querySelector('.action-error')?.remove();
    host.setAttribute('aria-busy','true');
    try {
      const response = await fetch(url,{method:'POST',body:new FormData(form),headers:{'X-Ziba-Async':'1'},redirect:'error'});
      if (response.status !== 204) throw Error();
      await success();
    } catch {
      const error = document.createElement('span');
      error.className = 'action-error';
      error.setAttribute('role','alert');
      error.textContent = 'Could not confirm the update. Try again or reload to check.';
      host.append(error);
    } finally { pending = false; host.removeAttribute('aria-busy'); }
  }
  document.addEventListener('submit',e => {
    const form = e.target;
    if (!form.matches('form.inline')) return;
    e.preventDefault();
    write(form,form.action,form,() => {
      const row = form.closest('[data-article]');
      if (queue && row) return clear(row,form);
      const read = form.action.endsWith('/archive');
      const action = form.action;
      for (const other of document.querySelectorAll('form.inline')) {
        if (other.action !== action) continue;
        const button = other.querySelector('button');
        [button.textContent,button.dataset.altLabel] = [button.dataset.altLabel,button.textContent];
        [button.title,button.dataset.altTitle] = [button.dataset.altTitle,button.title];
        other.action = action.replace(/(un)?archive$/,read?'unarchive':'archive');
      }
      row?.classList.toggle('read',read);
      document.querySelector('.read-marker')?.remove();
    });
  });

  // Remember identifiers and geometry, never article text or form data.
  // Statistics can canonicalize its query on return from an action.
  const returnKey = 'ziba-return';
  function destination(url) {
    const page = new URL(url,location.href);
    page.searchParams.sort();
    return page.pathname + page.search;
  }
  function usable(element) {
    return element?.getClientRects().length && getComputedStyle(element).visibility === 'visible'
      && !element.closest('[inert]');
  }
  function returnControl(row,saved) {
    if (row.matches('.entries article')) return row;
    const origin = saved.more ? row.querySelector('.extras summary') :
      [...row.querySelectorAll('a')].filter(a => a.pathname === saved.path)[saved.index];
    if (usable(origin)) return origin;
    const visible = [...row.querySelectorAll('a,button:enabled,summary')].find(el => {
      if (!usable(el)) return false;
      const rect = el.getBoundingClientRect();
      return rect.top >= inset() && rect.bottom <= innerHeight-10;
    });
    return visible || headline(row) || row.querySelector('summary,h1') || row;
  }
  document.addEventListener('click',e => {
    const link = e.target.closest('a');
    if (!link || link.origin !== location.origin || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (link.closest('#choices')) window.zibaChoices?.dismiss();
    const row = link.closest('[data-article],.entries article,.compare-articles details,.reader[id]');
    if (!row || link.hasAttribute('data-newsletter')) return;
    const more = Boolean(link.closest('.extras'));
    const index = [...row.querySelectorAll('a')].filter(a => a.pathname === link.pathname).indexOf(link);
    const back = destination(new URL(link.href).searchParams.get('return_to') || location.href);
    try {
      const newsletters = [...document.querySelectorAll('details.newsletter[open]')].map(body => body.id);
      sessionStorage.setItem(returnKey,JSON.stringify({back,id:row.id,y:row.getBoundingClientRect().top,
        more,path:link.pathname,index,summaries:[...expanded],newsletters}));
    } catch {}
  });
  try {
    const saved = JSON.parse(sessionStorage.getItem(returnKey));
    // Keep only the current return trip, including validation retries. A
    // reader report that finishes at its report detail has no return trip.
    if (saved && location.pathname !== saved.path) sessionStorage.removeItem(returnKey);
    if (saved && saved.back === destination(location.href)) {
      saved.summaries.forEach(id => expanded.add(id));
      for (const id of saved.newsletters || []) {
        const body = document.getElementById(id);
        if (body?.matches('details.newsletter')) displayNewsletter(body,true);
      }
      const row = document.getElementById(saved.id);
      if (row?.matches('.compare-articles details')) row.open = true;
      // Apply the stored offset after the browser's native fragment jump.
      window.addEventListener('pageshow',async () => {
        await document.fonts.ready;
        measureAll();
        await new Promise(requestAnimationFrame);
        await new Promise(requestAnimationFrame);
        if (!row || (location.hash && location.hash !== '#'+row.id)) return;
        if (document.activeElement !== document.body && !row.contains(document.activeElement)) return;
        scrollBy(0,row.getBoundingClientRect().top-saved.y);
        const control = returnControl(row,saved);
        control.focus({preventScroll:true});
        const bounds = control.getBoundingClientRect();
        const stripBottom = strip?.getBoundingClientRect().bottom || 0;
        if (!row.matches('.entries article') && (bounds.top < stripBottom+6 || bounds.bottom > innerHeight-6)) {
          keepVisible(control);
        }
        // Announce the server-confirmed result after focus settles, without
        // removing the visible text or moving the controls.
        const notice = row.querySelector('.article-notice');
        if (notice) notice.replaceChildren(notice.textContent);
      },{once:true});
    }
  } catch {}
  window.addEventListener('pageshow',e => {
    if (e.persisted && (document.querySelector('[data-article],.management') || queue)) location.reload();
  });
})();
