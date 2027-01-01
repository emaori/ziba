(function () {
  'use strict';

  // A full document navigation resets the browser's focus modality. Carry
  // only the previous input kind and use it for explicit focus restoration.
  // Leave native input focus and subsequent keyboard interaction untouched.
  const key = 'ziba-focus';
  let modality;
  try {
    modality = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
  } catch {}
  let interacted = false;
  window.addEventListener('pointerdown', () => { modality = 'pointer'; interacted = true; }, true);
  window.addEventListener('keydown', () => {
    modality = 'keyboard';
    interacted = true;
    document.activeElement?.removeAttribute('data-pointer-return');
  }, true);
  window.addEventListener('wheel', () => { interacted = true; }, {capture:true, passive:true});
  window.addEventListener('pagehide', () => {
    try { if (modality) sessionStorage.setItem(key,modality); } catch {}
  });
  function restoreFocus(target, preventScroll = true) {
    const options = {preventScroll};
    if (modality && !target.matches('input,textarea,[contenteditable]')) options.focusVisible = modality === 'keyboard';
    target.focus(options);
    // Firefox can retain :focus-visible on an anchor focused by fragment
    // navigation, even after focusVisible:false. Limit the correction to
    // this restored link, until blur or the very next keyboard action.
    if (modality === 'pointer' && target.matches('a[href]') &&
        document.activeElement === target && !target.hasAttribute('data-pointer-return')) {
      target.setAttribute('data-pointer-return','');
      target.addEventListener('blur', () => target.removeAttribute('data-pointer-return'), {once:true});
    }
  }

  // Consume the same one-shot receipt as the inline fallback, outside layout.
  let toastTimer;
  function toast(message) {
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
  }

  // A dependent controller starts only when its shared functions are ready.
  // Leave native forms and links in place if this script did not load.
  function icon(name) {
    const icons = document.querySelector('#icons')?.content;
    return icons?.querySelector('[data-icon="'+name+'"] svg')?.cloneNode(true) || document.createDocumentFragment();
  }
  // Deferred scripts can arrive after the first edit. Compare against
  // the defaults the browser would restore on a native form reset.
  function edited(field) {
    if (field.type === 'checkbox' || field.type === 'radio') return field.checked !== field.defaultChecked;
    if (field.matches('select')) {
      const index = [...field.options].findIndex(option => option.defaultSelected);
      return field.selectedIndex !== Math.max(0, index);
    }
    return field.matches('input,textarea') && field.value !== field.defaultValue;
  }
  window.zibaUI = {icon, toast, restoreFocus, edited};

  const receipt = document.querySelector('.article-notice,[data-saved]');
  if (receipt) {
    receipt.remove();
    window.addEventListener('pageshow',() => toast(receipt.textContent),{once:true});
  }
  const historyNavigation = performance.getEntriesByType('navigation')[0]?.type === 'back_forward';
  // Fragment navigation focuses links before pageshow. Supply the pointer
  // modality now, since focusing an already active link does not change it.
  document.addEventListener('DOMContentLoaded', () => {
    if (historyNavigation || interacted || !location.hash || modality !== 'pointer' || document.activeElement !== document.body) return;
    const target = document.getElementById(location.hash.slice(1));
    if (target?.matches('a[href],button,[tabindex="-1"]')) restoreFocus(target);
  }, {once:true});
  window.addEventListener('pageshow', event => {
    if (historyNavigation || event.persisted || interacted || location.hash || document.activeElement !== document.body) return;
    document.querySelector('main')?.focus({preventScroll:true});
  }, {once:true});

  document.addEventListener('change', function (event) {
    if (event.target.matches('[data-source-type]')) {
      toggleSourceFields(event.target.closest('[data-source-card]'));
    }
  });

  document.querySelectorAll('[data-source-card]').forEach(toggleSourceFields);

  document.querySelectorAll('[data-tag-picker]').forEach(function (picker) {
    var input = picker.querySelector('[data-tag-input]');
    var selected = picker.querySelector('[data-selected-tags]');
    var form = picker.closest('form');

    // Measure after wrapping the chips. Do this synchronously so a later
    // scroll, focus change or navigation can never be undone by this repair.
    function revealTagInput() {
      if (document.activeElement !== input) return;
      const bounds = input.getBoundingClientRect();
      const viewport = window.visualViewport;
      const top = viewport?.offsetTop || 0;
      const bottom = top + (viewport?.height || innerHeight);
      const ring = 6;
      if (bounds.bottom + ring > bottom) scrollBy(0,Math.ceil(bounds.bottom + ring - bottom));
      else if (bounds.top - ring < top) scrollBy(0,Math.floor(bounds.top - ring - top));
    }

    function addTag(raw) {
      var name = raw.trim();
      if (!name) return;
      var duplicate = false;
      selected.querySelectorAll('[data-tag]').forEach(function (tag) {
        if (tag.dataset.tag.toLowerCase() === name.toLowerCase()) duplicate = true;
      });
      if (duplicate) {
        input.value = '';
        return;
      }

      var chip = document.createElement('span');
      chip.className = 'selected-tag';
      chip.dataset.tag = name;
      var label = document.createElement('span');
      label.textContent = name;
      var remove = document.createElement('button');
      remove.type = 'button';
      remove.textContent = '×';
      remove.title = 'Remove ' + name;
      remove.setAttribute('aria-label', remove.title);
      var hidden = document.createElement('input');
      hidden.type = 'hidden';
      hidden.name = 'tag_names';
      hidden.value = name;
      chip.appendChild(label);
      chip.appendChild(remove);
      chip.appendChild(hidden);
      selected.appendChild(chip);
      input.value = '';
      revealTagInput();
    }

    input.addEventListener('keydown', function (event) {
      if (event.key === 'Enter' || event.key === ',') {
        event.preventDefault();
        addTag(input.value.replace(/,$/, ''));
      }
    });
    input.addEventListener('change', function () { addTag(input.value); });
    selected.addEventListener('click', function (event) {
      if (!event.target.matches('button')) return;
      event.target.closest('[data-tag]').remove();
      revealTagInput();
    });
    form.addEventListener('submit', function () { addTag(input.value); });
  });

  // Collection is global state, shown above the interest tabs. Polling keeps
  // that small status current; only an empty home page reloads after a run, so
  // reading and forms are never interrupted.
  var collectionStatus = document.querySelector('[data-collection-status]');
  if (collectionStatus) {
    var wasRunning = collectionStatus.dataset.running === 'true';
    var completed = Number(collectionStatus.dataset.completed || 0);
    var pollTimer;

    function scheduleStatusPoll(delay) {
      clearTimeout(pollTimer);
      pollTimer = setTimeout(pollCollectionStatus, delay);
    }

    function pollCollectionStatus() {
      if (document.hidden) return;
      fetch('/status', { credentials: 'same-origin' }).then(function (response) {
        if (!response.ok) throw new Error('unexpected status ' + response.status);
        return response.json();
      }).then(function (status) {
        var text = status.running ? 'Preparing your digest…' :
          (status.disabled ? 'Automatic collection is off.' : status.next_label.replace('Next collection today ', 'Next collection '));
        var textNode = collectionStatus.querySelector('[data-collection-status-text]');
        if (textNode.textContent !== text) {
          if (text.startsWith('Next collection ')) {
            var when = document.createElement('strong');
            when.textContent = text.slice('Next collection '.length);
            textNode.replaceChildren('Next collection ', when);
          } else textNode.textContent = text;
        }

        var finished = (wasRunning && !status.running) || status.completed > completed;
        wasRunning = status.running;
        completed = status.completed;
        if (finished && document.querySelector('[data-empty-digest]')) {
          window.location.reload();
          return;
        }
        scheduleStatusPoll(status.running ? 3000 : 10000);
      }).catch(function () {
        scheduleStatusPoll(30000);
      });
    }

    document.addEventListener('visibilitychange', function () {
      if (!document.hidden) pollCollectionStatus();
      else clearTimeout(pollTimer);
    });
    scheduleStatusPoll(wasRunning ? 3000 : 10000);
  }

  function toggleSourceFields(card) {
    if (!card) return;
    var type = card.querySelector('[data-source-type]:checked').value;
    var address = card.elements.url;
    if (card.activeKind) {
      card.addresses[card.activeKind] = address.value;
      address.value = card.addresses[type] || '';
    } else card.addresses = {};
    card.activeKind = type;
    var mail = type === 'newsletter';
    var suggestions = card.closest('.manage-editor').querySelector('.suggestions');
    if (suggestions) suggestions.hidden = mail;
    card.querySelector('[data-address-label]').textContent = mail ? 'Mail server' : 'Feed address';
    address.placeholder = mail ? 'imaps://mail.example.com' : 'https://example.com/feed.xml';
    card.querySelectorAll('[data-fields]').forEach(function (fields) {
      var hidden = fields.dataset.fields !== type;
      fields.hidden = hidden;
      fields.querySelectorAll('input, select, textarea').forEach(function (field) {
        field.disabled = hidden;
      });
    });
  }
})();
