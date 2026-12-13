/**
 * main.js - global JS for Go Eat.
 * Dark mode toggle, hamburger nav, toast notifications, autosave.
 */

'use strict';

// ── MDI icon markup (pictogrammers.com/library/mdi) ───────────────────────

const ICONS = {
    sun:  '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M3.55,19.09L4.96,20.5L6.76,18.71L5.34,17.29M12,6C8.69,6 6,8.69 6,12S8.69,18 12,18 18,15.31 18,12C18,8.68 15.31,6 12,6M20,13H23V11H20M17.24,18.71L19.04,20.5L20.45,19.09L18.66,17.29M20.45,5L19.04,3.6L17.24,5.39L18.66,6.81M13,1H11V4H13M6.76,5.39L4.96,3.6L3.55,5L5.34,6.81L6.76,5.39M1,13H4V11H1M13,20H11V23H13Z"/></svg>',
    moon: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M17.75,4.09L15.22,6.03L16.13,9.09L13.5,7.28L10.87,9.09L11.78,6.03L9.25,4.09L12.44,4L13.5,1L14.56,4L17.75,4.09M21.25,11L19.61,12.25L20.2,14.23L18.5,13.06L16.8,14.23L17.39,12.25L15.75,11L17.81,10.95L18.5,9L19.19,10.95L21.25,11M18.97,15.95C19.8,15.87 20.69,17.05 20.16,17.8C19.84,18.25 19.5,18.67 19.08,19.07C15.17,23 8.84,23 4.94,19.07C1.03,15.17 1.03,8.83 4.94,4.93C5.34,4.53 5.76,4.17 6.21,3.85C6.96,3.32 8.14,4.21 8.06,5.04C7.79,7.9 8.75,10.87 10.95,13.06C13.14,15.26 16.1,16.22 18.97,15.95M17.33,17.97C14.5,17.81 11.7,16.64 9.53,14.5C7.36,12.31 6.2,9.5 6.04,6.68C3.23,9.82 3.34,14.64 6.35,17.66C9.37,20.67 14.19,20.78 17.33,17.97Z"/></svg>',
    check: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M21,7L9,19L3.5,13.5L4.91,12.09L9,16.17L19.59,5.59L21,7Z"/></svg>',
    close: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M19,6.41L17.59,5L12,10.59L6.41,5L5,6.41L10.59,12L5,17.59L6.41,19L12,13.41L17.59,19L19,17.59L13.41,12L19,6.41Z"/></svg>',
    information: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M13,9H11V7H13M13,17H11V11H13M12,2A10,10 0 0,0 2,12A10,10 0 0,0 12,22A10,10 0 0,0 22,12A10,10 0 0,0 12,2Z"/></svg>',
    alert: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M13,13H11V7H13M13,17H11V15H13M12,2A10,10 0 0,0 2,12A10,10 0 0,0 12,22A10,10 0 0,0 22,12A10,10 0 0,0 12,2Z"/></svg>',
    eye: '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12,9A3,3 0 0,1 15,12A3,3 0 0,1 12,15A3,3 0 0,1 9,12A3,3 0 0,1 12,9M12,4.5C17,4.5 21.27,7.61 23,12C21.27,16.39 17,19.5 12,19.5C7,19.5 2.73,16.39 1,12C2.73,7.61 7,4.5 12,4.5M3.18,12C4.83,15.36 8.24,17.5 12,17.5C15.76,17.5 19.17,15.36 20.82,12C19.17,8.64 15.76,6.5 12,6.5C8.24,6.5 4.83,8.64 3.18,12Z"/></svg>',
    'eye-off': '<svg class="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M2,5.27L3.28,4L20,20.72L18.73,22L15.65,18.92C14.5,19.3 13.28,19.5 12,19.5C7,19.5 2.73,16.39 1,12C1.69,10.24 2.79,8.69 4.19,7.46L2,5.27M12,9A3,3 0 0,1 15,12C15,12.35 14.94,12.69 14.83,13L11,9.17C11.31,9.06 11.65,9 12,9M12,4.5C17,4.5 21.27,7.61 23,12C22.18,14.08 20.79,15.88 19,17.19L17.58,15.76C18.94,14.82 20.06,13.54 20.82,12C19.17,8.64 15.76,6.5 12,6.5C10.91,6.5 9.84,6.68 8.84,7L7.3,5.47C8.74,4.85 10.33,4.5 12,4.5M3.18,12C4.83,15.36 8.24,17.5 12,17.5C12.69,17.5 13.37,17.43 14,17.29L11.72,15C10.29,14.85 9.15,13.71 9,12.28L5.6,8.87C4.61,9.72 3.78,10.78 3.18,12Z"/></svg>',
};

