// The Shifts page's script (M17-17; PAGES §A.7, §A.7.1, §A.7.2): the two dialogs' shell and their editors.
//
// WHAT IT DOES: it opens the native modal dialog the vendored htmx has filled (showModal makes the rest of the page
// inert and moves the focus in; Esc closes it natively), closes it on the close and Cancel buttons and on a press on
// the backdrop, toggles the day type, adds and removes time rows, lets a cover search result be picked, checks a
// press before it is sent, lets the server's refusal (a 4xx) be swapped into the dialog's own slot, and after a save
// refreshes the grid and says so in a status line.
//
// WHAT IT DOES NOT: it holds no sentence of its own -- every word it shows is the server's, read from a data attribute
// -- and it sends nothing but what htmx sends. No storage, no cookie, no location read, no inline handler, no eval: the
// panel's scripted policy is script-src 'self' and connect-src 'self', nothing more.
//
// The server answers every press again: these checks only spare a round trip.
(function () {
  'use strict';

  var editDialog = document.getElementById('shift-edit');
  var editBody = document.getElementById('shift-edit-body');
  var coverDialog = document.getElementById('shift-cover');
  var toast = document.getElementById('shift-toast');
  if (!window.htmx || !editDialog || !editBody || typeof editDialog.showModal !== 'function') return;

  var coverResults = document.getElementById('shift-cover-results');
  // The search's first state (its hint), kept as nodes so the dialog can be reset without writing markup.
  var coverResultsFirst = coverResults ? Array.prototype.slice.call(coverResults.childNodes).map(function (n) {
    return n.cloneNode(true);
  }) : [];
  var opener = null;
  var toastTimer = 0;

  function messages(form) {
    var m = form.querySelector('[data-shift-messages]');
    var get = function (name) { return m ? (m.getAttribute('data-' + name) || '') : ''; };
    return {
      noDay: get('no-day'), weeklyOffCap: get('weekly-off-cap'), sameEnds: get('same-ends'),
      noEmployee: get('no-employee'), noRows: get('no-rows'), failed: get('failed')
    };
  }

  // The first control a person would use: inside the dialog's body, else anything pressable in the dialog.
  function focusFirst(dialog) {
    var pick = 'button:not([disabled]), input:not([type="hidden"]):not([disabled]), select:not([disabled])';
    var body = dialog.querySelector('.shift-sheet-body');
    var el = (body && body.querySelector(pick)) || dialog.querySelector(pick);
    if (el) el.focus();
  }

  function openDialog(dialog) {
    if (!dialog.open) dialog.showModal();
    focusFirst(dialog);
  }

  function closeDialog(dialog) {
    if (dialog && dialog.open) dialog.close();
  }

  function slot(form) { return form.querySelector('[data-shift-result]'); }

  function say(form, text) {
    var s = slot(form);
    if (!s) return;
    s.textContent = '';
    if (!text) return;
    var p = document.createElement('p');
    p.setAttribute('role', 'alert');
    p.className = 'text-sm text-tomato';
    p.textContent = text;
    s.appendChild(p);
  }

  function rowsOf(form) { return form.querySelectorAll('[data-shift-rows] [data-shift-row]'); }

  function syncEmpty(form) {
    var hint = form.querySelector('[data-shift-empty]');
    if (hint) hint.hidden = rowsOf(form).length > 0;
  }

  function addRow(form) {
    var t = form.querySelector('template[data-shift-row-template]');
    var rows = form.querySelector('[data-shift-rows]');
    if (!t || !rows) return;
    rows.appendChild(t.content.cloneNode(true));
    syncEmpty(form);
    var added = rows.lastElementChild;
    var first = added && added.querySelector('input');
    if (first) first.focus();
  }

  // A day type chosen hides the times and sends none (the server refuses a label with a slice); none chosen sends the
  // times. Back from a label to times, an empty list is offered 08:00 -> 16:00, never the label's 00:00.
  function syncLabel(form) {
    var label = form.querySelector('[data-shift-label]');
    if (!label) return;
    var on = label.value !== '';
    var times = form.querySelector('[data-shift-times]');
    var note = form.querySelector('[data-shift-label-note]');
    var word = form.querySelector('[data-shift-label-word]');
    var section = form.querySelector('[data-shift-section]');
    var add = form.querySelector('[data-shift-add-row]');
    var pressed = form.querySelector('[data-shift-type][aria-pressed="true"]');
    if (times) times.hidden = on;
    if (note) note.hidden = !on;
    if (word && pressed) word.textContent = pressed.getAttribute('data-word') || '';
    if (add) add.hidden = on;
    if (section) section.textContent = section.getAttribute(on ? 'data-type-word' : 'data-rows-word') || '';
    form.querySelectorAll('[data-shift-rows] input').forEach(function (i) { i.disabled = on; });
  }

  function toggleType(btn) {
    var form = btn.closest('form');
    var label = form && form.querySelector('[data-shift-label]');
    if (!label) return;
    var was = btn.getAttribute('aria-pressed') === 'true';
    form.querySelectorAll('[data-shift-type]').forEach(function (b) { b.setAttribute('aria-pressed', 'false'); });
    if (was) {
      label.value = '';
      if (rowsOf(form).length === 0) addRow(form);
    } else {
      btn.setAttribute('aria-pressed', 'true');
      label.value = btn.getAttribute('data-shift-type') || '';
    }
    syncLabel(form);
    btn.focus();
  }

  function ticked(form) {
    var out = [];
    form.querySelectorAll('input[name="date"]:checked').forEach(function (i) { out.push(i.value); });
    return out;
  }

  // The client's checks, in the source's order; '' when the press may go.
  function problem(form) {
    var m = messages(form);
    if (form.getAttribute('data-shift-form') === 'cover') {
      var who = form.querySelector('[data-shift-cover-employee]');
      if (who && !who.value) return m.noEmployee;
    }
    var days = ticked(form);
    if (days.length === 0) return m.noDay;
    var label = form.querySelector('[data-shift-label]');
    if (label && label.value) {
      if (label.value === 'weekly_off') {
        var cap = parseInt(form.getAttribute('data-weekly-off-cap') || '0', 10);
        var offs = (form.getAttribute('data-weekly-offs') || '').split(' ').filter(function (d) {
          return d !== '' && days.indexOf(d) < 0;
        });
        if (cap > 0 && offs.length + days.length > cap) return m.weeklyOffCap;
      }
      return '';
    }
    var rows = rowsOf(form);
    if (rows.length === 0 && form.getAttribute('data-shift-form') === 'cover') return m.noRows;
    for (var i = 0; i < rows.length; i++) {
      var t = rows[i].querySelectorAll('input');
      if (t.length < 2 || !t[0].value || !t[1].value || t[0].value === t[1].value) return m.sameEnds;
    }
    return '';
  }

  function resetCover() {
    if (!coverDialog) return;
    var form = coverDialog.querySelector('form');
    if (!form) return;
    form.reset();
    var who = form.querySelector('[data-shift-cover-employee]');
    if (who) who.value = '';
    var picked = form.querySelector('[data-shift-cover-picked]');
    var search = form.querySelector('[data-shift-cover-search]');
    if (picked) picked.hidden = true;
    if (search) search.hidden = false;
    if (coverResults) {
      coverResults.replaceChildren.apply(coverResults, coverResultsFirst.map(function (n) { return n.cloneNode(true); }));
    }
    var rows = form.querySelector('[data-shift-rows]');
    if (rows) {
      rows.textContent = '';
      addRow(form);
    }
    say(form, '');
  }

  function pick(btn) {
    var form = btn.closest('form');
    if (!form) return;
    var who = form.querySelector('[data-shift-cover-employee]');
    var picked = form.querySelector('[data-shift-cover-picked]');
    var search = form.querySelector('[data-shift-cover-search]');
    if (who) who.value = btn.getAttribute('data-shift-pick') || '';
    var name = form.querySelector('[data-shift-cover-name]');
    var sub = form.querySelector('[data-shift-cover-sub]');
    if (name) name.textContent = btn.getAttribute('data-name') || '';
    if (sub) sub.textContent = btn.getAttribute('data-sub') || '';
    if (search) search.hidden = true;
    if (picked) {
      picked.hidden = false;
      var change = picked.querySelector('[data-shift-cover-change]');
      if (change) change.focus();
    }
    say(form, '');
  }

  function unpick(btn) {
    var form = btn.closest('form');
    if (!form) return;
    var who = form.querySelector('[data-shift-cover-employee]');
    if (who) who.value = '';
    var picked = form.querySelector('[data-shift-cover-picked]');
    var search = form.querySelector('[data-shift-cover-search]');
    if (picked) picked.hidden = true;
    if (search) {
      search.hidden = false;
      var q = search.querySelector('input');
      if (q) q.focus();
    }
  }

  function saved(form) {
    closeDialog(form.closest('dialog'));
    window.htmx.ajax('GET', window.location.pathname + window.location.search,
      { target: '#shift-board', select: '#shift-board', swap: 'outerHTML' });
    if (toast) {
      toast.textContent = toast.getAttribute('data-saved') || '';
      window.clearTimeout(toastTimer);
      toastTimer = window.setTimeout(function () { toast.textContent = ''; }, 4000);
    }
  }

  document.addEventListener('click', function (e) {
    var el = e.target;
    if (!(el instanceof Element)) return;
    if (el === editDialog || el === coverDialog) {
      // A press on the backdrop lands on the dialog element itself, outside its sheet.
      closeDialog(el);
      return;
    }
    var hit = el.closest('[data-shift-close], [data-shift-open-cover], [data-shift-type], [data-shift-add-row], ' +
      '[data-shift-remove-row], [data-shift-pick], [data-shift-cover-change], .shift-press');
    if (!hit) return;
    if (hit.matches('.shift-press')) {
      opener = hit;
    } else if (hit.matches('[data-shift-close]')) {
      closeDialog(hit.closest('dialog'));
    } else if (hit.matches('[data-shift-open-cover]')) {
      opener = hit;
      resetCover();
      openDialog(coverDialog);
    } else if (hit.matches('[data-shift-type]')) {
      toggleType(hit);
    } else if (hit.matches('[data-shift-add-row]')) {
      addRow(hit.closest('form'));
    } else if (hit.matches('[data-shift-remove-row]')) {
      var form = hit.closest('form');
      var row = hit.closest('[data-shift-row]');
      if (row) row.remove();
      if (form) syncEmpty(form);
    } else if (hit.matches('[data-shift-pick]')) {
      pick(hit);
    } else if (hit.matches('[data-shift-cover-change]')) {
      unpick(hit);
    }
  });

  [editDialog, coverDialog].forEach(function (d) {
    if (!d) return;
    d.addEventListener('close', function () {
      if (opener && document.body.contains(opener)) opener.focus();
    });
  });

  function ours(target) {
    return target instanceof Element && (target === editBody || target === coverResults ||
      target.hasAttribute('data-shift-result'));
  }

  // A refusal is a sentence for the dialog's slot: swap a 4xx or a 5xx answer in like a 200.
  document.body.addEventListener('htmx:beforeSwap', function (e) {
    if (ours(e.detail.target) && e.detail.xhr && e.detail.xhr.status >= 400) {
      e.detail.shouldSwap = true;
      e.detail.isError = false;
    }
  });

  document.body.addEventListener('htmx:beforeRequest', function (e) {
    var form = e.detail.elt;
    if (!(form instanceof HTMLFormElement) || !form.hasAttribute('data-shift-form')) return;
    var text = problem(form);
    if (text) {
      e.preventDefault();
      say(form, text);
      return;
    }
    say(form, '');
  });

  document.body.addEventListener('htmx:sendError', function (e) {
    var form = e.detail.elt;
    if (form instanceof HTMLFormElement && form.hasAttribute('data-shift-form')) say(form, messages(form).failed);
  });

  document.body.addEventListener('htmx:afterSwap', function (e) {
    var target = e.detail.target;
    if (target === editBody) {
      var form = editBody.querySelector('form[data-shift-form]');
      if (form) {
        syncLabel(form);
        syncEmpty(form);
      }
      openDialog(editDialog);
      return;
    }
    if (target instanceof Element && target.hasAttribute('data-shift-result') && target.querySelector('[data-shift-saved]')) {
      saved(target.closest('form'));
    }
  });
}());
