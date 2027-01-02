(() => {
  const panel = document.querySelector('.stat-shell');
  if (!window.zibaUI || !panel) return;
  const page = panel.querySelector('.stat-page');
  const section = page.dataset.statSection;

  // Follow the same server-rendered links available without scripts.
  const bookmarks = page.querySelector('.history-bookmarks');
  if (bookmarks) {
    const followBookmark = () => {
      const link = document.getElementById(location.hash.slice(1));
      if (link && bookmarks.contains(link)) location.replace(link.href);
    };
    followBookmark();
    window.addEventListener('hashchange', followBookmark);
  }

  // Local controls update the same validated GET fields as a native submit.
  // Keep the other sections' independently scoped filters on sidebar links.
  function remember(fields) {
    const update = (href, prefix = '') => {
      const url = new URL(href);
      for (const [key,value] of Object.entries(fields)) {
        if (value) url.searchParams.set(prefix+key, value);
        else url.searchParams.delete(prefix+key);
      }
      return url;
    };
    for (const link of panel.querySelectorAll('.settings-side a,.settings-up')) {
      link.href = update(link.href, new URL(link.href).searchParams.get('section') === section ? '' : section+'_');
    }
    history.replaceState(history.state, '', update(location.href));
  }

  const pager = page.querySelector('.reading-pager');
  if (pager) {
    const select = pager.querySelector('[data-day-range]');
    function showDays(update) {
      const option = select.selectedOptions[0];
      const all = option.value === 'all';
      for (const row of page.querySelectorAll('[data-reading-date]')) {
        const day = row.dataset.readingDate;
        row.hidden = !all && (day < option.value || day > option.dataset.end);
      }
      for (const button of page.querySelectorAll('[data-day-group]')) {
        button.setAttribute('aria-pressed', String(button.dataset.dayGroup === option.value));
      }
      for (const button of pager.querySelectorAll('[data-day-step]')) {
        const index = select.selectedIndex + Number(button.dataset.dayStep);
        button.disabled = false;
        button.setAttribute('aria-disabled', String(all || index < 0 || index >= select.options.length-1));
      }
      const label = all ? option.label : option.dataset.range;
      pager.querySelector('[role=status]').textContent = 'Showing ' + label;
      page.querySelector('#reading-days').setAttribute('aria-label', 'Reading activity, ' + label);
      if (update) remember({days:option.value});
    }
    page.addEventListener('click', event => {
      const button = event.target.closest('[data-day-group],[data-day-step]');
      if (!button) return;
      event.preventDefault();
      if (button.getAttribute('aria-disabled') === 'true') return;
      select.value = button.dataset.dayGroup || select.options[select.selectedIndex + Number(button.dataset.dayStep)].value;
      select.dispatchEvent(new Event('change', {bubbles:true}));
    });
    select.addEventListener('change', () => showDays(true));
    showDays(window.zibaUI.edited(select));
  }

  const list = page.querySelector('.comparison-list');
  if (list) {
    const search = list.querySelector('input[type=search]');
    const sort = list.querySelector('[data-rank]');
    const empty = list.querySelector('.compare-empty');
    const ul = list.querySelector('ul');
    const rows = [...ul.children].map(item => {
      const {high,total,read} = item.dataset;
      return {item, label:item.querySelector('strong').textContent,
        high:+high,total:+total,read:+read,least:-read,share:+total ? high/total : -1};
    });
    function filter(update) {
      const q = search.value.trim();
      const order = sort.value;
      const metric = ['read','least'].includes(order) ? 'read' : order === 'total' ? 'published' : 'high';
      rows.sort((a,b) => order === 'label' ? a.label.localeCompare(b.label) :
        b[order] - a[order] || b.total - a.total || a.label.localeCompare(b.label));
      let count = 0;
      for (const row of rows) {
        row.item.hidden = !row.label.toLocaleLowerCase().includes(q.toLocaleLowerCase());
        if (!row.item.hidden) count++;
        const link = row.item.querySelector('a');
        const url = new URL(link.href);
        if (q) url.searchParams.set('q', q);
        else url.searchParams.delete('q');
        url.searchParams.set('sort', order);
        url.searchParams.set('metric', row[metric] ? metric : row.total ? 'published' : 'read');
        link.href = url;
        ul.append(row.item);
      }
      list.querySelector('.compare-key').hidden = count === 0;
      empty.hidden = count > 0;
      list.querySelector('[data-compare-count]').textContent = count + ' of ' + rows.length + ' ' + section;
      if (!update) return;
      const period = page.querySelector('[data-stat-period]').form;
      for (const [name,value] of Object.entries({q,sort:order})) {
        let field = period.elements.namedItem(name);
        if (!field) {
          field = document.createElement('input');
          field.type = 'hidden';
          field.name = name;
          period.append(field);
        }
        field.value = value;
      }
      remember({q,sort:order});
    }
    search.addEventListener('input', () => filter(true));
    sort.addEventListener('change', () => filter(true));
    search.form.addEventListener('submit', event => { event.preventDefault(); filter(true); });
    empty.addEventListener('submit', event => {
      event.preventDefault();
      search.value = '';
      filter(true);
      search.focus();
    });
    filter(window.zibaUI.edited(search) || window.zibaUI.edited(sort));
  }

  // Only the next bounded detail page is requested. Keep the existing rows,
  // their disclosure state and the native link as the failure fallback.
  const articles = page.querySelector('.compare-articles');
  if (articles) {
    const status = page.querySelector('[data-article-count]');
    function pageURL(href) {
      const url = new URL(href);
      url.hash = '';
      return url.href;
    }
    const currentURL = pageURL(location.href);
    const pageURLs = new Map([...articles.children].map(row => [row, currentURL]));
    const open = new Set(history.state?.openArticles);
    const saved = history.state?.activityReturn;
    async function batch(href, signal) {
      const url = pageURL(href);
      const response = await fetch(url, {redirect:'error', signal});
      if (!response.ok) throw new Error('Article page unavailable');
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const rows = [...doc.querySelectorAll('.compare-articles > li')];
      const ids = new Set(rows.map(row => row.querySelector('details')?.id));
      if (!rows.length || rows.length > 10 || ids.size !== rows.length ||
          [...ids].some(id => !id || document.getElementById(id))) {
        throw new Error('Article selection changed');
      }
      return {url, doc, rows};
    }
    function moreButton(link) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = link.className;
      button.dataset.compareMore = link.href;
      button.textContent = link.textContent;
      return button;
    }
    const nextLink = page.querySelector('[data-compare-more]');
    if (nextLink) nextLink.replaceWith(moreButton(nextLink));

    // A return from the retained reader may reload the document. Make the
    // originating article's bounded page the server-rendered fallback.
    articles.addEventListener('click', event => {
      const link = event.target.closest('a');
      if (!link || link.origin !== location.origin || event.ctrlKey || event.metaKey || event.shiftKey) return;
      const href = pageURLs.get(link.closest('li'));
      const item = link.closest('details');
      if (!href || !item) return;
      const activityReturn = href !== pageURLs.get(articles.firstElementChild) ?
        {id:item.id, top:item.getBoundingClientRect().top} : null;
      history.replaceState({...history.state, activityReturn}, '', href);
    });
    for (const item of articles.querySelectorAll('details')) {
      if (open.has(item.id)) item.open = true;
    }

    // Reading restores the origin's focus and position. Only a document
    // reload can lose the preceding batch and clamp that position at the top.
    // Rebuild at most one previously viewed batch, never the entire prefix.
    window.addEventListener('pageshow', async event => {
      if (history.state?.activityReturn) history.replaceState({...history.state, activityReturn:null}, '');
      if (event.persisted || !saved) return;
      const item = document.getElementById(saved.id);
      const previous = page.querySelector('#previous-articles');
      if (!item || !previous || !articles.contains(item)) return;
      const controller = new AbortController();
      const {signal} = controller;
      const cancel = () => controller.abort();
      for (const type of ['pointerdown','wheel','touchstart','keydown','pagehide','popstate','hashchange']) {
        window.addEventListener(type, cancel, {signal, passive:true});
      }
      window.addEventListener('focusin', e => {
        if (!item.contains(e.target)) cancel();
      }, {signal});
      try {
        await document.fonts.ready;
        await new Promise(requestAnimationFrame);
        await new Promise(requestAnimationFrame);
        if (signal.aborted || item.getBoundingClientRect().top + scrollY >= saved.top-1) return;
        const position = scrollY;
        const focus = document.activeElement;
        window.addEventListener('scroll', () => {
          if (scrollY !== position) cancel();
        }, {signal, passive:true});
        const prior = await batch(previous.href, signal);
        const next = prior.doc.querySelector('[data-compare-more]');
        if (signal.aborted || !next || pageURL(next.href) !== currentURL ||
            scrollY !== position || document.activeElement !== focus || !item.contains(focus) || !item.open) return;
        for (const row of prior.rows) {
          pageURLs.set(row, prior.url);
          const detail = row.querySelector('details');
          if (open.has(detail.id)) detail.open = true;
        }
        articles.prepend(...prior.rows);
        const earlier = prior.doc.querySelector('#previous-articles');
        if (earlier) previous.replaceWith(earlier);
        else previous.remove();
        scrollBy(0, item.getBoundingClientRect().top - saved.top);
      } catch {
        // A failed or stale recovery leaves the focused, usable page intact.
      } finally {
        cancel();
      }
    });
    articles.addEventListener('toggle', () => {
      const openArticles = [...articles.querySelectorAll('details[open]')].map(el => el.id);
      history.replaceState({...history.state, openArticles}, '');
    }, true);
    page.addEventListener('click', async event => {
      const more = event.target.closest('[data-compare-more]');
      if (!more || event.ctrlKey || event.shiftKey || event.altKey || event.metaKey) return;
      event.preventDefault();
      if (more.getAttribute('aria-busy') === 'true') return;
      more.setAttribute('aria-busy','true');
      try {
        const {doc, rows, url} = await batch(more.dataset.compareMore);
        const focus = rows[0].querySelector('summary');
        const again = doc.querySelector('[data-compare-more]');
        for (const row of rows) pageURLs.set(row, url);
        articles.append(...rows);
        if (again) more.replaceWith(moreButton(again));
        else more.remove();
        status.textContent = doc.querySelector('[data-article-count]').textContent;
        focus.focus({preventScroll:true});
        focus.scrollIntoView({block:'nearest'});
      } catch {
        location.assign(more.dataset.compareMore);
      }
    });
  }

  // Store identifiers and geometry, never article text or form contents.
  const key = 'ziba-stats:' + section;
  const save = (suffix, value) => {
    try { sessionStorage.setItem(key + suffix, JSON.stringify(value)); } catch {}
  };
  const read = suffix => {
    try { return JSON.parse(sessionStorage.getItem(key + suffix)); } catch { return null; }
  };
  const take = suffix => {
    const value = read(suffix);
    try { sessionStorage.removeItem(key + suffix); } catch {}
    return value;
  };
  function moveTo(el, y) {
    if (!el || !el.getClientRects().length) return;
    window.zibaUI.restoreFocus(el);
    scrollBy(0, el.getBoundingClientRect().top - Math.max(12, Math.min(innerHeight - 60, y)));
  }
  panel.addEventListener('click', event => {
    const link = event.target.closest('a');
    if (!link || link.origin !== location.origin || event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (link.matches('.compare-line,.stat-heading a,.phone-operations a')) {
      save(':row', {id:link.id, y:link.getBoundingClientRect().top});
    }
  });
  page.addEventListener('submit', event => {
    if (event.defaultPrevented) return;
    const control = event.submitter?.name ? event.submitter : [...event.target.elements].find(field => field.matches('select'));
    if (!control || control.name === 'days') return;
    event.preventDefault();
    if (control.getAttribute('aria-pressed') === 'true') return;
    const visible = control.hidden ? control.nextElementSibling : control;
    save(':control', {name:control.name, y:visible.getBoundingClientRect().top});
    const url = new URL(event.target.action);
    url.search = new URLSearchParams(new FormData(event.target, event.submitter)).toString();
    location.replace(url);
  });
  const row = !page.querySelector('.compare-metrics') && take(':row');
  const control = take(':control');
  window.addEventListener('pageshow', () => {
    if (control) {
      const field = [...page.querySelectorAll('select,button[aria-pressed=true]')].find(el => el.name === control.name);
      moveTo(field?.hidden ? field.nextElementSibling : field, control.y);
    } else if (row) moveTo(document.getElementById(row.id), row.y);
  });

  // Keep the activated disclosure or heading in view after an ordinary
  // GET, including when phone tables have replaced the original anchors.
  if (['health','usage','history'].includes(section)) {
    const centerFragment = () => {
      const target = document.getElementById(location.hash.slice(1));
      if (!target || !page.contains(target)) return;
      window.zibaUI.restoreFocus(target);
      target.scrollIntoView({block:'center'});
    };
    window.addEventListener('hashchange', centerFragment);
    if (location.hash && performance.getEntriesByType('navigation')[0]?.type !== 'back_forward') {
      // The browser may focus the fragment itself before pageshow. Once the
      // user moves on, the pending frame must not take focus or scroll back.
      const controller = new AbortController();
      const {signal} = controller;
      const cancel = () => controller.abort();
      for (const type of ['pointerdown','wheel','touchstart','keydown','pagehide','popstate','hashchange']) {
        window.addEventListener(type, cancel, {signal, passive:true});
      }
      window.addEventListener('focusin', event => {
        if (event.target.id !== location.hash.slice(1)) cancel();
      }, {signal});
      window.addEventListener('pageshow', () => {
        requestAnimationFrame(() => {
          if (signal.aborted) return;
          cancel();
          centerFragment();
        });
      }, {signal, once:true});
    }
  }

  function figureToggle(button, detail, open) {
    button.setAttribute('aria-expanded', String(open));
    detail.hidden = !open;
    save(':row:' + detail.id, open);
  }
  function disclosure(detail, label) {
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.figureToggle = '';
    button.setAttribute('aria-controls', detail.id);
    button.append(label);
    const open = read(':row:' + detail.id) === true;
    button.setAttribute('aria-expanded', String(open));
    detail.hidden = !open;
    button.addEventListener('click', () => figureToggle(button, detail, detail.hidden));
    return button;
  }

  // Native details supply the complete chart without scripts.
  for (const figure of page.querySelectorAll('details[data-figure]')) {
    const summary = figure.querySelector('summary');
    const detail = figure.querySelector('.rank-detail');
    const button = disclosure(detail, '');
    button.className = 'rank-action';
    button.setAttribute('aria-label', summary.getAttribute('aria-label'));
    button.replaceChildren(...summary.childNodes);
    figure.replaceWith(button, detail);
  }
  const library = page.querySelector('.library-summary');
  if (library) {
    library.open = read(':library') === true;
    library.addEventListener('toggle', () => save(':library',library.open));
  }

  if (window.zibaChoices) page.querySelectorAll('select[data-view]').forEach(window.zibaChoices.enhanceSelect);

  // Below the phone breakpoint, regroup the real table cells into aligned
  // primary measures and expandable facts. Keep the desktop tables intact
  // for resizing, printing and the original combined-history bookmarks.
  const reports = [...page.querySelectorAll('[data-report]')];
  if (!reports.length || section === 'history') return;
  const phone = matchMedia('(max-width: 670px)');
  const element = (tag, text, className) => {
    const el = document.createElement(tag);
    if (text) el.textContent = text;
    if (className) el.className = className;
    return el;
  };
  const numeric = cell => Number(cell.textContent.replace(/[,\s]/g,''));
  const grouped = cell => cell.textContent.replace(/[,\s]/g,'').replace(/\B(?=(\d{3})+(?!\d))/g,',');
  function phoneReport(rows, kind, title) {
    const queues = kind === 'queues';
    const tokens = kind === 'analysis' || kind === 'interest';
    const days = kind === 'collection' || kind === 'analysis';
    if (!rows[0]?.cells[1]) return element('p', rows[0]?.textContent, 'note');
    const table = element('table', '', 'phone-figures ' + (queues ? 'queue-figures' : 'phone-breakdown'));
    table.setAttribute('aria-label', title);
    const headers = queues ? ['Stage','Pending','Failed','Oldest'] :
      [days ? 'Day' : tokens ? 'Interest' : 'Source', tokens ? 'Articles' : 'Collected', tokens ? 'Tokens' : 'Stored'];
    const heading = table.createTHead().insertRow();
    for (const name of headers) {
      const th = element('th', name);
      th.scope = 'col';
      if (name === 'Oldest') th.append(element('span',' pending','visually-hidden'));
      heading.append(th);
    }
    const peak = tokens ? Math.max(1,...rows.map(row => numeric(row.cells[4]))) : 1;
    const queueBody = queues && table.createTBody();
    for (const row of rows) {
      const [name,...cells] = row.cells;
      const body = queueBody || table.createTBody();
      const main = body.insertRow();
      const th = element('th');
      th.scope = 'row';
      main.append(th);
      if (queues) {
        th.textContent = name.textContent;
        for (const cell of cells) {
          const td = main.insertCell();
          td.dataset.field = cell.dataset.label;
          td.textContent = cell.dataset.label === 'Oldest pending' ? cell.textContent : grouped(cell);
          if (cell.classList.contains('note-cell')) td.className = 'queue-failure';
        }
        continue;
      }
      main.className = 'figure-main ' + row.className;
      const primary = [cells[0], cells[tokens ? 3 : 2]];
      for (const [i,cell] of primary.entries()) {
        const td = main.insertCell();
        td.dataset.field = headers[i+1];
        const value = grouped(cell);
        if (i === 0) td.textContent = value;
        else {
          td.append(element('span',value));
          if (tokens) {
            const amount = element('i');
            amount.setAttribute('aria-hidden','true');
            amount.style.setProperty('--amount', 100 * numeric(cell)/peak + '%');
            td.append(amount);
          }
        }
      }
      const detail = body.insertRow();
      detail.className = 'figure-expanded';
      detail.id = 'figures-' + name.dataset.row;
      const facts = detail.insertCell();
      facts.colSpan = 3;
      const dl = element('dl','','report-facts');
      for (const cell of cells) {
        if (primary.includes(cell)) continue;
        const item = element('div');
        const label = cell.dataset.label === 'Duplicate' ? 'Duplicates' : cell.dataset.label;
        item.append(element('dt',label),element('dd',grouped(cell)));
        dl.append(item);
      }
      facts.append(dl);
      const target = name.querySelector('a:not([aria-expanded])');
      const label = (target || name).textContent.trim();
      const toggle = name.querySelector('a[aria-expanded]');
      const button = toggle ? toggle.cloneNode(false) : disclosure(detail, label);
      if (toggle) {
        th.className = 'statistics-date';
        button.textContent = label;
        detail.hidden = toggle.getAttribute('aria-expanded') !== 'true';
        button.setAttribute('aria-label', (detail.hidden ? 'Show' : 'Hide') + ' details and sources for ' + label);
        button.setAttribute('aria-controls', detail.id);
      }
      button.append(window.zibaUI.icon('down'));
      th.append(button);
      if (target) {
        const link = target.cloneNode(false);
        link.className = 'text-action';
        link.setAttribute('aria-label', tokens ? 'View articles for ' + label : 'Articles published on ' + label);
        link.append(tokens ? 'View articles ' : 'Published articles ', page.querySelector('#report-next').content.cloneNode(true));
        facts.append(link);
      }
      if (toggle && !detail.hidden) {
        const nested = [];
        for (let next = row.nextElementSibling; next?.classList.contains('day-source'); next = next.nextElementSibling) nested.push(next);
        facts.append(element('strong', 'Sources · ' + nested.length, 'daily-sources'),
          phoneReport(nested,'source','Sources for ' + label));
      }
    }
    return table;
  }

  const compact = new Map();
  const help = page.querySelector('[data-collection-help]');
  const desktopHelp = help?.textContent;
  function swapTables() {
    const headings = [...page.querySelectorAll('h1,h2,h3')];
    const anchor = headings.filter(el => el.getBoundingClientRect().top <= 12).at(-1);
    const offset = anchor?.getBoundingClientRect().top;
    for (const report of reports) {
      if (!compact.has(report) && phone.matches) {
        const kind = report.dataset.report;
        const rows = [...report.querySelectorAll('tbody tr:not(.day-source)')];
        const title = kind === 'analysis' ? 'Tokens by analysis day' : kind === 'collection' ? 'Collection history' : report.getAttribute('aria-label');
        compact.set(report, phoneReport(rows, kind, title));
      }
      const table = compact.get(report);
      if (phone.matches) report.replaceWith(table);
      else table?.replaceWith(report);
    }
    if (help) help.textContent = phone.matches ?
      'Last 30 active dates. Open a day for its sources and a link to articles published that day. Publication and collection dates can differ.' : desktopHelp;
    const tokens = page.querySelector('[data-token-help]');
    if (tokens) tokens.hidden = !phone.matches;
    if (anchor) scrollBy(0,anchor.getBoundingClientRect().top-offset);
  }
  swapTables();
  phone.addEventListener('change', swapTables);
})();
