(function () {
  'use strict';

  // Choosing a date navigates, instead of asking for a second click on "Show".
  var datePicker = document.querySelector('.daypick input[type=date]');
  if (datePicker) {
    datePicker.addEventListener('change', function () {
      this.form.submit();
    });
  }

  document.addEventListener('change', function (event) {
    if (event.target.matches('[data-source-type]')) {
      toggleSourceFields(event.target.closest('[data-source-card]'));
    }
  });

  document.querySelectorAll('[data-source-card]').forEach(toggleSourceFields);

  var linkwardenAuth = document.querySelector('[data-linkwarden-auth]');
  if (linkwardenAuth) {
    linkwardenAuth.addEventListener('change', toggleLinkwardenAuth);
    toggleLinkwardenAuth();
  }

  document.querySelectorAll('[data-tag-picker]').forEach(function (picker) {
    var input = picker.querySelector('[data-tag-input]');
    var selected = picker.querySelector('[data-selected-tags]');
    var form = picker.closest('form');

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
    }

    input.addEventListener('keydown', function (event) {
      if (event.key === 'Enter' || event.key === ',') {
        event.preventDefault();
        addTag(input.value.replace(/,$/, ''));
      }
    });
    input.addEventListener('change', function () { addTag(input.value); });
    selected.addEventListener('click', function (event) {
      if (event.target.matches('button')) event.target.closest('[data-tag]').remove();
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
        var text = status.running ? 'Collecting and preparing your digest…' :
          (status.disabled ? 'Automatic collection is off.' : status.next_label);
        var textNode = collectionStatus.querySelector('[data-collection-status-text]');
        if (textNode.textContent !== text) textNode.textContent = text;
        collectionStatus.querySelector('.collection-dot').classList.toggle('running', status.running);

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
    var type = card.querySelector('[data-source-type]').value;
    card.querySelectorAll('[data-fields]').forEach(function (fields) {
      var hidden = fields.dataset.fields !== type;
      fields.hidden = hidden;
      fields.querySelectorAll('input, select, textarea').forEach(function (field) {
        field.disabled = hidden;
      });
    });
  }

  function toggleLinkwardenAuth() {
    document.querySelectorAll('[data-linkwarden-fields]').forEach(function (fields) {
      var hidden = fields.dataset.linkwardenFields !== linkwardenAuth.value;
      fields.hidden = hidden;
      fields.querySelectorAll('input').forEach(function (field) {
        field.disabled = hidden;
      });
    });
  }

})();