// ── Theme ─────────────────────────────────────────────────────────────────
// Families selectable in Settings: 'auto' (default, follows system
// light/dark), 'light', 'dark', 'nord', 'pink'. 'pink' isn't a single look -
// like 'auto' it has a light and a dark side (--pinkMode, remembered
// separately), and the header sun/moon button is what flips it, same as it
// flips plain light/dark. Everything here is client-side only
// (localStorage) - a personal display preference, not a household setting,
// so it isn't part of the server-backed Settings autosave.
const THEME_FAMILIES = ['auto', 'light', 'dark', 'nord', 'pink'];
const DARK_FAMILIES = ['dark', 'nord']; // families with no light/dark split of their own

function resolveDataTheme(family, pinkMode) {
    if (family === 'auto') return '';
    if (family === 'pink') return pinkMode === 'dark' ? 'pink-dark' : 'pink-light';
    return family;
}

function goeatApplyTheme(family, pinkMode) {
    const root = document.documentElement;
    const resolved = resolveDataTheme(family, pinkMode);
    if (resolved === '') {
        delete root.dataset.theme;
    } else {
        root.dataset.theme = resolved;
    }
    try {
        localStorage.setItem('theme', family);
        if (family === 'pink') localStorage.setItem('pinkMode', pinkMode);
    } catch (_) {}

    const btn  = document.getElementById('themeToggle');
    const icon = btn && btn.querySelector('.theme-icon');
    if (icon) {
        const isDark = family === 'auto'
            ? window.matchMedia('(prefers-color-scheme: dark)').matches
            : family === 'pink' ? pinkMode === 'dark' : DARK_FAMILIES.indexOf(family) !== -1;
        icon.innerHTML = isDark ? ICONS.sun : ICONS.moon;
    }

    const select = document.getElementById('themeSelect');
    if (select && select.value !== family) select.value = family;
}

