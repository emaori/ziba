(() => {
  const main = document.querySelector('main');
  if (!main) return;
  // The fragment is a native fallback. Restore the exact index position
  // where possible after the destination has been visited.
  const index = main.querySelector('.preferences.index .settings-nav');
  if (index) {
    const key = 'ziba-settings-position';
    index.addEventListener('click',event => {
      const link = event.target.closest('a');
      if (!link) return;
      try { sessionStorage.setItem(key,JSON.stringify({id:link.id,y:link.getBoundingClientRect().top})); } catch {}
    });
    window.addEventListener('pageshow',() => {
      const link = document.getElementById(location.hash.slice(1));
      if (!link || !index.contains(link)) return;
      link.focus({preventScroll:true});
      try {
        const saved = JSON.parse(sessionStorage.getItem(key));
        sessionStorage.removeItem(key);
        if (saved?.id === link.id) {
          const bounds = link.getBoundingClientRect();
          scrollBy(0,bounds.top-Math.max(8,Math.min(saved.y,innerHeight-bounds.height-8)));
        }
      } catch {}
    });
  }
  let confirmation, saving = false;
  function cancelConfirmation() {
    if (!confirmation) return;
    confirmation.box.remove();
    confirmation.button.focus();
    confirmation = null;
  }
  document.addEventListener('keydown',e => { if (e.key === 'Escape') cancelConfirmation(); });
  document.addEventListener('submit',e => {
    const form = e.target;
    if (!form.matches('[data-suggestion],[data-removal]') || !form.closest('.setup-page')) return;
    e.preventDefault();
    if (saving) return;
    // Editors submit suggestions as ordinary POSTs so a dirty custom
    // entry can still use the browser's navigation guard.
    const button = form.querySelector('button');
    cancelConfirmation();
    if (!form.hasAttribute('data-confirm')) { changeDraft(form); return; }
    const box = document.createElement('div'), label = document.createElement('span');
    const remove = document.createElement('button'), cancel = document.createElement('button');
    box.className = 'confirmation';
    label.textContent = 'Remove “' + form.dataset.removal + '” from setup?';
    remove.textContent = 'Remove'; cancel.textContent = 'Cancel';
    remove.onclick = () => { if (!saving) changeDraft(form); };
    cancel.onclick = cancelConfirmation;
    box.append(label,cancel,remove);
    (form.closest('.suggestions') || form.closest('article')).append(box);
    confirmation = {button,box};
    cancel.focus();
  });
  async function changeDraft(form) {
    saving = true;
    const list = form.closest('.entries');
    const index = list && [...list.children].indexOf(form.closest('article'));
    const selector = form.dataset.suggestion ? '[data-suggestion="' + form.dataset.suggestion + '"] button' : null;
    const data = new FormData(form);
    data.set('csrf_token',document.querySelector('[name=csrf_token]').value);
    const button = form.querySelector('button');
    const y = button.getBoundingClientRect().top;
    form.setAttribute('aria-busy','true');
    try {
      const result = await fetch(form.action,{method:'POST',body:data});
      if (!result.ok || !result.redirected) throw Error();
      const page = new DOMParser().parseFromString(await result.text(),'text/html');
      const fresh = page.querySelector('main .management');
      if (!fresh) throw Error();
      main.replaceChildren(...page.querySelector('main').childNodes);
      confirmation = null;
      const rows = main.querySelectorAll('.entries article');
      const target = selector ? main.querySelector(selector) :
        rows[Math.min(index,rows.length-1)]?.querySelector('a') || main.querySelector('a[href$="/new"]');
      target?.focus({preventScroll:true});
      if (target) scrollBy(0,target.getBoundingClientRect().top-y);
      const note = document.createElement('span');
      note.className = 'visually-hidden'; note.setAttribute('role','status');
      fresh.append(note);
      note.textContent = rows.length + ' ' + fresh.dataset.list + ' selected.';
    } catch {
      const error = main.querySelector('.inline-error') || document.createElement('p');
      error.setAttribute('role','alert');
      error.textContent = 'Could not confirm the change. Reload to check the list before trying again.';
      if (!error.isConnected) form.after(error);
      error.scrollIntoView({block:'nearest'});
    } finally { saving = false; form.removeAttribute('aria-busy'); }
  }

  const list = document.querySelector('.management');
  const filters = list?.querySelector('.filters');
  if (filters) {
    const sources = list.dataset.list === 'sources';
    const container = list.querySelector('.entries');
    const rows = [...container.children], search = filters.querySelector('input');
    const select = filters.querySelector('select');
    let status = 'All', notice, exception;
    const key = 'ziba-filters:' + list.dataset.list;
    try {
      const saved = JSON.parse(sessionStorage.getItem(key));
      if (saved) {
        status = saved.status; search.value = saved.search;
        select.value = saved.value;
        select.dispatchEvent(new Event('change'));
      }
    } catch {}
    filters.hidden = false;
    const matches = (row,choice,type) =>
      (!sources || ((!type || row.dataset.type === type) &&
      (choice === 'All' || (choice === 'Enabled') === (row.dataset.enabled === 'true')))) &&
      (row.dataset.name + ' ' + row.firstElementChild.textContent).toLowerCase().includes(search.value.trim().toLowerCase());
    const count = (choice,type) => rows.filter(row => matches(row,choice,type)).length;
    function apply() {
      if (!sources) rows.sort((a,b) => (select.value === 'priority' && Number(a.dataset.priority)-Number(b.dataset.priority)) || a.dataset.name.localeCompare(b.dataset.name));
      for (const row of rows) {
        row.hidden = row !== exception && !matches(row,status,select.value);
        if (!sources) container.append(row);
      }
      const n = count(status,select.value);
      filters.querySelector('[data-results]').textContent = n ? n + ' of ' + rows.length : 'No matching ' + list.dataset.list;
      for (const button of filters.querySelectorAll('[data-status]')) {
        const name = button.dataset.status;
        button.textContent = name + ' ' + count(name,select.value);
        button.setAttribute('aria-pressed',String(name === status));
        button.onclick = () => { status = name; filterChanged(); };
      }
      if (sources) {
        const enabled = rows.filter(row => row.dataset.enabled === 'true').length;
        document.querySelector('.settings-nav [data-enabled]').textContent = enabled + ' of ' + rows.length + ' enabled';
        const applied = filters.querySelector('.applied');
        applied.replaceChildren();
        for (const [label,clear] of [[status==='All'?'':status,() => {status='All';}],[select.value,() => {select.value='';}]]) {
          if (!label) continue;
          const chip = document.createElement('button');
          chip.textContent = label + ' ×'; chip.setAttribute('aria-label','Remove filter ' + label);
          chip.onclick = () => { clear(); select.dispatchEvent(new Event('change')); filters.querySelector('[data-phone-filter]').focus(); };
          applied.append(chip);
        }
      }
      try { sessionStorage.setItem(key,JSON.stringify({status,search:search.value,value:select.value})); } catch {}
    }
    function reveal(row) {
      if (!matches(row,status,select.value)) {
        status='All'; search.value='';
        if (sources) select.value='';
        select.dispatchEvent(new Event('change'));
      }
      apply();
      row.scrollIntoView({block:'nearest'});
    }
    function filterChanged() {
      if (exception) notice?.remove();
      exception = null;
      apply();
    }
    function focusControl(control) {
      control.focus({preventScroll:true});
      requestAnimationFrame(() => {
        if (document.activeElement !== control) return;
        const {top,bottom} = control.getBoundingClientRect();
        if (top < 10) scrollBy(0,top-10);
        else if (bottom > innerHeight-10) scrollBy(0,bottom-innerHeight+10);
      });
    }
    search.oninput = filterChanged;
    select.addEventListener('change',filterChanged);
    filters.querySelector('[data-clear]').onclick = () => {
      search.value = ''; status = 'All'; select.selectedIndex = 0;
      select.dispatchEvent(new Event('change')); search.focus();
    };
    const trigger = filters.querySelector('[data-phone-filter]');
    if (trigger) trigger.onclick = () => {
      const panel = document.createElement('div');
      let draft = status, type = select.value;
      const reset = document.createElement('button'), show = document.createElement('button');
      reset.textContent = 'Reset';
      function update() {
        for (const option of panel.querySelectorAll('[data-choice]')) {
          const value = option.dataset.choice, isType = option.hasAttribute('data-type');
          option.textContent = option.dataset.label + ' ' + (isType ? count(draft,value) : count(value,type));
          option.setAttribute('aria-pressed',String(value===(isType ? type : draft)));
        }
        show.textContent = 'Show ' + count(draft,type) + ' sources';
      }
      for (const [heading,values] of [['Status',['All','Enabled','Disabled']],['Type',['','rss','newsletter']]]) {
        const title = document.createElement('h3');
        title.textContent = heading; panel.append(title);
        for (const value of values) {
          const button = document.createElement('button');
          button.dataset.choice = value;
          button.dataset.label = value==='rss'?'RSS':value==='newsletter'?'Newsletter':value||'All types';
          button.toggleAttribute('data-type',heading==='Type');
          button.onclick = () => { if (heading==='Type') type=value; else draft=value; update(); };
          panel.append(button);
        }
      }
      reset.onclick = () => { draft='All'; type=''; update(); };
      show.onclick = () => {
        status=draft; select.value=type; select.dispatchEvent(new Event('change'));
        window.zibaChoices.dismiss();
      };
      panel.append(reset,show); update();
      window.zibaChoices.show(trigger,'Filters',panel);
    };
    for (const form of list.querySelectorAll('.quick')) {
      const field = form.querySelector('input[type=checkbox],select');
      const row = form.closest('article');
      const value = () => sources ? field.checked : field.value;
      const set = current => {
        if (sources) {
          field.checked = current; row.dataset.enabled=String(current);
          form.querySelector('span').textContent = current ? 'Enabled' : 'Disabled';
        } else { field.value = current; row.dataset.priority=current; }
      };
      form.querySelector('button').hidden=true;
      let saved=value();
      field.onchange = () => save(false);
      async function save(undo) {
        if (saving) {set(saved);return;}
        saving=true;
        const data = new FormData(form), requested=value(), previous=saved;
        let focus=field;
        field.disabled=true;
        const error=list.querySelector('.inline-error'); error.textContent='';
        try {
          const response=await fetch(form.action,{method:'POST',body:data,headers:{'X-Ziba-Async':'1'},redirect:'error'});
          if (response.status!==204 || !response.headers.get('X-Ziba-Version')) throw Error();
          form.elements.version.value=response.headers.get('X-Ziba-Version');
          saved=requested; set(saved); notice?.remove();
          // Keep this one row in place while Undo is available. Counts and
          // persisted filter choices always reflect actual matches.
          exception = matches(row,status,select.value) ? null : row;
          apply();
          notice=document.createElement('div'); notice.className='confirmation'; notice.setAttribute('role','status');
          notice.textContent=undo?'Change undone.':'Saved. ';
          if (!undo) {
            const button=document.createElement('button'); button.textContent='Undo';
            button.onclick=() => {if (!saving) {set(previous); save(true);}};
            notice.append(button);
            if (exception) {
              focus=button;
              const dismiss=document.createElement('button');
              dismiss.textContent='Dismiss';
              dismiss.onclick=() => {
                if (saving) return;
                filterChanged();
                const remaining=rows.find(item => !item.hidden);
                focusControl(remaining?.querySelector('.quick input[type=checkbox]') || search);
              };
              notice.append(dismiss);
            }
          }
          row.append(notice);
        } catch {
          set(saved); row.append(error);
          error.textContent='Could not save. Reload to check the current value or try again.';
        } finally {field.disabled=false; focusControl(focus); saving=false;}
      }
    }
    apply();
    const target=document.getElementById(location.hash.slice(1));
    if (target && container.contains(target)) { reveal(target); target.focus(); }
  }

  const form=document.querySelector('[data-dirty]');
  if (!form) return;
  const errorLink = main.querySelector('#form-error a');
  const invalid = errorLink && document.getElementById(errorLink.hash.slice(1));
  if (invalid) {
    invalid.setAttribute('aria-invalid','true');
    invalid.setAttribute('aria-describedby', 'form-error');
    const details = invalid.closest('details');
    if (details) details.open = true;
    invalid.focus();
  }
  const range=form.querySelector('input[type=range]');
  const amount=form.elements.collect_every_amount;
  const automatic=form.elements.automatic;
  const first=form.elements.collect_now;
  const draftKey='ziba-draft-time';
  if (first) {
    try {
      const draft=JSON.parse(sessionStorage.getItem(draftKey));
      if (draft && !main.querySelector('[role=alert]')) for (const [name,value] of Object.entries(draft)) {
        const field=form.elements[name];
        if (field.type==='checkbox') field.checked=value; else field.value=value;
      }
    } catch {}
  }
  let previewTimer, generation=0;
  function preview(event) {
    if (range) {
      const input=form.elements.threshold, counts=form.querySelector('[data-counts]');
      range.parentElement.hidden=false;
      if (event?.target===range) input.value=range.value;
      const values=counts.dataset.counts.slice(1,-1).split(' ');
      if (input.validity.valid) range.value=input.value;
      counts.querySelector('strong').textContent=input.validity.valid ? values[Number(input.value)] : '—';
    }
    if (!amount) return;
    const settings={};
    for (const name of ['collect_at','collect_every_amount','collect_every_unit','automatic','collect_now']) {
      const field=form.elements[name];
      if (field) settings[name]=field.type==='checkbox'?field.checked:field.value;
    }
    if (first) {
      try {sessionStorage.setItem(draftKey,JSON.stringify(settings));}catch{}
      form.querySelector('[data-first]').textContent=first.checked?'Collect once after setup.':automatic.checked?'Wait for the next scheduled run.':'Wait for a manual run.';
    }
    const n=++generation;
    clearTimeout(previewTimer);
    const query=new URLSearchParams(new FormData(form)); query.delete('csrf_token');
    previewTimer=setTimeout(async () => {
      const status=form.querySelector('[data-preview]');
      try {
        const response=await fetch(form.action+'/preview?'+query);
        const text=await response.text();
        if (n===generation) status.textContent=response.ok?text:'Check the interval and start time.';
      } catch { if (n===generation) status.textContent='Preview unavailable. Check your connection.'; }
    },180);
  }
  const save=form.querySelector('[type=submit]');
  const state=()=> JSON.stringify([...new FormData(form)]);
  const initial=state();
  let submitted=false;
  const explicit=!!form.querySelector('[type=reset]');
  const dirty=()=>!submitted && !first && (state()!==initial || !!main.querySelector('[role=alert]'));
  function update(event) {
    preview(event);
    if (explicit) save.disabled=!dirty();
  }
  update();
  form.addEventListener('input',update);
  form.addEventListener('change',update);
  form.addEventListener('reset',e=>{
    e.preventDefault();
    submitted=true;
    location.assign(range ? '/settings/digest' : location.pathname);
  });
  form.addEventListener('submit',event => {
    submitted=true;
    if (first && event.submitter?.name !== 'back') { try {sessionStorage.removeItem(draftKey);}catch{} }
  });
  window.addEventListener('beforeunload',event=>{
    if (dirty()) { event.preventDefault(); event.returnValue=''; }
  });
  form.addEventListener('invalid',e=>{
    const details=e.target.closest('details'); if (details) details.open=true;
  },true);
})();
