/* Аккаунт в шапке OMR: имя и «Выйти», либо «Войти» для гостя. */
(() => {
  const show = (id, on) => { const e = document.getElementById(id); if (e) e.hidden = !on; };
  fetch('/api/me', { credentials: 'same-origin', cache: 'no-store' })
    .then(r => (r.ok ? r.json() : null))
    .then(me => {
      if (me) {
        const n = document.getElementById('account-name');
        if (n) n.textContent = me.name || 'Аккаунт';
        show('account-name', true); show('account-out', true); show('account-in', false);
      } else {
        show('account-in', true); show('account-name', false); show('account-out', false);
      }
    })
    .catch(() => show('account-in', true));
})();
