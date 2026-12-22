// The Work Hours page's script (M17-35; PAGES §B.8): the day modal's shell.
//
// WHAT IT DOES: it opens the native modal dialog the vendored htmx has filled with a person's day (showModal makes the
// rest of the page inert and moves the focus in; Esc closes it natively), closes it on its close buttons and on a press
// on the backdrop, keeps one void confirmation open at a time, lets the server's refusal (a 4xx or a 5xx) be swapped
// into the dialog like a 200, and after a leave press the server saved reads the day again -- the modal and the
// person's grid row together, from the server.
//
// WHAT IT DOES NOT: it holds no sentence of its own and computes no number or time -- every word and figure is the
// server's -- and it sends nothing but what htmx sends. No storage, no cookie, no location read, no inline handler, no
// eval: the panel's scripted policy is script-src 'self' and connect-src 'self', nothing more.
(function () {
  'use strict';

  var dialog = document.getElementById('work-day');
  var body = document.getElementById('work-day-body');
  if (!window.htmx || !dialog || !body || typeof dialog.showModal !== 'function') return;

  var opener = null;

  function closeDialog() {
    if (dialog.open) dialog.close();
  }

  function focusFirst() {
    var close = body.querySelector('[data-work-day-close]');
    if (close) close.focus();
  }

  document.body.addEventListener('click', function (e) {
    var t = e.target instanceof Element ? e.target : null;
    if (!t) return;
    var open = t.closest('[data-work-day-open]');
    if (open) {
      opener = open;
      return;
    }
    if (t === dialog) {
      // A press on the backdrop lands on the dialog itself, outside its content.
      closeDialog();
      return;
    }
    if (t.closest('[data-work-day-close]')) {
      closeDialog();
      return;
    }
    var cancel = t.closest('[data-work-day-void-cancel]');
    if (cancel) {
      var d = cancel.closest('details');
      if (d) d.open = false;
    }
  });

  // One void confirmation at a time: opening one closes the others.
  body.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!(d instanceof HTMLDetailsElement) || !d.open || !d.hasAttribute('data-work-day-void')) return;
    body.querySelectorAll('details[data-work-day-void][open]').forEach(function (other) {
      if (other !== d) other.open = false;
    });
  }, true);

  dialog.addEventListener('close', function () {
    if (opener && document.body.contains(opener)) {
      opener.focus();
      return;
    }
    // The grid row was swapped after a write: find the same day's button on the new row.
    if (opener && opener.getAttribute('hx-get')) {
      var again = document.querySelector('[data-work-day-open][hx-get="' + CSS.escape(opener.getAttribute('hx-get')) + '"]');
      if (again) again.focus();
    }
  });

  function ours(target) {
    return target instanceof Element && (target === body || body.contains(target));
  }

  // A refusal is the modal's own answer: swap a 4xx or a 5xx in like a 200.
  document.body.addEventListener('htmx:beforeSwap', function (e) {
    if (ours(e.detail.target) && e.detail.xhr && e.detail.xhr.status >= 400) {
      e.detail.shouldSwap = true;
      e.detail.isError = false;
    }
  });

  document.body.addEventListener('htmx:afterSwap', function (e) {
    var target = e.detail.target;
    if (target === body) {
      if (!dialog.open) dialog.showModal();
      focusFirst();
      return;
    }
    // A write inside the modal replaced the modal's content: keep the focus in the dialog.
    if (dialog.open && target instanceof Element && !document.body.contains(target)) {
      focusFirst();
      return;
    }
    // A leave press the server saved: read the day again (the modal and the person's grid row).
    if (ours(target) && target.hasAttribute('data-leave-result') && target.querySelector('[data-leave-saved]')) {
      var day = body.querySelector('[data-work-day]');
      var href = day && day.getAttribute('data-work-day-href');
      if (href) htmx.ajax('GET', href + '&refresh=1', { target: body, swap: 'innerHTML' });
    }
  });
}());
