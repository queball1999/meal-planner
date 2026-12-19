/**
 * instore.js - the shopping-mode checklist.
 *
 * Everything here optimises for one situation: standing in an aisle, one hand
 * on a trolley, glancing at a phone. Ticking is instant and local; the server
 * is told afterwards and a failure rolls the row back rather than blocking.
 */

'use strict';

(function () {
    // Adding an item reloads: which aisle it lands in is the server's call.
    // Wired before the list check below, since it also works on an empty page.
    const addForm = document.getElementById('instore-add');
    if (addForm) {
        const name = document.getElementById('instore-add-name');
        const btn = addForm.querySelector('button');
        addForm.addEventListener('submit', function (e) {
            e.preventDefault();
            if (!name.value.trim()) return;
            btn.disabled = true;
            fetch('/list/items', {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/x-www-form-urlencoded',
                    'X-CSRF-Token': csrf(),
                },
                body: 'name=' + encodeURIComponent(name.value.trim()),
            })
                .then(function (r) { return r.json(); })
                .then(function (d) {
                    if (!d.ok) throw new Error(d.error);
                    window.location.reload();
                })
                .catch(function (err) {
                    btn.disabled = false;
                    if (window.showToast) window.showToast((err && err.message) || 'Could not add that - check your signal', 'error');
                });
        });
    }

    const root = document.getElementById('instore');
    if (!root) return;

    const remainingEl = document.getElementById('instore-remaining');
    const cartEl = document.getElementById('instore-cart');
    const hideToggle = document.getElementById('instore-hide-checked');
    const allHiddenEl = document.getElementById('instore-all-hidden');
    const HIDE_KEY = 'goeat.instore.hideChecked';
    const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)');

    function hiding() {
        return root.classList.contains('instore--hide-checked');
    }

    function csrf() {
        const f = document.getElementById('csrf-token');
        if (f) return f.value;
        const inForm = document.querySelector('#csrf-form input[name]');
        return inForm ? inForm.value : '';
    }

    function money(text) {
        return parseFloat(String(text).replace(/[^0-9.]/g, '')) || 0;
    }

    function fmt(n) {
        return '$' + n.toFixed(2);
    }

    function recount() {
        let remaining = 0;
        root.querySelectorAll('[data-aisle]').forEach(function (aisle) {
            const left = aisle.querySelectorAll('[data-instore-row]:not(.instore-row--checked)').length;
            const badge = aisle.querySelector('[data-aisle-count]');
            if (badge) badge.textContent = left;
            // A finished aisle collapses rather than disappearing: it still
            // has to be reachable to undo a mis-tap.
            aisle.classList.toggle('instore-aisle--done', left === 0);
            remaining += left;
        });
        if (remainingEl) remainingEl.textContent = remaining;
        // With every row ticked and hidden, say so instead of showing a blank
        // page. Wait for any row still folding away before showing it.
        if (allHiddenEl) {
            allHiddenEl.hidden = !(hiding() && remaining === 0 &&
                !root.querySelector('.instore-row--leaving'));
        }
    }

    // Fold a just-ticked row away rather than letting it vanish under the
    // thumb: pin its height, then animate height and opacity to 0.
    function leave(row) {
        if (reduceMotion.matches) return;
        row.style.height = row.offsetHeight + 'px';
        row.classList.add('instore-row--leaving');
        void row.offsetHeight; // commit the pinned height before collapsing
        row.style.height = '0px';
        row.style.opacity = '0';
        let done = false;
        function finish() {
            if (done) return;
            done = true;
            row.classList.remove('instore-row--leaving');
            row.style.height = '';
            row.style.opacity = '';
            recount();
        }
        row.addEventListener('transitionend', function onEnd(e) {
            if (e.target !== row) return; // ignore transitions inside the row
            row.removeEventListener('transitionend', onEnd);
            finish();
        });
        setTimeout(finish, 400); // in case transitionend never fires
    }

    function setHiding(on) {
        root.classList.toggle('instore--hide-checked', on);
        try { localStorage.setItem(HIDE_KEY, on ? '1' : '0'); } catch (_) {}
        recount();
    }

    if (hideToggle) {
        let saved = false;
        try { saved = localStorage.getItem(HIDE_KEY) === '1'; } catch (_) {}
        hideToggle.checked = saved;
        setHiding(saved);
        hideToggle.addEventListener('change', function () {
            setHiding(hideToggle.checked);
        });
    }

    function setChecked(row, on) {
        row.classList.toggle('instore-row--checked', on);
        const btn = row.querySelector('.instore-row__btn');
        if (btn) btn.setAttribute('aria-pressed', on ? 'true' : 'false');

        const price = money(row.querySelector('.instore-row__price').textContent);
        if (cartEl) {
            cartEl.textContent = fmt(money(cartEl.textContent) + (on ? price : -price));
        }
        if (on && hiding()) leave(row);
        recount();
    }

    root.addEventListener('click', function (e) {
        const row = e.target.closest('[data-instore-row]');
        if (!row) return;
        // A viewer can look at the list but not tick it (the server would 403).
        if (document.body.dataset.role === 'viewer') return;

        const on = !row.classList.contains('instore-row--checked');
        // Flip first: at the shelf, the tick has to feel immediate, and a
        // round trip over shop wi-fi is not something to wait on.
        setChecked(row, on);

        fetch('/list/' + row.dataset.id + '/check' + window.location.search, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/x-www-form-urlencoded',
                'X-CSRF-Token': csrf(),
            },
            body: 'checked=' + (on ? '1' : '0'),
        })
            .then(function (r) {
                if (!r.ok) throw new Error('save failed');
            })
            .catch(function () {
                // Roll back rather than leaving the phone disagreeing with the
                // list the rest of the household can see.
                setChecked(row, !on);
                if (window.showToast) window.showToast('Could not save that - check your signal', 'error');
            });
    });

    // Keep the screen on. A phone that sleeps between aisles means unlocking
    // it with one hand at every shelf.
    //
    // Best-effort by design: Wake Lock needs a secure context and is missing
    // on several browsers, and this is a convenience - a page that refused to
    // work without it would be worse than one that occasionally dims.
    let lock = null;
    async function acquireLock() {
        if (!('wakeLock' in navigator)) return;
        try {
            lock = await navigator.wakeLock.request('screen');
        } catch (_) {
            lock = null;
        }
    }
    acquireLock();

    // The lock is dropped whenever the tab is hidden, so it has to be taken
    // again on return - otherwise it survives exactly one glance away.
    document.addEventListener('visibilitychange', function () {
        if (document.visibilityState === 'visible' && lock === null) acquireLock();
    });
})();