(function initTheme() {
    const storedFamily = localStorage.getItem('theme');
    const storedPinkMode = localStorage.getItem('pinkMode');
    const family = THEME_FAMILIES.indexOf(storedFamily) !== -1 ? storedFamily : 'auto';
    const systemPrefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    const pinkMode = (storedPinkMode === 'light' || storedPinkMode === 'dark')
        ? storedPinkMode
        : (systemPrefersDark ? 'dark' : 'light');
    goeatApplyTheme(family, pinkMode);

    const btn = document.getElementById('themeToggle');
    if (btn) {
        btn.addEventListener('click', function () {
            const current = localStorage.getItem('theme') || 'auto';
            if (current === 'pink') {
                const currentPinkMode = localStorage.getItem('pinkMode') === 'dark' ? 'dark' : 'light';
                goeatApplyTheme('pink', currentPinkMode === 'dark' ? 'light' : 'dark');
                return;
            }
            const currentIsDark = current === 'auto'
                ? window.matchMedia('(prefers-color-scheme: dark)').matches
                : DARK_FAMILIES.indexOf(current) !== -1;
            goeatApplyTheme(currentIsDark ? 'light' : 'dark');
        });
    }

    const select = document.getElementById('themeSelect');
    if (select) {
        select.value = family;
        select.addEventListener('change', function () {
            const storedPinkMode = localStorage.getItem('pinkMode');
            const nextPinkMode = (storedPinkMode === 'light' || storedPinkMode === 'dark')
                ? storedPinkMode
                : (window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
            goeatApplyTheme(select.value, nextPinkMode);
        });
    }
})();

// ── Header search: debounced auto-submit ─────────────────────────────────
// Every form.header-search-form (the inline desktop field and the one inside
// the mobile #searchPop popover) submits itself a short beat after typing
// stops - there is no search button. Enter still submits immediately.

(function initHeaderSearch() {
    const DEBOUNCE_MS = 400;
    const MIN_CHARS = 2;

    document.querySelectorAll('form[data-autosearch]').forEach(function (form) {
        const input = form.querySelector('input[name="q"]');
        if (!input) return;
        let timer;
        let lastSubmitted = null;

        function go() {
            const q = input.value.trim();
            if (q.length < MIN_CHARS || q === lastSubmitted) return;
            lastSubmitted = q;
            form.submit();
        }

        input.addEventListener('input', function () {
            clearTimeout(timer);
            timer = setTimeout(go, DEBOUNCE_MS);
        });
        form.addEventListener('submit', function () {
            clearTimeout(timer);
            lastSubmitted = input.value.trim();
        });
    });
})();

// ── Header fit: collapse in stages instead of clipping the nav ────────────
// See "Header fit stages" in layout.css. Resets to the full header, then
// steps data-compact up until .site-nav no longer overflows. Below the
// hamburger breakpoint .site-nav is display:none, so it never overflows and
// the header stays at stage 0 (the media query handles that layout).

(function initHeaderFit() {
    const header = document.querySelector('.site-header');
    const nav = header && header.querySelector('.site-nav');
    if (!nav) return;
    const MAX_STAGE = 3;

    nav.querySelectorAll('.nav-link').forEach(function (a) {
        const label = a.querySelector('span');
        if (label && !a.title) a.title = label.textContent.trim();
    });

    function overflowing() {
        return nav.scrollWidth > nav.clientWidth + 1;
    }

    function fit() {
        header.removeAttribute('data-compact');
        for (let stage = 1; stage <= MAX_STAGE && overflowing(); stage++) {
            header.setAttribute('data-compact', String(stage));
        }
    }

    fit();
    if (window.ResizeObserver) {
        new ResizeObserver(fit).observe(header);
    } else {
        window.addEventListener('resize', fit);
    }
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(fit);
})();

// ── Toast notification system ─────────────────────────────────────────────
// Universal module: window.showToast(message, type, duration) covers every
// status this app raises (autosave results, AI test connection, settings
// validation errors, ...). type is 'success' | 'info' | 'warning' | 'error',
// default 'info'; duration is ms before auto-dismiss, 0 = stays until closed.

const TOAST_ICONS = {
    success: ICONS.check,
    info:    ICONS.information,
    warning: ICONS.alert,
    error:   ICONS.alert, // not ICONS.close - that would duplicate the dismiss X
};

(function initToast() {
    let container = null;
    function getContainer() {
        if (!container) {
            container = document.getElementById('toast-container');
        }
        if (!container) {
            container = document.createElement('div');
            container.id = 'toast-container';
            container.setAttribute('role', 'region');
            container.setAttribute('aria-live', 'polite');
            container.setAttribute('aria-atomic', 'true');
            document.body.appendChild(container);
        }
        return container;
    }

    function showToast(msg, type, duration) {
        type = (type && TOAST_ICONS[type]) ? type : 'info';
        duration = duration === undefined ? 10000 : duration;

        const t = document.createElement('div');
        t.className = 'toast toast--' + type;
        t.setAttribute('role', 'status');
        t.innerHTML = '<span class="toast__icon">' + TOAST_ICONS[type] + '</span>' +
                      '<span class="toast__msg"></span>' +
                      '<button class="toast__close" type="button" aria-label="Dismiss notification">' + ICONS.close + '</button>';
        // textContent, never innerHTML: toast messages routinely carry
        // server-supplied strings (validation errors, fetch failures).
        t.querySelector('.toast__msg').textContent = String(msg);

        const closeButton = t.querySelector('.toast__close');

        getContainer().appendChild(t);
        requestAnimationFrame(function () { t.classList.add('toast--visible'); });

        // Guarded: click-anywhere, the close button, and the auto-dismiss
        // timer can all fire for the same toast - without this a second
        // call re-arms transitionend on an element already mid-removal.
        let dismissed = false;
        function dismiss() {
            if (dismissed) return;
            dismissed = true;
            t.classList.remove('toast--visible');
            t.addEventListener('transitionend', function () { t.remove(); }, { once: true });
        }

        t.addEventListener('click', dismiss);
        closeButton.addEventListener('click', function (e) {
            e.stopPropagation();
            dismiss();
        });

        // Hovering pauses the countdown so a toast can be read; leaving
        // restarts it, so every toast still dismisses itself eventually.
        if (duration > 0) {
            let timer = setTimeout(dismiss, duration);
            t.addEventListener('mouseenter', function () { clearTimeout(timer); });
            t.addEventListener('mouseleave', function () {
                clearTimeout(timer);
                timer = setTimeout(dismiss, duration);
            });
        }

        return { dismiss: dismiss };
    }

    window.showToast    = showToast;
    window.toastSuccess = function (msg, duration) { return showToast(msg, 'success', duration); };
    window.toastInfo    = function (msg, duration) { return showToast(msg, 'info', duration); };
    window.toastWarning = function (msg, duration) { return showToast(msg, 'warning', duration); };
    window.toastError   = function (msg, duration) { return showToast(msg, 'error', duration); };

    // Server-rendered notifications (redirect-after-POST results) arrive as
    // window.__notify from layout.html and funnel through the same toasts as
    // client-side ones, so there's a single notification system, not two.
    // Notify kind uses "danger" (server-side naming); toasts use "error" -
    // map it.
    if (window.__notify && window.__notify.msg) {
        var kind = window.__notify.kind === 'danger' ? 'error' : (window.__notify.kind || 'info');
        showToast(window.__notify.msg, kind);
    }
})();

// ── Password show/hide toggle ─────────────────────────────────────────────
// Wraps every password field with a visibility toggle button. Every password
// field in this app is present in its page's initial HTML, so a single pass
// at DOMContentLoaded covers all of them.

function wirePasswordToggle(input) {
    if (!input || input.closest('.password-field-wrap')) return;

    // Password-manager opt-out hints (Bitwarden, LastPass, 1Password,
    // Dashlane) only on secret fields like API keys and tokens, which are
    // marked autocomplete="off". Real credential fields (login, setup,
    // account) must stay visible to password managers so autofill works.
    if (input.getAttribute('autocomplete') === 'off') {
        input.setAttribute('data-lpignore', 'true');
        input.setAttribute('data-1p-ignore', 'true');
        input.setAttribute('data-bwignore', 'true');
        input.setAttribute('data-form-type', 'other');
    }

    const wrapper = document.createElement('span');
    wrapper.className = 'password-field-wrap';
    input.parentNode.insertBefore(wrapper, input);
    wrapper.appendChild(input);

    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'password-toggle';
    button.setAttribute('aria-label', 'Show password');
    button.innerHTML = ICONS.eye;
    wrapper.appendChild(button);

    function toggle() {
        const show = input.type === 'password';
        input.type = show ? 'text' : 'password';
        button.innerHTML = show ? ICONS['eye-off'] : ICONS.eye;
        button.setAttribute('aria-label', show ? 'Hide password' : 'Show password');
    }

    button.addEventListener('click', function () {
        toggle();
        input.focus();
    });
}

document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('input[type="password"]').forEach(wirePasswordToggle);
});

