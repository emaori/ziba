(() => {
  const narrow = matchMedia('(max-width:670px)');
  const reduced = matchMedia('(prefers-reduced-motion:reduce)');
  const strip = document.querySelector('.issue-strip');
  const queue = document.querySelector('[data-queue]');
  // Consume the same one-shot receipt as the inline fallback, outside layout.
  let toastTimer;
  window.zibaToast = message => {
    clearTimeout(toastTimer);
    document.querySelector('#toast')?.remove();
    const toast = document.createElement('div');
    toast.id = 'toast';
    toast.setAttribute('role','status');
    document.body.append(toast);
    requestAnimationFrame(() => {
      if (!toast.isConnected) return;
      toast.textContent = message;
      toastTimer = setTimeout(() => toast.remove(),2600);
    });
  };
  const receipt = document.querySelector('.article-notice,[data-saved]');
  if (receipt) {
    receipt.remove();
    window.addEventListener('pageshow',() => window.zibaToast(receipt.textContent),{once:true});
  }
  const inset = () => (strip?.offsetHeight || 0) + 10;
  // All effects are optional. Rendering, reading position and Undo stay synchronous.

  function allowMotion() {
    return !reduced.matches && !!Element.prototype.animate;
  }

  function playMotion(element, frames, duration, delay = 0) {
    return element.animate(frames, {
      duration, delay, fill: "backwards", easing: "cubic-bezier(.22,.65,.3,1)",
    });
  }

  // Measure the visible copy before switching views, including partial travel
  // if the user reverses direction. Keep the action under the text in sync.
  function captureSummary(fold) {
    const panel = fold.querySelector(".summary-window");
    const excerpt = fold.querySelector(".summary-excerpt");
    const text = (panel.offsetHeight ? panel : excerpt).getBoundingClientRect();
    const top = text.top - fold.getBoundingClientRect().top;
    const effects = fold.getAnimations({ subtree: true });
    for (const effect of effects) effect.cancel();
    return { height: text.height, top, reversing: effects.length > 0 };
  }

  function animateSummary(fold, open, before) {
    const panel = fold.querySelector(".summary-window");
    const excerpt = fold.querySelector(".summary-excerpt");
    const toggle = fold.querySelector(".summary-toggle");
    const bar = fold.querySelector(".summary-collapse");
    const duration = open ? 240 : 180;
    const text = (open ? panel : excerpt).getBoundingClientRect();
    const top = text.top - fold.getBoundingClientRect().top;
    // Stop interpolating beyond the viewport. The full copy is already laid out.
    const clip = height => ({
      height: Math.min(height, innerHeight) + "px", overflow: "clip", visibility: "visible",
    });
    if (open) {
      // Reveal the toolbar only in the space already cleared by the text.
      playMotion(bar, [
        { clipPath: "inset(0 0 100% 0)", opacity: 0 },
        { clipPath: "inset(0 0 0% 0)", opacity: 1 },
      ], duration);
    } else {
      // Keep showing the original paragraphs until the preview fits again.
      const hidden = { height: "0px", overflow: "clip" };
      playMotion(excerpt, [hidden, hidden], duration);
    }
    playMotion(panel, [
      { ...clip(before.height), marginTop: before.top - top + "px" },
      { ...clip(text.height), marginTop: "0px" },
    ], duration);
    if (open) {
      // The control moves to the top, freeing its old space below the preview.
      playMotion(fold, [{ paddingBottom: toggle.offsetHeight + "px" }, { paddingBottom: getComputedStyle(fold).paddingBottom }], duration);
    } else {
      // Grow the button below the moving text without overlapping its last line.
      const buttonFrame = { minHeight: "0px", overflow: "clip" };
      playMotion(toggle, [
        { ...buttonFrame, height: "0px", opacity: 0 },
        { ...buttonFrame, height: toggle.offsetHeight + "px", opacity: 1 },
      ], duration);
    }
  }

  function storyPositions() {
    const positions = new Map();
    for (const story of queue.querySelectorAll("[data-article]")) {
      positions.set(story.dataset.article, story.getBoundingClientRect());
    }
    return positions;
  }

  // Reverse the list movement from the old Undo row. When restoring a long
  // summary or jumping back from another viewport, keep the restored text still.
  function animateUndo(row, positions, notice) {
    if (!row) return;
    const rect = row.getBoundingClientRect();
    const top = Math.max(0, notice.top - rect.top);
    const bottom = Math.max(0, rect.bottom - notice.bottom);
    if (Math.max(top, bottom) > Math.min(innerHeight * .55, 360) || top + bottom >= rect.height) {
      playMotion(row, [{ opacity: 0 }, { opacity: 1 }], 160);
      return;
    }
    playMotion(row, [
      { opacity: 0, clipPath: `inset(${top}px 0 ${bottom}px 0)` },
      { opacity: 1, clipPath: "inset(0px 0 0px 0)" },
    ], 220);
    moveStories(positions, 220, 0);
  }

  function moveStories(positions, duration, delay) {
    for (const story of queue.querySelectorAll("[data-article], .caught-up")) {
      const current = story.getBoundingClientRect();
      if (current.bottom < 0 || current.top > innerHeight) continue;
      const previous = positions.get(story.dataset.article);
      if (!previous && story.hasAttribute("data-article")) continue;
      const delta = previous ? previous.top - current.top : 0;
      if (previous && Math.abs(delta) < 1) continue;
      // A long expanded story or a return to the start can span several screens.
      const short = previous && Math.abs(delta) < Math.min(innerHeight * .55, 360);
      let distance = short ? delta : Math.sign(delta) * 20;
      // Keep an incoming focus ring below the sticky strip during movement.
      if (story.contains(document.activeElement)) {
        const focus = document.activeElement.getBoundingClientRect();
        distance = Math.min(innerHeight - focus.bottom - 6, Math.max(inset() - focus.top, distance));
      }
      playMotion(story, [
        { transform: "translateY(" + distance + "px)", opacity: short ? 1 : 0 },
        { transform: "none", opacity: 1 },
      ], duration, delay);
    }
  }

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
    toggle.classList.toggle('summary-collapse',pinned);
    const label = open ? 'Collapse summary' : 'Show full summary';
    toggle.querySelector('span').textContent = label;
    toggle.setAttribute('aria-label',label+' for '+fold.closest('.story').querySelector('h2').textContent);
  }
  const measured = new WeakMap();
  function measure(copy) {
    if (!copy.clientWidth) return;
    const key = [copy.clientWidth,copy.offsetHeight,narrow.matches,document.documentElement.dataset.style,getComputedStyle(copy).lineHeight].join(':');
    if (measured.get(copy)===key) return;
    measured.set(copy,key);
    const fold = copy.closest('.summary-fold'), excerpt = fold.querySelector('.summary-excerpt');
    const toggle = fold.querySelector('.summary-toggle');
    let limit = narrow.matches ? 5 : 10;
    const paragraphs = [...copy.children];
    const lines = paragraphs.map(p => Math.round(p.offsetHeight / parseFloat(getComputedStyle(p).lineHeight)));
    toggle.hidden = lines.reduce((sum,n) => sum+n,0) <= limit;
    excerpt.replaceChildren();
    if (toggle.hidden && !fold.dataset.measured) {
      fold.dataset.measured = 'true';
      return;
    }
    fold.dataset.measured = 'true';
    if (!toggle.hidden) {
      excerpt.classList.add('measuring');
      excerpt.hidden = false;
      for (const [i,p] of paragraphs.entries()) {
        if (limit <= 0 || limit === 1 && lines[i] > 1) break;
        const part = p.cloneNode(true);
        excerpt.append(part);
        if (lines[i] > limit) { fitParagraph(part,limit); break; }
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
    const before = allowMotion() && captureSummary(fold);
    if (open) { expanded.add(id); if (!before?.reversing) fold.dataset.y = toggle.getBoundingClientRect().top; }
    else expanded.delete(id);
    display(fold,open);
    toggle.focus({preventScroll:true});
    const top = (open ? fold : toggle).getBoundingClientRect().top;
    const limit = innerHeight-toggle.offsetHeight-12;
    const y = open ? inset() : Math.max(inset(),Math.min(Number(fold.dataset.y)||limit,limit));
    if (!open || top < inset() || top > inset() + (innerHeight-inset())/2) scrollBy(0,top-y);
    history.replaceState({...history.state,summaries:[...expanded]},'');
    if (before) animateSummary(fold,open,before);
  });
  function displayNewsletter(body,open) {
    const row = body.closest('article');
    const action = row.querySelector('.inline-newsletter');
    body.open = open;
    for (const trigger of [row.querySelector('[data-newsletter]'),action]) {
      trigger.setAttribute('aria-expanded',String(open));
    }
    action.querySelector('span').textContent = open ? 'Hide newsletter' : 'Show newsletter';
  }
  document.querySelectorAll('[data-newsletter]').forEach(link => {
    const body = document.getElementById(link.hash.slice(1));
    if (!body) return;
    const action = link.closest('article').querySelector('.inline-newsletter');
    const close = body.querySelector('.close-newsletter');
    close.hidden = false;
    const heading = document.createElement('button');
    heading.type = 'button';
    heading.dataset.newsletter = '';
    heading.textContent = link.textContent;
    link.replaceWith(heading);
    link = heading;
    body.querySelector('summary').hidden = true;
    action.hidden = false;
    link.setAttribute('aria-controls',body.id);
    displayNewsletter(body,body.open);
    link.onclick = action.onclick = close.onclick = e => {
      e.preventDefault();
      displayNewsletter(body,!body.open);
      if (body.open) {
        const top = action.getBoundingClientRect().top;
        const offset = (strip?.offsetHeight || 0) + 8;
        if (top > innerHeight / 2 || top < offset) {
          scrollBy(0,top-offset);
          action.focus({preventScroll:true});
        }
      } else if (e.currentTarget === close) reveal(action);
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
    if (unread) {
      unread.dataset.unread = Number(unread.dataset.unread)-delta;
      unread.textContent = unread.dataset.unread+' unread · By reading priority';
    }
    const rows = queue.querySelectorAll('[data-article]').length;
    queue.querySelector('[data-completed]').hidden = rows !== 0;
    const range = document.querySelector('[data-range]');
    if (range) {
      const offset = Number(queue.dataset.offset);
      range.hidden = rows === 0;
      range.textContent = (offset+1)+'–'+(offset+rows)+' of '+unread.dataset.unread;
    }
    const more = document.querySelector('[data-more]');
    if (more) {
      const url = new URL(more.href);
      url.searchParams.set('offset',Number(queue.dataset.offset)+rows);
      more.href = url.href;
    }
    const top = document.querySelector('.back-to-top-link');
    if (top) top.hidden = !rows;
  }
  function headline(row) {
    return row?.querySelector('h2 a,h2 button,h2:not(:has(a,button))');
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
  function clear(row,form) {
    const positions = allowMotion() && storyPositions();
    // The previous notice may be this article's immediate sibling.
    previous?.remove();
    const next = row.nextElementSibling;
    const notice = document.createElement('div');
    notice.className = 'read-notice';
    const message = document.createElement('span');
    message.setAttribute('role','status');
    const title = row.querySelector('h2').cloneNode(true);
    title.querySelector('.visually-hidden')?.remove();
    message.textContent = 'Marked read · ' + title.textContent;
    const undo = document.createElement('button'), dismiss = document.createElement('button');
    undo.textContent = 'Undo';
    undo.dataset.undo = '';
    dismiss.dataset.dismiss = '';
    dismiss.setAttribute('aria-label','Dismiss');
    dismiss.append(window.zibaIcon('close'));
    notice.append(message,undo,dismiss);
    previous = notice;
    row.replaceWith(notice);
    updateCount(1);
    const nextHeadline = next?.matches('[data-article]') ? headline(next) : null;
    const room = innerHeight-10-inset();
    if (nextHeadline && nextHeadline.getBoundingClientRect().bottom-notice.getBoundingClientRect().top <= room) {
      reveal(nextHeadline,notice,nextHeadline);
    } else {
      reveal(undo,undo,dismiss);
    }
    followReadFocus(document.activeElement,notice);
    let finishExit;
    if (positions) {
      // The detached story remains inert until its short exit ends.
      const rect = positions.get(row.dataset.article);
      row.inert = true;
      Object.assign(row.style, {position:'fixed',left:rect.left+'px',top:rect.top+'px',
        width:rect.width+'px',pointerEvents:'none',zIndex:'3',opacity:'0'});
      queue.after(row);
      const exit = playMotion(row,[{opacity:1},{opacity:0}],85);
      playMotion(notice,[{opacity:0},{opacity:1}],150,85);
      moveStories(positions,170,85);
      // Undo is live immediately, including during the exit animation.
      finishExit = () => {
        if (!row.inert) return;
        row.remove();
        row.removeAttribute('style');
        row.inert = false;
      };
      exit.finished.then(finishExit,finishExit);
    }
    dismiss.onclick = () => {
      if (pending) return;
      notice.remove();
      previous = null;
      const fallback = nextHeadline || headline(queue.querySelector('[data-article]:last-of-type')) || document.querySelector('main');
      if (fallback) { if (fallback.matches('main')) fallback.tabIndex = -1; reveal(fallback); }
    };
    undo.onclick = () => write(form,form.action.replace(/archive$/,'unarchive'),notice,() => {
      const before = allowMotion() && storyPositions();
      const bounds = notice.getBoundingClientRect();
      const y = bounds.top;
      finishExit?.();
      notice.replaceWith(row);
      previous = null;
      updateCount(-1);
      row.querySelectorAll('.summary-copy').forEach(measure);
      const restored = headline(row);
      scrollBy(0,row.getBoundingClientRect().top-y);
      reveal(restored);
      if (before) animateUndo(row,before,bounds);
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
        const label = button.textContent.trim();
        button.textContent = button.dataset.altLabel;
        if (button.classList.contains('mark-link')) button.prepend(window.zibaIcon(read ? 'restore' : 'check'),' ');
        button.dataset.altLabel = label;
        other.action = action.replace(/(un)?archive$/,read?'unarchive':'archive');
      }
      if (row) {
        row.classList.toggle('read',read);
        row.classList.toggle('already-read',read);
        form.querySelector('button').focus({preventScroll:true});
        window.zibaToast(read ? 'Marked read' : 'Marked unread');
        return;
      }
      const marker = document.querySelector('.read-marker');
      if (marker?.contains(document.activeElement)) {
        const action = document.querySelector('.finish button');
        if (action) reveal(action);
      }
      marker?.remove();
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
    if (row.matches('.entries li, .entries tr')) return row;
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
    const row = link.closest('[data-article],.entries li, .entries tr,.compare-articles details,.reader[id]');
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
      // A late font or document load must not reclaim a user's new position.
      const controller = new AbortController();
      const {signal} = controller;
      for (const type of ['pointerdown','wheel','touchstart','keydown','pagehide']) {
        window.addEventListener(type,() => controller.abort(),{signal,passive:true});
      }
      // Apply the stored offset after the browser's native fragment jump.
      window.addEventListener('pageshow',async () => {
        await document.fonts.ready;
        measureAll();
        await new Promise(requestAnimationFrame);
        await new Promise(requestAnimationFrame);
        if (signal.aborted) return;
        controller.abort();
        if (!row || (location.hash && location.hash !== '#'+row.id)) return;
        if (!document.activeElement.matches('body,main') && !row.contains(document.activeElement)) return;
        scrollBy(0,row.getBoundingClientRect().top-saved.y);
        const control = returnControl(row,saved);
        window.zibaRestoreFocus(control);
        const bounds = control.getBoundingClientRect();
        const stripBottom = strip?.getBoundingClientRect().bottom || 0;
        if (!row.matches('.entries li, .entries tr') && (bounds.top < stripBottom+6 || bounds.bottom > innerHeight-6)) {
          keepVisible(control);
        }
      },{once:true});
    }
  } catch {}
  window.addEventListener('pageshow',e => {
    if (e.persisted && (document.querySelector('[data-article],.management') || queue)) location.reload();
  });
})();
