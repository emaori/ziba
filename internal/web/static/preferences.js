(() => {
  const main = document.querySelector('main');
  if (!window.zibaUI || !main) return;
  // The fragment is a native fallback. Restore the exact index position
  // where possible after the destination has been visited.
  const index = main.querySelector('.settings-index nav');
  if (index) {
    const key = 'ziba-settings-position';
    index.addEventListener('click',event => {
      const link = event.target.closest('a');
      if (!link) return;
      try { sessionStorage.setItem(key,JSON.stringify({id:link.id,y:link.getBoundingClientRect().top})); } catch {}
    });
    window.addEventListener('pageshow',() => {
      const link = document.getElementById(location.hash.slice(1));
      if (!link || !index.contains(link) || ![document.body,link].includes(document.activeElement)) return;
      window.zibaUI.restoreFocus(link);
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
    const row = form.closest('tr');
    const box = row ? row.insertCell() : document.createElement('div');
    if (row) box.colSpan = row.cells.length-1;
    else form.closest('.setup-picker').append(box);
    box.className = 'pending-removal confirmation';
    const prompt = document.createElement('form'), label = document.createElement('strong');
    const actions = document.createElement('div');
    const remove = document.createElement('button'), cancel = document.createElement('button');
    label.id = 'remove-question';
    label.textContent = 'Remove “' + form.dataset.removal + '”' + (row?'':' and discard your changes') + '?';
    prompt.setAttribute('aria-labelledby',label.id);
    for (const action of [remove,cancel]) action.setAttribute('aria-describedby',label.id);
    remove.textContent = 'Remove'; remove.className='button danger';
    cancel.textContent = 'Cancel'; cancel.className='button secondary'; cancel.type='button';
    prompt.onsubmit = event => { event.preventDefault(); if (!saving) changeDraft(form); };
    cancel.onclick = cancelConfirmation;
    actions.append(remove,cancel); prompt.append(label,actions);
    box.append(prompt);
    confirmation = {button,box};
    cancel.focus({preventScroll:true});
    const bounds=cancel.getBoundingClientRect();
    if (bounds.top<0 || bounds.bottom>Math.min(innerHeight,main.querySelector('.setup-actions').getBoundingClientRect().top)) {
      cancel.scrollIntoView({block:'center'});
    }
  });
  async function changeDraft(form) {
    saving = true;
    const list = form.closest('.entries');
    const index = list && [...list.children].indexOf(form.closest('tr'));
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
      const rows = main.querySelectorAll('.entries tr');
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
  if (filters && window.zibaChoices) {
    // Keep native Save and the full list if a quick edit is pending.
    // Restoring filters here could hide the edited row.
    if (list.querySelector('.quick button:focus') ||
        [...list.querySelectorAll('.quick input[type=checkbox],.quick select')].some(window.zibaUI.edited)) return;
    const sources = list.dataset.list === 'sources';
    const container = list.querySelector('.entries');
    const rows = [...container.children], search = filters.querySelector('input');
    const select = filters.querySelector('select');
    const order = new Map(rows.map((row,index) => [row,index]));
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
    const index = new Map(rows.map(row => [row,row.dataset.search.toLowerCase()]));
    const searchTerms = () => search.value.trim().toLowerCase().split(/\s+/);
    let terms = searchTerms();
    const matches = (row,choice,type) =>
      (!sources || ((!type || row.dataset.type === type) &&
      (choice === 'All' || (choice === 'Enabled') === (row.dataset.enabled === 'true')))) &&
      terms.every(word => index.get(row).includes(word));
    const count = (choice,type) => rows.filter(row => matches(row,choice,type)).length;
    function apply() {
      terms = searchTerms();
      if (!sources) rows.sort((a,b) => select.value === 'name'
        ? a.dataset.name.localeCompare(b.dataset.name)
        : Number(a.dataset.priority)-Number(b.dataset.priority) || order.get(a)-order.get(b));
      for (const row of rows) {
        row.hidden = row !== exception && !matches(row,status,select.value);
        if (!sources) container.append(row);
      }
      const n = count(status,select.value);
      filters.querySelector('[data-results]').textContent = n + ' of ' + rows.length + ' ' + list.dataset.list;
      list.querySelector('.manage-empty').hidden = n > 0 || !!exception;
      for (const button of filters.querySelectorAll('[data-status]')) {
        const name = button.dataset.status;
        button.querySelector('span').textContent = count(name,select.value);
        button.setAttribute('aria-pressed',String(name === status));
        button.onclick = () => { status = name; filterChanged(); };
      }
      if (sources) {
        const enabled = rows.filter(row => row.dataset.enabled === 'true').length;
        document.querySelector('.summary-side [data-setting-value=sources]').textContent = enabled + ' of ' + rows.length + ' enabled';
        const applied = filters.querySelector('.source-applied');
        applied.replaceChildren();
        for (const [label,clear] of [[status==='All'?'':status,() => {status='All';}],[select.value,() => {select.value='';}]]) {
          if (!label) continue;
          const chip = document.createElement('button');
          const caption = label === select.value ? select.selectedOptions[0].label : label;
          chip.append(caption, ' ', window.zibaUI.icon('close'));
          chip.setAttribute('aria-label','Remove ' + caption + ' filter');
          chip.onclick = () => {
            clear();
            select.dispatchEvent(new Event('change'));
            (applied.querySelector('button') || trigger).focus();
          };
          applied.append(chip);
        }
      }
      try { sessionStorage.setItem(key,JSON.stringify({status,search:search.value,value:select.value})); } catch {}
    }
    function filterChanged() {
      notice?.remove();
      notice = exception = null;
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
    list.querySelector('[data-clear]').onclick = () => {
      search.value = ''; status = 'All'; if (sources) select.selectedIndex = 0;
      select.dispatchEvent(new Event('change')); search.focus();
    };
    const trigger = filters.querySelector('[data-phone-filter]');
    if (trigger) trigger.onclick = () => {
      const panel = document.createElement('div');
      let draft = status, type = select.value;
      const reset = document.createElement('button'), show = document.createElement('button');
      reset.textContent = 'Reset';
      function update() {
        for (const option of panel.querySelectorAll('input')) {
          const isType = option.name === 'type';
          option.checked = option.value === (isType ? type : draft);
          option.nextElementSibling.textContent = isType ? count(draft,option.value) : count(option.value,type);
        }
        const total = count(draft,type);
        show.disabled = !total;
        show.textContent = total ? 'Show ' + total + (total === 1 ? ' source' : ' sources') : 'No matches';
      }
      for (const [name,heading,values] of [
        ['status','Collection status',{All:'Any status',Enabled:'Enabled',Disabled:'Disabled'}],
        ['type','Source type',{'':'All types',rss:'RSS',newsletter:'Newsletters'}],
      ]) {
        const group = document.createElement('fieldset');
        const legend = document.createElement('legend');
        legend.textContent = heading;
        group.append(legend);
        for (const [value,text] of Object.entries(values)) {
          const label = document.createElement('label');
          const radio = document.createElement('input');
          radio.type = 'radio';
          radio.name = name;
          radio.value = value;
          radio.onchange = () => { if (name==='type') type=value; else draft=value; update(); };
          label.append(radio,text,document.createElement('span'));
          group.append(label);
        }
        panel.append(group);
      }
      function commit(nextStatus,nextType) {
        status=nextStatus;
        select.value=nextType;
        select.dispatchEvent(new Event('change'));
        window.zibaChoices.dismiss();
      }
      reset.onclick = () => commit('All','');
      show.onclick = () => commit(draft,type);
      const actions = document.createElement('div');
      actions.className = 'filter-actions';
      show.setAttribute('aria-live','polite');
      show.dataset.applySource='';
      actions.append(reset,show);
      panel.append(actions); update();
      window.zibaChoices.show(trigger,'Filter sources',panel);
    };
    for (const form of list.querySelectorAll('.quick')) {
      const field = form.querySelector('input[type=checkbox],select');
      const row = form.closest('li');
      const value = () => sources ? field.checked : field.value;
      const set = current => {
        if (sources) {
          field.checked = current; row.dataset.enabled=String(current);
          field.title = current ? 'Disable collection' : 'Enable collection';
        } else { field.value = current; row.dataset.priority=current; }
      };
      form.querySelector('button').hidden=true;
      let saved=value();
      field.onchange = () => save(false);
      async function save(undo) {
        if (saving) {set(saved);return;}
        saving=true;
        const data = new FormData(form), requested=value(), previous=saved;
        const previousTop=row.getBoundingClientRect().top;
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
          if (undo) {
            window.zibaUI.toast('Change undone');
          } else {
            notice=document.createElement('div'); notice.className='manage-notice confirmation';
            const message=document.createElement('span');
            message.setAttribute('role','status');
            message.textContent=row.dataset.name + (sources ? (saved?' enabled':' disabled') : ' moved to priority '+saved);
            const button=document.createElement('button'); button.textContent='Undo'; button.dataset.revert='';
            button.onclick=() => {if (!saving) {set(previous); save(true);}};
            const dismiss=document.createElement('button');
            dismiss.setAttribute('aria-label','Dismiss'); dismiss.dataset.closeNotice=''; dismiss.append(window.zibaUI.icon('close'));
            dismiss.onclick=() => {
              if (saving) return;
              filterChanged();
              const remaining=rows.find(item => !item.hidden);
              focusControl(row.hidden ? remaining?.querySelector('.quick input[type=checkbox]') || search : field);
            };
            notice.append(message,button,dismiss);
            if (exception) focus=button;
            row.append(notice);
          }
          scrollBy(0,row.getBoundingClientRect().top-previousTop);
        } catch {
          set(saved); row.append(error);
          error.textContent='Could not save. Reload to check the current value or try again.';
        } finally {field.disabled=false; focusControl(focus); saving=false;}
      }
    }
    document.addEventListener('keydown',event => {
      if (!(event.ctrlKey || event.metaKey) || event.shiftKey || event.key !== 'z' || event.defaultPrevented ||
          event.target.closest('input,textarea,[contenteditable]') || !notice?.isConnected) return;
      event.preventDefault();
      notice.querySelector('[data-revert]').click();
    });
    // A saved, cancelled or newly added entry may be outside the active
    // filter. Show just that entry until the next deliberate filter change.
    // Sorting moves rows in the DOM. Keep the user's current row visible
    // and restore its control in preference to an earlier return link.
    const focused = container.querySelector(':focus');
    const target = focused?.closest('li') || document.getElementById(location.hash.slice(1));
    if (rows.includes(target) && !matches(target,status,select.value)) exception = target;
    window.zibaChoices.enhanceSelect(select);
    filters.hidden = false;
    apply();
    if (focused) focusControl(focused);
    else if (rows.includes(target)) window.zibaUI.restoreFocus(target,false);
  }

  const form=document.querySelector('[data-dirty]');
  if (!form) return;
  const changedFields = () => [...form.elements].some(field =>
    field.name && !field.disabled && window.zibaUI.edited(field));
  const linkwardenAuth = form.querySelector('[data-linkwarden-auth]');
  if (linkwardenAuth) {
    linkwardenAuth.addEventListener('change', toggleLinkwardenAuth);
    toggleLinkwardenAuth();
  }
  function toggleLinkwardenAuth() {
    form.querySelectorAll('[data-linkwarden-fields]').forEach(function (fields) {
      var hidden = fields.dataset.linkwardenFields !== linkwardenAuth.value;
      fields.hidden = hidden;
      fields.querySelectorAll('input').forEach(function (field) {
        field.disabled = hidden;
      });
    });
  }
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
  // Native fields are visible even when the switch starts off. Keep a
  // pending interval or connection editable until an explicit toggle/reset.
  const toggle=automatic || form.elements.enabled;
  let pendingFields=toggle && !toggle.checked &&
    [...form.querySelectorAll('fieldset input,fieldset select')].some(window.zibaUI.edited);
  if (first) {
    try {
      const draft=JSON.parse(sessionStorage.getItem(draftKey));
      if (draft && !changedFields() && !main.querySelector('[role=alert]')) for (const [name,value] of Object.entries(draft)) {
        const field=form.elements[name];
        if (field.type==='checkbox') field.checked=value; else field.value=value;
      }
    } catch {}
  }
  let previewTimer, generation=0;
  function preview(event) {
    if (event?.target===toggle) pendingFields=false;
    if (range) {
      const input=form.elements.threshold, counts=form.querySelector('[data-counts]');
      range.hidden=false;
      if (event?.target===range) input.value=range.value;
      const values=counts.dataset.counts.slice(1,-1).split(' ');
      if (!input.validity.valid) {
        counts.textContent='Enter a whole number from 0 to 100.';
        return;
      }
      range.value=input.value;
      const total=Number(values[0]);
      counts.textContent=total ? values[input.valueAsNumber] + ' of ' + total + ' unread ' +
        (total===1?'article':'articles') + ' would qualify.' : 'No scored, unread articles to preview.';
    }
    const fields=form.elements;
    if (form.dataset.preference==='linkwarden') {
      const connected=fields.enabled.defaultChecked;
      const enabled=fields.enabled.checked;
      const reuse=connected && fields.url.value===fields.url.defaultValue && fields.auth.selectedOptions[0].defaultSelected;
      const connection=form.querySelector('fieldset');
      // Keep the existing connection in the POST even when collection is off.
      connection.hidden=!enabled && !pendingFields;
      if (connection.hidden && !fields.url.validity.valid) fields.url.value=fields.url.defaultValue;
      form.querySelector('[data-reuse]').hidden=!reuse;
      form.querySelector('[data-connection-info]').textContent=enabled
        ? (reuse ? 'Linkwarden is connected.' : 'Test the connection before saving.')
        : (connected ? 'Saving will hide this option. Your saved links stay in Linkwarden.' : 'Off. Turn on to set up a connection.');
      save.textContent=enabled?'Test and save':'Save changes';
    }
    if (!amount) return;
    const timing=form.querySelector('fieldset');
    timing.hidden=form.querySelector('[data-time-zone]').hidden=!automatic.checked && !pendingFields;
    if (timing.hidden) {
      // Pausing remembers the last valid interval and start.
      for (const field of [amount,fields.collect_at]) if (!field.validity.valid) field.value=field.defaultValue;
    }
    const settings={};
    for (const name of ['collect_at','collect_every_amount','collect_every_unit','automatic','collect_now']) {
      const field=form.elements[name];
      if (field) settings[name]=field.type==='checkbox'?field.checked:field.value;
    }
    if (first) {
      try {sessionStorage.setItem(draftKey,JSON.stringify(settings));}catch{}
      const effect=form.querySelector('[data-first]');
      effect.textContent=effect.dataset.enabled==='0' ? 'Enable a source to collect articles.' : first.checked
        ? (automatic.checked ? 'Ziba will collect once when you finish, then follow the schedule above.'
          : 'Ziba will collect once when you finish. Future collections will be manual.')
        : (automatic.checked ? 'Your digest will wait for the next scheduled collection.'
          : 'Your digest will stay empty until you start a collection manually.');
    }
    const n=++generation;
    clearTimeout(previewTimer);
    const status=form.querySelector('[data-preview]');
    status.hidden=!!first && !automatic.checked;
    if (!automatic.checked) {
      status.textContent='Automatic collection is off. Your digest and archive stay available.';
      return;
    }
    if (!amount.validity.valid || !fields.collect_at.validity.valid) {
      status.textContent='Enter a whole interval of at least 1 and a start time.';
      return;
    }
    const query=new URLSearchParams(new FormData(form)); query.delete('csrf_token');
    previewTimer=setTimeout(async () => {
      try {
        const response=await fetch(form.action+'/preview?'+query);
        const view=response.ok ? await response.json() : null;
        if (n!==generation) return;
        if (!view) {
          status.textContent='Check the interval and start time.';
          return;
        }
        const label=document.createElement('strong'), list=document.createElement('ol');
        label.textContent=(first?'Next scheduled collections':'Next collections') + (view.Day?' · '+view.Day:'');
        list.classList.toggle('same-day',!!view.Day);
        for (const run of view.Runs) {
          const item=document.createElement('li'), time=document.createElement('strong');
          time.textContent=run.Time;
          item.append(view.Day?'':run.Day,time);
          list.append(item);
        }
        status.replaceChildren(label,list);
      } catch { if (n===generation) status.textContent='Preview unavailable. Check your connection.'; }
    },180);
  }
  const save=form.querySelector('[type=submit]');
  let submitted=false;
  const discard=form.querySelector('[type=reset],[data-discard]');
  const dirty=()=>!submitted && !first && (changedFields() || !!main.querySelector('[role=alert]'));
  function update(event) {
    preview(event);
    if (discard) {
      const changed=dirty();
      save.disabled=!changed && !(form.dataset.preference==='linkwarden' && form.elements.enabled.checked);
      discard.hidden=!changed;
    }
  }
  update();
  form.addEventListener('input',update);
  form.addEventListener('change',update);
  function focusPreference() {
    const label=form.querySelector('label');
    label.tabIndex=-1;
    window.zibaUI.restoreFocus(label);
    // Keep both the label and the next Tab stop clear of the viewport
    // edges. The number field can extend above and below its label.
    const text=label.getBoundingClientRect();
    const field=label.control.getBoundingClientRect();
    const viewport=window.visualViewport;
    const top=viewport?.offsetTop || 0;
    const bottom=top+(viewport?.height || innerHeight);
    const start=Math.min(text.top,field.top)-6;
    const end=Math.max(text.bottom,field.bottom)+6;
    if (start<top) scrollBy(0,Math.floor(start-top));
    else if (end>bottom) scrollBy(0,Math.ceil(end-bottom));
  }
  if (discard && location.search==='?discard=1') {
    history.replaceState(history.state,'',location.pathname);
    focusPreference();
  }
  if (discard?.matches('a')) discard.addEventListener('click',e=>{
    if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button!==0) return;
    e.preventDefault();
    submitted=true;
    // Force a GET even when the rejected POST used the same path.
    location.replace(discard.pathname+'?discard=1');
  });
  form.addEventListener('reset',()=>{
    pendingFields=false;
    // The browser restores default values after dispatching the reset event.
    requestAnimationFrame(() => {
      form.elements.auth?.dispatchEvent(new Event('change'));
      update();
      focusPreference();
    });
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