// Ctrl+Space toggles whichever password field currently has focus.
document.addEventListener('keydown', function (e) {
    if (!e.ctrlKey || e.code !== 'Space') return;
    const wrapper = document.activeElement && document.activeElement.closest('.password-field-wrap');
    if (!wrapper) return;
    const input = wrapper.querySelector('input');
    const button = wrapper.querySelector('.password-toggle');
    if (!input || !button) return;
    e.preventDefault();
    button.click();
});

// ── Declarative actions (the CSP refuses inline onclick/onchange) ─────────
// data-autosubmit on a control submits its form when it changes (the pager's
// rows-per-page select); data-print on a button prints the page.
document.addEventListener('change', function (e) {
    const el = e.target;
    if (el.matches && el.matches('[data-autosubmit]') && el.form) el.form.submit();
});
document.addEventListener('click', function (e) {
    if (e.target.closest && e.target.closest('[data-print]')) window.print();
});

// ── Store split rebalance (stores page + setup wizard) ────────────────────
//
// vals holds each store's share with vals[idx] just set by the user. The
// others are rescaled in proportion to what they had so the total stays at
// 100 - or split evenly when they were all zero - and rounded to whole
// steps by largest remainder, so the sum is exact. Mutates and returns vals.

window.rebalanceShares = function (vals, idx, step) {
    step = step || 5;
    const units = Math.round(100 / step);
    const mine = Math.min(units, Math.max(0, Math.round(vals[idx] / step)));
    vals[idx] = mine * step;
    const others = [];
    vals.forEach(function (v, i) { if (i !== idx) others.push(i); });
    if (!others.length) return vals;
    const left = units - mine;
    const had = others.reduce(function (t, i) { return t + Math.max(0, vals[i]); }, 0);
    const want = others.map(function (i) {
        return had > 0 ? Math.max(0, vals[i]) / had * left : left / others.length;
    });
    const got = want.map(Math.floor);
    let spare = left - got.reduce(function (t, n) { return t + n; }, 0);
    want.map(function (w, k) { return k; })
        .sort(function (a, b) { return (want[b] - got[b]) - (want[a] - got[a]); })
        .forEach(function (k) { if (spare > 0) { got[k]++; spare--; } });
    others.forEach(function (i, k) { vals[i] = got[k] * step; });
    return vals;
};

// ── Image lightbox ────────────────────────────────────────────────────────
// Clicking an <img data-lightbox> shows it full-screen over everything,
// modals included. Closes on a click anywhere, the x, or Escape; focus goes
// back to the image. Lives on <body>, outside any modal overlay, so the
// modal's own Escape handler never sees the key and stays open underneath.

