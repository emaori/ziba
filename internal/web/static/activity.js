(() => {
  const page = document.querySelector('.statistics');
  if (!page) return;
  const section = page.dataset.statSection;

  // Follow the same server-rendered link available without scripts.
  const bookmarks = page.querySelector('.history-bookmarks');
  if (bookmarks) {
    const followBookmark = () => {
      const link = document.getElementById(location.hash.slice(1));
      if (link && bookmarks.contains(link)) location.replace(link.href);
    };
    followBookmark();
    window.addEventListener('hashchange', followBookmark);
  }

  const search = page.querySelector('input[type=search]');
  const list = page.querySelector('.compare-list');
  if (search && list) {
    const empty = page.querySelector('.compare-empty');
    const count = page.querySelector('[data-compare-count]');
    const filter = () => {
      let matches = 0;
      const term = search.value.trim();
      const setSearch = (url, name) => {
        if (term) url.searchParams.set(name, term);
        else url.searchParams.delete(name);
        return url;
      };
      for (const row of list.children) {
        row.hidden = !row.querySelector('strong').textContent.toLowerCase().includes(term.toLowerCase());
        if (!row.hidden) matches++;
        const link = row.querySelector('a');
        link.href = setSearch(new URL(link.href), 'q');
      }
      for (const link of page.querySelectorAll('.settings-nav a,.back')) {
        const url = new URL(link.href);
        link.href = setSearch(url, url.searchParams.get('section') === section ? 'q' : section + '_q');
      }
      const period = page.querySelector('select[name=period]').form;
      let field = period.elements.namedItem('q');
      if (!field) {
        field = document.createElement('input');
        field.type = 'hidden';
        field.name = 'q';
        period.append(field);
      }
      field.value = term;
      count.textContent = matches + ' of ' + list.children.length + ' ' + section;
      empty.hidden = matches > 0;
      history.replaceState(history.state, '', setSearch(new URL(location.href), 'q'));
    };
    search.addEventListener('input', filter);
    empty.querySelector('a').onclick = event => {
      event.preventDefault();
      search.value = '';
      filter();
      search.focus();
    };
    if (page.querySelector('select[name=sort]').hidden) search.form.querySelector('button[type=submit]').hidden = true;
  }

  // Restore focus after full GET navigations and after a return from a report.
  // Keep only element identifiers and geometry, never text or article bodies.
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
    el.focus({preventScroll:true});
    scrollBy(0, el.getBoundingClientRect().top - Math.max(12, Math.min(innerHeight - 60, y)));
  }
  page.addEventListener('click', event => {
    const link = event.target.closest('a');
    if (!link || link.origin !== location.origin || event.ctrlKey || event.metaKey || event.shiftKey) return;
    const detail = link.closest('.compare-articles details');
    const target = detail?.querySelector('summary') || link;
    if (detail || link.matches('.compare-row,.stat-heading a,.phone-admin a')) {
      save(detail ? ':article' : ':row', {id:detail?.id || link.id, y:target.getBoundingClientRect().top});
    }
    if (link.matches('[data-day-group]') && section === 'reading') {
      save(':control', {name:'chart', y:link.getBoundingClientRect().top});
    }
  });
  page.addEventListener('submit', event => {
    const control = event.submitter?.name ? event.submitter : event.target.querySelector('select');
    if (!control) return;
    const visible = control.hidden ? control.nextElementSibling : control;
    save(':control', {name:control.name, y:visible.getBoundingClientRect().top});
  });

  // The unenhanced table includes every labelled value. On narrow screens
  // collapse secondary measures in place, keeping the date links untouched.
  const primary = ['Collected', 'Stored', 'Articles', 'Total tokens'];
  for (const row of page.querySelectorAll('.figures-table tbody tr')) {
    if (row.cells.length < 6) continue;
    const label = row.cells[0].textContent.trim();
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'row-toggle';
    button.setAttribute('aria-label', 'Details for ' + label);
    const key = ':row:' + row.cells[0].dataset.row;
    button.setAttribute('aria-expanded', String(read(key) === true));
    button.onclick = () => {
      const open = button.getAttribute('aria-expanded') !== 'true';
      button.setAttribute('aria-expanded', String(open));
      save(key, open);
    };
    for (const cell of row.querySelectorAll('[data-field]')) {
      if (!primary.includes(cell.dataset.field)) cell.dataset.secondary = '';
    }
    row.cells[0].append(button);
  }

  // Preserve open numeric disclosures when changing chart measure or display.
  const figures = [...page.querySelectorAll('[data-figure],#library-summary')];
  if (figures.length) {
    for (const item of figures) {
      const key = ':row:' + item.id;
      item.open = read(key) === true;
      item.addEventListener('toggle', () => save(key, item.open));
    }
  }

  // A browser Back may reload a page to reconcile read state. Keep disclosure
  // IDs local to that history entry, including previously viewed detail pages.
  const articles = [...page.querySelectorAll('.compare-articles details')];
  for (const item of articles) {
    if (history.state?.openArticles?.includes(item.id)) item.open = true;
    item.addEventListener('toggle', () => {
      const openArticles = articles.filter(el => el.open).map(el => el.id);
      history.replaceState({...history.state, openArticles}, '');
    });
  }
  page.querySelector('.pager')?.addEventListener('click', event => {
    const link = event.target.closest('a');
    if (!link || !articles.length) return;
    const pager = {id:link.id, y:link.getBoundingClientRect().top};
    history.replaceState({...history.state, pager}, '');
  });
  const article = articles.length && take(':article');
  const row = !page.querySelector('.compare-metrics') && take(':row');
  const control = take(':control');
  const detail = article && document.getElementById(article.id);
  if (detail) detail.open = true;
  window.addEventListener('pageshow', () => {
    if (detail) moveTo(detail.querySelector('summary'), article.y);
    else if (control) {
      const field = [...page.querySelectorAll('select,button[aria-pressed=true]')].find(el => el.name === control.name);
      const target = control.name === 'chart' ? page.querySelector('[data-day-group][aria-current]') : field;
      moveTo(target?.hidden ? target.nextElementSibling : target, control.y);
    } else if (row) moveTo(document.getElementById(row.id), row.y);
    else if (history.state?.pager) {
      const {id, y} = history.state.pager;
      moveTo(document.getElementById(id), y);
    }
  });
})();