(function initLightbox() {
    let box = null;
    let opener = null;

    function close() {
        if (!box) return;
        box.remove();
        box = null;
        if (opener && document.body.contains(opener)) opener.focus();
        opener = null;
    }

    function open(img) {
        close();
        opener = img;
        box = document.createElement('div');
        box.className = 'lightbox';
        box.setAttribute('role', 'dialog');
        box.setAttribute('aria-modal', 'true');
        box.setAttribute('aria-label', img.alt || 'Image');
        const big = document.createElement('img');
        big.className = 'lightbox__img';
        big.src = img.currentSrc || img.src;
        big.alt = img.alt || '';
        const x = document.createElement('button');
        x.type = 'button';
        x.className = 'lightbox__close';
        x.setAttribute('aria-label', 'Close');
        x.textContent = '×';
        box.append(big, x);
        if (img.alt) {
            const cap = document.createElement('p');
            cap.className = 'lightbox__caption';
            cap.textContent = img.alt;
            box.appendChild(cap);
        }
        box.addEventListener('click', close);
        box.addEventListener('keydown', function (e) {
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
            else if (e.key === 'Tab') { e.preventDefault(); } // only the x is focusable
        });
        document.body.appendChild(box);
        x.focus();
    }

    document.addEventListener('click', function (e) {
        const img = e.target.closest && e.target.closest('img[data-lightbox]');
        if (!img) return;
        e.preventDefault();
        open(img);
    });
    document.addEventListener('keydown', function (e) {
        if ((e.key === 'Enter' || e.key === ' ') && e.target.matches && e.target.matches('img[data-lightbox]')) {
            e.preventDefault();
            open(e.target);
        }
    });
})();

// ── CSRF token helper (shared by autosave and fetch calls) ────────────────

function goeatCSRF() {
    const f = document.getElementById('csrf-token');
    return f ? f.value : '';
}

// ── Autosave with debounce ────────────────────────────────────────────────
// Forms with data-autosave="true" are saved on any change event after 800ms.
// The form action endpoint must accept a POST and return 2xx or a redirect.

(function initAutosave() {
    document.querySelectorAll('form[data-autosave]').forEach(function (form) {
        let timer;
        let saving = false;

        function save() {
            if (saving) return;
            saving = true;

            const fd = new FormData(form);
            const url = form.getAttribute('action') || window.location.pathname;

            // Attach CSRF token both in FormData (if not already present via hidden input)
            // and as a header so the middleware accepts it.
            const token = goeatCSRF();

            fetch(url, {
                method: 'POST',
                body: fd,
                headers: token ? { 'X-CSRF-Token': token } : {},
                redirect: 'manual' // don't follow server redirects - success is any 2xx or 3xx
            })
            .then(function (r) {
                // 2xx = ok; 0 = opaque redirect (fetch redirect:manual); both mean saved.
                if (r.ok || r.status === 0 || (r.status >= 300 && r.status < 400)) {
                    window.showToast && window.showToast('Saved', 'success');
                } else {
                    window.showToast && window.showToast('Save failed (' + r.status + ')', 'error');
                }
            })
            .catch(function (err) {
                window.showToast && window.showToast('Save failed', 'error');
            })
            .finally(function () { saving = false; });
        }

        form.addEventListener('change', function () {
            clearTimeout(timer);
            timer = setTimeout(save, 800);
        });

        // Submit button still works normally - just prevent double-save.
        form.addEventListener('submit', function () {
            clearTimeout(timer);
        });
    });
})();

// ── Choices.js enhancement ───────────────────────────────────────────────
// Any <select data-choices> becomes a searchable dropdown. Multi-selects
// (<select data-choices multiple>) get removable tags. Loaded from the
// vendored choices.min.js (see layout.html); no-ops if that failed to load.

(function initChoices() {
    if (typeof window.Choices === 'undefined') return;
    var selects = document.querySelectorAll('select[data-choices]');
    for (var i = 0; i < selects.length; i++) {
        var el = selects[i];
        if (el.dataset.choicesReady) continue;
        el.dataset.choicesReady = '1';
        // data-choices-add lets the user type a value that is not in the
        // list; it is posted as the typed text instead of an option value.
        var canAdd = el.hasAttribute('data-choices-add');
        var ch = new window.Choices(el, {
            searchEnabled: true,
            shouldSort: false,
            itemSelectText: '',
            removeItemButton: el.multiple,
            allowHTML: false,
            addItems: true,
            addChoices: canAdd,
            addItemText: function (value) { return 'Press Enter to add "' + value + '"'; },
        });
        if (el.closest('.modal-dialog')) floatChoicesDropdown(el, ch);
    }

    // A dialog scrolls (overflow-y: auto), which clips an absolutely placed
    // dropdown to the dialog's box. While open, the list is pinned with
    // position: fixed under (or above) the field so it can hang past the
    // dialog's edge, and it follows the field on scroll or resize.
    function floatChoicesDropdown(el, ch) {
        var outer = ch.containerOuter.element;
        var list = ch.dropdown.element;
        var place = function () {
            var r = outer.getBoundingClientRect();
            var below = window.innerHeight - r.bottom;
            list.style.position = 'fixed';
            list.style.left = r.left + 'px';
            list.style.width = r.width + 'px';
            list.style.zIndex = '1100'; // above .modal-overlay (1000)
            if (below < 220 && r.top > below) {
                list.style.top = 'auto';
                list.style.bottom = (window.innerHeight - r.top) + 'px';
            } else {
                list.style.top = r.bottom + 'px';
                list.style.bottom = 'auto';
            }
        };
        var reset = function () {
            ['position', 'left', 'width', 'zIndex', 'top', 'bottom'].forEach(function (p) { list.style[p] = ''; });
            window.removeEventListener('resize', place);
            document.removeEventListener('scroll', place, true);
        };
        el.addEventListener('showDropdown', function () {
            place();
            window.addEventListener('resize', place);
            document.addEventListener('scroll', place, true);
        });
        el.addEventListener('hideDropdown', reset);
        // Typing or picking can change the field's height (tags wrap).
        el.addEventListener('change', function () { if (list.style.position) place(); });
        el.addEventListener('search', function () { if (list.style.position) place(); });
    }
    // For a Choices instance a page builds itself (it needs options other than
    // the defaults, or fills its list after load).
    window.goeat = window.goeat || {};
    window.goeat.floatChoicesDropdown = floatChoicesDropdown;
})();

// ── Auto-filter ───────────────────────────────────────────────────────────
// A GET form marked data-autofilter submits itself instead of waiting for a
// Filter button: text fields on a debounce, everything discrete (select,
// date, checkbox, radio) the moment it changes. Every list page's Filter
// button is gone, so this is the only way those filters are applied.
//
// Two problems come with submitting a *navigation* while the user is typing,
// and both are handled here rather than per page:
//
//   1. The new document arrives with focus on <body>, so the next keystroke
//      goes nowhere. The field name and caret position are stashed in
//      sessionStorage keyed by pathname and restored on load.
//   2. The old rows sit there looking live for the whole round trip. If the
//      form names a data-skeleton target, its contents are swapped for
//      shimmer rows the instant the request starts.

(function initAutoFilter() {
    const DEBOUNCE_MS = 450;
    const FOCUS_KEY = 'goeat:autofilter:focus';

    function isTextual(el) {
        if (el.tagName === 'TEXTAREA') return true;
        if (el.tagName !== 'INPUT') return false;
        return ['text', 'search', 'number', 'tel', 'url', 'email'].indexOf(el.type) !== -1;
    }

    // Fills the target with shimmer placeholders. A <tbody> needs real rows
    // with the right column count or the table collapses mid-request, which
    // looks worse than showing nothing; anything else gets plain bars.
    function paintSkeleton(target) {
        if (!target) return;
        const rows = Math.min(Math.max(target.children.length, 3), 8);
        if (target.tagName === 'TBODY') {
            const table = target.closest('table');
            const head = table && table.querySelector('thead tr');
            const cols = head ? head.children.length : 1;
            let html = '';
            for (let i = 0; i < rows; i++) {
                html += '<tr aria-hidden="true"><td colspan="' + cols + '">' +
                        '<div class="skeleton-row"></div></td></tr>';
            }
            target.innerHTML = html;
            return;
        }
        let html = '';
        for (let i = 0; i < rows; i++) {
            html += '<div class="skeleton-row" aria-hidden="true" style="margin:var(--sp-3) 0"></div>';
        }
        target.innerHTML = html;
    }

    function rememberFocus(field) {
        if (!field || !field.name) return;
        const state = { path: window.location.pathname, name: field.name, pos: null };
        // selectionStart throws on input types that have no text selection
        // (date, checkbox, ...), which is exactly the set where there is no
        // caret worth restoring.
        try { state.pos = field.selectionStart; } catch (_) {}
        try { sessionStorage.setItem(FOCUS_KEY, JSON.stringify(state)); } catch (_) {}
    }

    function restoreFocus() {
        let state;
        try {
            const raw = sessionStorage.getItem(FOCUS_KEY);
            if (!raw) return;
            sessionStorage.removeItem(FOCUS_KEY);
            state = JSON.parse(raw);
        } catch (_) { return; }
        if (!state || state.path !== window.location.pathname) return;

        const field = document.querySelector('[data-autofilter] [name="' + CSS.escape(state.name) + '"]');
        if (!field) return;
        field.focus();
        if (state.pos !== null && state.pos !== undefined) {
            try { field.setSelectionRange(state.pos, state.pos); } catch (_) {}
        }
    }

    document.querySelectorAll('form[data-autofilter]').forEach(function (form) {
        let timer;

        function go(field) {
            clearTimeout(timer);
            rememberFocus(field);
            const sel = form.getAttribute('data-skeleton');
            if (sel) paintSkeleton(document.querySelector(sel));
            form.submit();
        }

        form.addEventListener('input', function (e) {
            const el = e.target;
            if (!isTextual(el)) return;
            clearTimeout(timer);
            timer = setTimeout(function () { go(el); }, DEBOUNCE_MS);
        });

        form.addEventListener('change', function (e) {
            const el = e.target;
            if (isTextual(el)) return; // its own debounce owns it
            go(el);
        });

        // Enter in a text field applies immediately rather than waiting out
        // the debounce - the form has no submit button left to press.
        form.addEventListener('keydown', function (e) {
            if (e.key !== 'Enter') return;
            if (!isTextual(e.target)) return;
            e.preventDefault();
            go(e.target);
        });
    });

    restoreFocus();
})();

// ── Auto-submit ───────────────────────────────────────────────────────────
// A form marked data-autosubmit saves itself on a debounce instead of waiting
// for a Save button, and navigates to the server's response the way a normal
// submit would.
//
// Distinct from data-autosave above, which posts in the background and shows a
// toast: this is for a form whose result changes the page around it - the plan
// day's people picker rescales that day's recipes and rebuilds the shopping
// list, so the page has to come back rendered from the new state.
//
// Distinct from data-autofilter too: that is a GET navigation that restores the
// caret afterwards; this is a POST whose response is a redirect.

// A flat debounce can't tell "still filling this in" from "done", so this reads
// the popover instead of guessing from a clock alone:
//
//   - while a panel inside the form is open, the user is mid-task, so the idle
//     window is much longer and every interaction (change, typing, a click on
//     the +/- stepper) restarts it;
//   - closing the panel is the "done" signal - save immediately, no wait;
//   - a form with no panel keeps the original short debounce.
//
// The long window is still a safety net rather than a trap: if the panel is
// left open and idle it saves anyway, and the reload reopens it (popover.js,
// data-popover-restore), so nothing is lost either way.

(function initAutoSubmit() {
    const IDLE_MS = 700;        // no popover in play
    const IDLE_OPEN_MS = 2500;  // a panel in this form is open - they're still working

    document.querySelectorAll('form[data-autosubmit]').forEach(function (form) {
        let timer = null;
        let dirty = false;

        function panelOpen() {
            const panel = form.querySelector('[data-popover-panel]');
            return !!(panel && panel.classList.contains('popover--open'));
        }

        function submitNow() {
            clearTimeout(timer);
            timer = null;
            if (!dirty) return;
            dirty = false;
            form.submit();
        }

        function schedule() {
            clearTimeout(timer);
            timer = setTimeout(submitNow, panelOpen() ? IDLE_OPEN_MS : IDLE_MS);
        }

        form.addEventListener('change', function () {
            // Ticking three people off a list is one intent; firing a rescale
            // between each tick would be three round trips and two wrong
            // shopping lists.
            dirty = true;
            schedule();
        });

        // Activity that isn't a `change` yet - typing in the headcount box, or
        // clicking the guest stepper - still means "not finished", so it
        // restarts the window rather than letting it run out mid-edit.
        form.addEventListener('input', function () { if (dirty) schedule(); });
        form.addEventListener('click', function () { if (dirty) schedule(); });

        // Panel closed: they're done. Save now instead of waiting out the idle.
        form.addEventListener('goeat:popover-close', function () { submitNow(); });
    });
})();

// ── People picker: Guests × N ─────────────────────────────────────────────
// A guest is one standard portion on top of the ticked household members. The
// hidden `guests` input is what the form submits; the checkbox and the -/+
// stepper both drive it. Any change dispatches a bubbling `change` so the
// form's data-autosubmit handler saves and the day rescales. The per-slot
// "Guests eat" checkboxes only matter while there is at least one guest, so
// they are shown and hidden with the count.

(function initGuestPicker() {
    const MAX_GUESTS = 50;

    document.querySelectorAll('[data-guest-picker]').forEach(function (picker) {
        const input = picker.querySelector('[data-guest-input]');
        const nEl = picker.querySelector('[data-guest-n]');
        const labelEl = picker.querySelector('[data-guest-label]');
        const toggle = picker.querySelector('[data-guest-toggle]');
        if (!input || !nEl || !labelEl || !toggle) return;

        // The slot picker is a sibling inside the same .people-picker__menu.
        const menu = picker.parentElement;
        const slotBox = menu ? menu.querySelector('[data-guest-slots]') : null;

        function setGuests(n) {
            n = Math.min(MAX_GUESTS, Math.max(0, n | 0));
            const changed = String(input.value) !== String(n);
            input.value = n;
            nEl.textContent = n;
            toggle.checked = n > 0;
            labelEl.textContent = n > 0 ? 'Guest ×' + n : 'Guest';
            if (slotBox) slotBox.hidden = n <= 0;
            if (n <= 0 && slotBox) {
                // Dropping to zero guests clears any slot restriction so it
                // does not resurface next time guests are added.
                slotBox.querySelectorAll('input[type="checkbox"]').forEach(function (c) { c.checked = false; });
            }
            if (changed) input.dispatchEvent(new Event('change', { bubbles: true }));
        }

        function current() { return parseInt(input.value, 10) || 0; }

        toggle.addEventListener('change', function () {
            setGuests(toggle.checked ? Math.max(1, current()) : 0);
        });
        var dec = picker.querySelector('[data-guest-dec]');
        if (dec) dec.addEventListener('click', function () { setGuests(current() - 1); });
        var inc = picker.querySelector('[data-guest-inc]');
        if (inc) inc.addEventListener('click', function () { setGuests(current() + 1); });
    });
})();

// ── Item quick-add ────────────────────────────────────────────────────────
// One dialog for the page, retargeted per row: a catalog can run to hundreds
// of items, and one overlay each would be hundreds of overlays in the DOM for
// a control most of them never open.
//
// The two footer buttons are both submits; whichever was clicked sets the
// destination. Using two buttons rather than a radio pair means the choice and
// the commit are one gesture instead of two.

(function initQuickAdd() {
    const form = document.getElementById('quick-add-form');
    if (!form) return;

    const dest = document.getElementById('quick-add-destination');
    const qty = document.getElementById('quick-add-qty');
    const price = document.getElementById('quick-add-price');
    const nameEl = document.getElementById('quick-add-name');
    const unitEl = document.getElementById('quick-add-unit');

    document.querySelectorAll('[data-quick-add]').forEach(function (btn) {
        btn.addEventListener('click', function () {
            form.action = '/pantry/items/' + btn.dataset.id + '/quick-add';
            // textContent: item names are user-supplied.
            nameEl.textContent = btn.dataset.name;
            unitEl.textContent = 'Measured in ' + (btn.dataset.unit || 'each') + '.';
            qty.value = btn.dataset.qty || '1';
            price.value = '';
            window.goeat.openModal('quick-add');
        });
    });

    form.querySelectorAll('[data-quick-dest]').forEach(function (btn) {
        btn.addEventListener('click', function () {
            dest.value = btn.dataset.quickDest;
        });
    });
})();

/* ── Thumbs-up: "Save to your recipes?" ──────────────────────────────────
 * A like form carries data-save-ask="<title>" when the meal isn't in Recipes
 * and the household's "Save new dishes" setting is "ask" (Preferences). The
 * like itself always goes through; the answer only decides save_recipe. */
(function initSaveAsk() {
    document.addEventListener('submit', function (e) {
        var form = e.target;
        if (!(form instanceof HTMLFormElement) || !form.hasAttribute('data-save-ask')) return;
        if (form.dataset.saveAsked) return; // second pass: the answer is in
        if (!window.goeat || !window.goeat.confirm) return; // no dialog: just like
        e.preventDefault();
        var title = form.getAttribute('data-save-ask');
        window.goeat.confirm('Save "' + title + '" to your recipes so you can cook it again?', {
            title: 'Save to your recipes?',
            confirmLabel: 'Like and save',
            cancelLabel: 'Just like it',
        }).then(function (yes) {
            var input = form.querySelector('input[name="save_recipe"]');
            if (!input) {
                input = document.createElement('input');
                input.type = 'hidden';
                input.name = 'save_recipe';
                form.appendChild(input);
            }
            input.value = yes ? '1' : '0';
            form.dataset.saveAsked = '1';
            form.requestSubmit ? form.requestSubmit() : form.submit();
        });
    }, true);
})();

// ── Sideways-scrolling strips on a phone ──────────────────────────────────
// A sub-tab bar wider than the screen scrolls sideways; bring the active tab
// into view so a page reached from the last tab doesn't open showing only the
// first ones. The finance chart runs oldest to newest, so start it at the
// newest week. Only the strip itself scrolls - never the page.
document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('.subtabs').forEach(function (bar) {
        var active = bar.querySelector('.subtab--active');
        if (!active || bar.scrollWidth <= bar.clientWidth) return;
        var left = active.offsetLeft - bar.offsetLeft;
        if (left + active.offsetWidth > bar.clientWidth) {
            bar.scrollLeft = left - (bar.clientWidth - active.offsetWidth) / 2;
        }
    });
    document.querySelectorAll('.fin-chart').forEach(function (chart) {
        chart.scrollLeft = chart.scrollWidth;
    });
});
