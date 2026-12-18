/* Dieza OMR — compact workspace UI */
(() => {
  const $ = id => document.getElementById(id);
  const ACTIVE = ['running', 'queued'];
  let jobs = [], current = null, pages = new Set(), polling = false;
  let review = null, reviewKey = '', resultPage = 1, origIdx = 0, zoom = 'fit', selectedNote = null, saving = false;

  async function api(path, options = {}) {
    const r = await fetch(path, options);
    if (r.status === 401) { location.href = '/'; throw Error('Нужен вход'); }
    if (r.status === 402) { location.href = '/subscribe'; throw Error('Распознавание — по подписке'); }
    if (r.status === 409) throw Error('Версия нот изменилась. Обновите страницу и попробуйте снова.');
    let body;
    try { body = await r.json(); } catch { throw Error('Сервис временно недоступен. Попробуйте ещё раз.'); }
    if (!r.ok) throw Error(typeof body.detail === 'string' ? body.detail : 'Не удалось выполнить запрос');
    return body;
  }
  let toastTimer;
  function toast(msg) { $('toast').textContent = msg; $('toast').hidden = false; clearTimeout(toastTimer); toastTimer = setTimeout(() => $('toast').hidden = true, 5000); }
  const active = j => j && ACTIVE.includes(j.status);

  /* ---------- projects ---------- */
  async function loadEngines() {
    try {
      const r = await api('/api/engines'), sel = $('engine'), keep = localStorage.getItem('omr-engine') || r.default;
      sel.replaceChildren(...r.engines.map(e => { const o = document.createElement('option'); o.value = e.id; o.textContent = e.available ? e.name : e.name + ' (недоступно)'; o.disabled = !e.available; o.title = e.description; return o; }));
      sel.value = r.engines.some(e => e.id === keep && e.available) ? keep : r.default;
      sel.onchange = () => { try { localStorage.setItem('omr-engine', sel.value); } catch (e) {} };
    } catch (e) { /* список моделей недоступен: остаётся основной движок */ }
  }
  async function loadJobs() {
    jobs = await api('/api/jobs');
    renderProjects();
    if (current) { const j = jobs.find(x => x.id === current.id); if (j) setCurrent(j, false); }
  }
  function statusText(j) {
    if (active(j)) return `${j.progress || 0}%`;
    if (j.status === 'confirm') return 'проверка';
    if (j.status === 'error') return 'ошибка';
    if (j.exports?.length) return 'готово';
    return `${j.page_count} стр.`;
  }
  function fileTag(j) {
    if (active(j)) return ['run', `${j.progress || 0}%`];
    if (j.exports?.length) return savedCurrent(j) ? ['saved', 'сохранено'] : ['draft', 'черновик'];
    if (j.saved) return ['saved', 'сохранено'];
    return null;
  }
  function card(j, saved) {
    const c = document.createElement('div'); c.className = 'card';
    const th = document.createElement('div'); th.className = 'thumb';
    th.style.backgroundImage = `url(/api/jobs/${j.id}/preview/1?thumbnail=true)`;
    th.onclick = () => openJob(j);
    const body = document.createElement('div'); body.className = 'body';
    const name = document.createElement('div'); name.className = 'name'; name.textContent = j.name; name.title = j.name;
    const meta = document.createElement('div'); meta.className = 'meta';
    const when = new Date(((saved ? j.saved?.at : j.created_at) || 0) * 1000);
    meta.textContent = `${j.page_count} стр. · ${when.toLocaleDateString('ru-RU')}`;
    const tag = fileTag(j); if (tag && !saved) { const t = document.createElement('span'); t.className = 'tag-s ' + tag[0]; t.textContent = tag[1]; meta.append(t); }
    const acts = document.createElement('div'); acts.className = 'acts';
    const open = document.createElement('button'); open.className = 'go'; open.textContent = 'Открыть'; open.onclick = () => openJob(j);
    acts.append(open);
    if (saved) {
      for (const [fmt, label] of [['musicxml', 'MusicXML'], ['mxl', 'MXL']]) { const a = document.createElement('a'); a.href = `/api/jobs/${j.id}/saved/download/${fmt}`; a.textContent = label; acts.append(a); }
      const rm = document.createElement('button'); rm.className = 'rm'; rm.textContent = 'Удалить'; rm.title = 'Удалить сохранённый результат';
      rm.onclick = async () => { if (!confirm('Удалить сохранённый результат? Файл останется.')) return; try { const nj = await api(`/api/jobs/${j.id}/saved`, { method: 'DELETE' }); jobs = jobs.map(x => x.id === nj.id ? nj : x); if (current?.id === nj.id) { current = nj; reviewKey = ''; } renderProjects(); } catch (e) { toast(e.message); } };
      acts.append(rm);
    } else if (active(j)) {
      const st = document.createElement('button'); st.className = 'rm';
      st.textContent = j.stage === 'Останавливаем…' ? 'Останавливаем…' : 'Остановить'; st.disabled = j.stage === 'Останавливаем…';
      st.onclick = () => stopJob(j); acts.append(st);
    } else {
      const rm = document.createElement('button'); rm.className = 'rm'; rm.textContent = 'Удалить'; rm.onclick = () => deleteFile(j); acts.append(rm);
    }
    body.append(name, meta, acts); c.append(th, body); return c;
  }
  function renderProjects() {
    const fg = $('files-grid'), sg = $('saved-grid'); fg.replaceChildren(); sg.replaceChildren();
    const savedJobs = jobs.filter(j => j.saved);
    if (!jobs.length) fg.innerHTML = '<div class="empty-note">Пока ничего не загружено. Нажмите «＋ Новые ноты».</div>';
    if (!savedJobs.length) sg.innerHTML = '<div class="empty-note">Сохранённых результатов пока нет. Распознайте ноты и нажмите «Сохранить».</div>';
    for (const j of jobs) fg.append(card(j, false));
    for (const j of savedJobs) sg.append(card(j, true));
    $('files-count').textContent = jobs.length || ''; $('saved-count').textContent = savedJobs.length || '';
  }
  function openJob(j) { setCurrent(j, true); if (location.hash !== '#/') location.hash = '#/'; else route(); }
  function route() {
    const r = location.hash.startsWith('#/files') ? 'files' : location.hash.startsWith('#/saved') ? 'saved' : 'work';
    document.querySelectorAll('.nav a').forEach(a => a.classList.toggle('on', a.dataset.route === r));
    $('page-files').hidden = r !== 'files'; $('page-saved').hidden = r !== 'saved';
    const work = r === 'work';
    $('work').hidden = !(work && current); $('empty').hidden = !(work && !current); $('settings').hidden = !(work && current);
    $('progress').hidden = !(work && active(current));
  }
  async function deleteFile(j) {
    if (!confirm(`Удалить «${j.name}» вместе с результатами?`)) return;
    try {
      await api(`/api/jobs/${j.id}`, { method: 'DELETE' });
      jobs = jobs.filter(x => x.id !== j.id);
      if (current?.id === j.id) { current = null; if (jobs.length) setCurrent(jobs[0], true); else showEmpty(); }
      renderProjects();
    } catch (e) { toast(e.message); }
  }
  function showEmpty() {
    current = null; review = null; reviewKey = '';
    $('project-name').textContent = ''; route();
  }
  function savedCurrent(j) {
    if (!j.saved || !j.exports?.length || j.saved.finished_at !== j.finished_at) return false;
    const ed = latestEdit(j); return !ed || (ed.created_at || 0) <= j.saved.at;
  }
  async function resultAction(path, method, confirmText) {
    if (confirmText && !confirm(confirmText)) return;
    closeMenus();
    try { const j = await api(`/api/jobs/${current.id}${path}`, { method }); jobs = jobs.map(x => x.id === j.id ? j : x); reviewKey = ''; review = null; $('result-paper').replaceChildren(); setCurrent(j, false); }
    catch (e) { toast(e.message); }
  }

  /* ---------- current project ---------- */
  function setCurrent(j, fresh) {
    const changed = !current || current.id !== j.id;
    current = j;
    if (changed || fresh) {
      pages = new Set(j.status === 'ready' || !j.pages?.length ? Array.from({ length: j.page_count }, (_, i) => i + 1) : j.pages);
      $('layout').value = j.layout || 'original';
      $('language').value = [...$('language').options].some(o => o.value === j.language) ? j.language : 'auto';
      review = null; reviewKey = ''; resultPage = 1; origIdx = 0; $('result-paper').replaceChildren(); closeNote();
      window.DiezaScore?.close(); $('player').hidden = true; $('save-edits').hidden = true;
      renderPagesMenu();
    }
    route();
    $('project-name').textContent = j.name;
    renderProjects(); renderState();
    if ((j.exports?.length || j.saved) && !active(j)) loadReview(); else { review = null; reviewKey = ''; $('result-paper').replaceChildren(); }
    showOriginal();
    ensurePolling();
  }
  function renderState() {
    const j = current; if (!j) return;
    fillPassport(j);
    const run = active(j);
    $('start').disabled = run || !pages.size;
    $('stop').hidden = !run; $('stop').disabled = j.stage === 'Останавливаем…';
    $('start').textContent = run ? 'Идёт…' : j.exports?.length || ['error', 'interrupted'].includes(j.status) ? 'Распознать заново' : 'Распознать';
    for (const id of ['layout', 'language', 'pages-btn']) $(id).disabled = run;
    $('progress').hidden = !run || !!location.hash.match(/^#\/(files|saved)/); $('progress-fill').style.width = `${Math.max(3, j.progress || 0)}%`;
    const ph = $('placeholder'); ph.replaceChildren(); ph.classList.remove('scroll');
    if (run) {
      const sp = document.createElement('div'); sp.className = 'spinner';
      const big = document.createElement('div'); big.className = 'big'; big.textContent = `${j.progress || 0}%`;
      const t = document.createElement('div'); t.textContent = j.stage || 'Распознаём ноты';
      const halt = document.createElement('button'); halt.className = 'secondary stop-run';
      halt.textContent = j.stage === 'Останавливаем…' ? 'Останавливаем…' : 'Остановить распознавание';
      halt.disabled = j.stage === 'Останавливаем…'; halt.onclick = stop;
      const box = document.createElement('div'); box.append(sp, big, t, halt); ph.append(box);
      $('status').textContent = j.stage || '';
    } else if (j.status === 'confirm' && j.passport) {
      ph.classList.add('scroll'); ph.append(passportForm(j)); $('status').textContent = 'Проверьте данные';
    } else if (['error', 'interrupted', 'canceled'].includes(j.status) && !j.exports?.length) {
      const box = document.createElement('div'); box.innerHTML = j.stage === 'Остановлено' ? '<div class="big">Остановлено</div>' : (j.status === 'canceled' ? '<div class="big">Запуск заменён</div>' : '<div class="big">Не получилось</div>');
      const t = document.createElement('div'); t.textContent = j.status === 'canceled' ? 'Запущено новое распознавание этого файла.' : j.status === 'interrupted' ? (j.stage === 'Остановлено' ? 'Распознавание остановлено. Нажмите «Распознать заново», когда будете готовы.' : 'Обработка была прервана. Нажмите «Распознать заново».') : (j.error || 'Попробуйте ещё раз или выберите другие страницы.'); box.append(t); ph.append(box);
      $('status').textContent = '';
    } else if (!j.exports?.length && !j.saved) {
      const box = document.createElement('div');
      box.innerHTML = '<div class="big">Готово к распознаванию</div><div>Проверьте настройки сверху и нажмите «Распознать»</div>';
      ph.append(box); $('status').textContent = `${j.page_count} стр.`;
    } else if (!review) {
      $('status').textContent = '';
      const box = document.createElement('div'); box.innerHTML = '<div class="spinner"></div><div>Строим партитуру…</div>'; ph.append(box);
    }
    if (!run && (j.exports?.length || j.saved) && review) $('status').textContent = '';
    const draft = !run && j.exports?.length, saved = !!j.saved, cur = savedCurrent(j);
    const badge = $('result-badge');
    badge.hidden = run || (!draft && !saved);
    badge.className = 'badge' + (cur || (!draft && saved) ? ' saved' : '');
    badge.textContent = draft ? (cur ? 'Сохранено' : 'Черновик — не сохранён') : 'Сохранённый результат';
    $('save-result').hidden = !draft || cur;
    $('discard-result').disabled = !draft; $('delete-saved').disabled = !saved; $('delete-file').disabled = run;
    renderDownloads();
  }

  /* ---------- passport: what the engine understood from the opening page, confirmed by the user ---------- */
  const KEYS = [[-7, 'C♭', 'a♭'], [-6, 'G♭', 'e♭'], [-5, 'D♭', 'b♭'], [-4, 'A♭', 'f'], [-3, 'E♭', 'c'], [-2, 'B♭', 'g'],
    [-1, 'F', 'd'], [0, 'C', 'a'], [1, 'G', 'e'], [2, 'D', 'b'], [3, 'A', 'f♯'], [4, 'E', 'c♯'], [5, 'B', 'g♯'], [6, 'F♯', 'd♯'], [7, 'C♯', 'a♯']];
  function el(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; }
  function field(label, input) { const l = el('label', 'pp-field'); l.append(el('span', null, label), input); return l; }
  function inp(value, ph) { const i = el('input'); i.type = 'text'; i.value = value || ''; if (ph) i.placeholder = ph; return i; }
  function passportForm(j) {
    const p = j.passport, box = el('div', 'passport');
    const head = el('div', 'pp-head');
    head.append(el('div', 'pp-title', 'Проверьте, что движок понял по первой странице'),
      el('div', 'pp-note', 'Зелёным отмечено найденное на странице, жёлтым — что найти не удалось (заполните, если знаете, или оставьте пустым). Затем нажмите «Распознать всё произведение». Смены тональности, размера и состава внутри пьесы движок найдёт сам.'));
    const go = el('button', 'primary', 'Распознать всё произведение');
    head.append(go); box.append(head);
    const grid = el('div', 'pp-grid');
    const mark = (lab, input, found) => {
      const f = field(lab, input); f.classList.add(found ? 'pp-found' : 'pp-missing');
      const tag = el('em', 'pp-tag', found ? 'найдено' : 'не найдено'); f.firstChild.append(' ', tag);
      input.addEventListener('input', () => { f.classList.remove('pp-missing'); f.classList.add('pp-found'); tag.textContent = 'указано'; });
      return f;
    };
    const title = inp(p.title, ''), composer = inp(p.composer, ''), lyricist = inp(p.lyricist, ''), kind = inp(p.kind_ru, '');
    const meter = inp(p.meter, '');
    const key = el('select');
    for (const [f, maj, min] of KEYS) for (const [m, name] of [['major', `${maj} мажор`], ['minor', `${min} минор`]]) {
      const o = el('option', null, `${name} (${f > 0 ? f + '♯' : f < 0 ? -f + '♭' : 'без знаков'})`); o.value = `${f}|${m}`; key.append(o);
    }
    key.value = `${p.fifths ?? 0}|${p.mode || 'major'}`;
    const tempo = inp(p.tempo, ''), bpm = el('input'); bpm.type = 'number'; bpm.min = 10; bpm.max = 400; bpm.value = p.bpm || '';
    const lang = $('language').cloneNode(true); lang.id = ''; lang.value = [...lang.options].some(o => o.value === p.language) ? p.language : 'auto';
    grid.append(mark('Название', title, !!p.title), mark('Композитор', composer, !!p.composer), mark('Автор текста', lyricist, !!p.lyricist),
      mark('Вид нот', kind, !!p.kind_ru), mark('Размер', meter, !!p.meter), mark('Тональность', key, p.fifths != null),
      mark('Темп (слово)', tempo, !!p.tempo), mark('Темп, ударов в минуту', bpm, !!p.bpm), mark('Язык текста', lang, !!p.language));
    box.append(grid);
    const partsBox = el('div', 'pp-parts'); partsBox.append(el('div', 'pp-sub', `Партии сверху вниз (найдено: ${(p.parts || []).length})`));
    const list = el('div', 'pp-list');
    const addPart = v => { const row = el('div', 'pp-part'); const i = inp(v, 'Название партии'); const x = el('button', 'pl-btn small', '×'); x.type = 'button'; x.title = 'Убрать'; x.onclick = () => row.remove(); row.append(i, x); list.append(row); };
    (p.parts || []).forEach(addPart);
    const add = el('button', 'secondary', '+ Партия'); add.type = 'button'; add.onclick = () => addPart('');
    partsBox.append(list, add); box.append(partsBox);
    const go2 = el('button', 'primary', 'Распознать всё произведение'); box.append(go2);
    const submit = async () => {
      const [f, m] = key.value.split('|');
      const body = { title: title.value.trim() || null, composer: composer.value.trim() || null, lyricist: lyricist.value.trim() || null,
        kind_ru: kind.value.trim() || null, parts: [...list.querySelectorAll('input')].map(i => i.value.trim()).filter(Boolean),
        meter: meter.value.trim() || null, fifths: +f, mode: m, tempo: tempo.value.trim() || null,
        bpm: bpm.value ? Math.round(+bpm.value) : null, language: lang.value === 'auto' ? null : lang.value };
      go.disabled = go2.disabled = true;
      try { const nj = await api(`/api/jobs/${j.id}/confirm`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
        jobs = jobs.map(x => x.id === nj.id ? nj : x); setCurrent(nj, false); }
      catch (e) { toast(e.message); go.disabled = go2.disabled = false; }
    };
    go.onclick = submit; go2.onclick = submit;
    return box;
  }

  /* ---------- pages selection ---------- */
  function renderPagesMenu() {
    const grid = $('pages-grid'); grid.replaceChildren();
    if (!current) return;
    for (let n = 1; n <= current.page_count; n++) {
      const b = document.createElement('button'); b.className = 'page-thumb' + (pages.has(n) ? ' on' : '');
      const img = document.createElement('img'); img.loading = 'lazy'; img.alt = ''; img.src = `/api/jobs/${current.id}/preview/${n}?thumbnail=true`;
      const s = document.createElement('span'); s.textContent = n;
      b.append(img, s);
      b.onclick = () => { pages.has(n) ? pages.delete(n) : pages.add(n); renderPagesMenu(); renderState(); };
      grid.append(b);
    }
    $('pages-btn').textContent = pages.size === current.page_count ? `Все (${current.page_count})` : pages.size ? [...pages].sort((a, b) => a - b).join(', ') : 'Нет';
  }

  /* ---------- upload / start ---------- */
  async function upload(files) {
    if (!files.length) return;
    const fd = new FormData(); for (const f of files) fd.append('files', f);
    $('drop').classList.add('drag');
    try {
      const j = await api('/api/jobs', { method: 'POST', body: fd });
      jobs = [j, ...jobs.filter(x => x.id !== j.id)]; openJob(j);
    } catch (e) { toast(e.message); }
    finally { $('drop').classList.remove('drag'); $('file').value = ''; }
  }
  async function start() {
    if (!current || !pages.size) return;
    try {
      const j = await api(`/api/jobs/${current.id}/start`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          pages: [...pages].sort((a, b) => a - b),
          language: $('language').value,
          engine: $('engine').value,
          layout: $('layout').value,
          time: $('time').value,
          key: $('key').value === '' ? null : Number($('key').value),
        }) });
      review = null; reviewKey = ''; $('result-paper').replaceChildren(); closeNote();
      jobs = jobs.map(x => x.id === j.id ? j : x); setCurrent(j, false);
    } catch (e) { toast(e.message); }
  }
  async function stopJob(job) {
    if (!job || !active(job)) return;
    if (!confirm(`Остановить распознавание «${job.name}»? Его можно будет запустить заново.`)) return;
    try {
      const j = await api(`/api/jobs/${job.id}/cancel`, { method: 'POST' });
      jobs = jobs.map(x => x.id === j.id ? j : x);
      if (current?.id === j.id) setCurrent(j, false); else renderProjects();
    } catch (e) { toast(e.message); }
  }
  const stop = () => stopJob(current);
  function ensurePolling() {
    if (polling || !jobs.some(active)) return;
    polling = true;
    const tick = async () => {
      try {
        const activeJobs = jobs.filter(active);
        let updated = null;
        if (activeJobs.length > 0 && activeJobs.length <= 5) {
          try { updated = await Promise.all(activeJobs.map(j => api(`/api/jobs/${j.id}`))); }
          catch (e) { updated = null; } // задача удалена или сбой: сверяемся полным списком
        }
        if (updated) {
          const byId = new Map(updated.map(j => [j.id, j]));
          jobs = jobs.map(x => byId.get(x.id) || x);
          if (current && byId.has(current.id)) setCurrent(byId.get(current.id), false);
          else if (current) setCurrent(jobs.find(x => x.id === current.id) || current, false);
          renderProjects();
        } else {
          jobs = await api('/api/jobs'); renderProjects();
        }
      } catch (e) { /* transient */ }
      if (jobs.some(active)) setTimeout(tick, 1200); else { polling = false; if (current) { current = jobs.find(x => x.id === current.id) || current; renderState(); if (current.exports?.length || current.saved) loadReview(); } }
    };
    setTimeout(tick, 800);
  }

  /* ---------- downloads ---------- */
  function latestEdit(j) { return (j.edits || []).filter(e => e.origin_finished_at === j.finished_at).at(-1); }
  function renderDownloads() {
    const j = current, menu = $('download-menu'); menu.replaceChildren();
    const files = (j?.exports || []).map((e, i) => ({ ...e, i })).filter(e => e.kind === 'score' || (!e.kind && /\.(musicxml|mxl)$/.test(e.name)));
    const add = (href, label, note) => { const a = document.createElement('a'); a.className = 'menu-item'; a.href = href; a.textContent = label; if (note) { const s = document.createElement('small'); s.textContent = note; a.append(s); } menu.append(a); };
    const ed = j && latestEdit(j);
    if (ed) { add(`/api/jobs/${j.id}/edits/${ed.id}/download/musicxml`, 'MusicXML', `с исправлениями (${ed.number})`); add(`/api/jobs/${j.id}/edits/${ed.id}/download/mxl`, 'MXL', `с исправлениями (${ed.number})`); }
    if (j?.saved) { add(`/api/jobs/${j.id}/saved/download/musicxml`, 'MusicXML', 'сохранённый'); add(`/api/jobs/${j.id}/saved/download/mxl`, 'MXL', 'сохранённый'); }
    if (!j?.saved || !savedCurrent(j)) {
      for (const e of files) add(e.id ? `/api/jobs/${j.id}/files/${e.id}` : `/api/jobs/${j.id}/download/${e.i}`, e.name.endsWith('.mxl') ? 'MXL (сжатый)' : 'MusicXML', ed ? 'без исправлений' : 'для Sibelius, MuseScore, Finale');
    }
    if (j?.unmetered) {
      const sep = document.createElement('div'); sep.className = 'menu-sep'; menu.append(sep);
      add(`/api/jobs/${j.id}/nometer/musicxml`, 'Без размеров — MusicXML', 'все размеры и обычные тактовые черты скрыты');
      add(`/api/jobs/${j.id}/nometer/mxl`, 'Без размеров — MXL', 'для песнопений без размера');
    }
    $('download-btn').disabled = !menu.childElementCount || active(j);
  }

  /* ---------- review (recognised score) ---------- */
  function safeSvg(text) {
    const doc = new DOMParser().parseFromString(text, 'image/svg+xml');
    if (doc.querySelector('parsererror') || doc.documentElement.localName !== 'svg') throw Error('Не удалось прочитать изображение нот.');
    const allowed = new Set(['svg', 'g', 'defs', 'path', 'use', 'rect', 'ellipse', 'circle', 'line', 'polyline', 'polygon', 'text', 'tspan', 'desc', 'title']);
    const attrs = new Set(['id', 'class', 'viewBox', 'version', 'overflow', 'width', 'height', 'x', 'y', 'x1', 'x2', 'y1', 'y2', 'dx', 'dy', 'd', 'points', 'transform', 'fill', 'fill-opacity', 'fill-rule', 'stroke', 'stroke-width', 'stroke-opacity', 'stroke-linecap', 'stroke-linejoin', 'stroke-dasharray', 'opacity', 'rx', 'ry', 'cx', 'cy', 'r', 'font-family', 'font-size', 'font-weight', 'font-style', 'text-anchor', 'dominant-baseline', 'letter-spacing', 'xml:space', 'preserveAspectRatio', 'href', 'xlink:href']);
    for (const node of [doc.documentElement, ...doc.documentElement.querySelectorAll('*')]) {
      if (!allowed.has(node.localName) || node.namespaceURI !== 'http://www.w3.org/2000/svg') { node.remove(); continue; }
      for (const a of [...node.attributes]) if (!attrs.has(a.name) || /url\s*\(/i.test(a.value) || (a.localName === 'href' && !/^#[A-Za-z0-9_.:-]+$/.test(a.value))) node.removeAttributeNode(a);
    }
    return document.importNode(doc.documentElement, true);
  }
  function reviewSource(j) {
    const ed = latestEdit(j);
    if (ed) return { key: 'edit:' + ed.id, url: `/api/jobs/${j.id}/edits/${ed.id}/review` };
    if (!j.exports?.length && j.saved) return { key: 'saved', url: `/api/jobs/${j.id}/saved/review` };
    const list = j.exports.map((e, i) => ({ ...e, i })).filter(e => e.name.endsWith('.musicxml'));
    list.sort((a, b) => Number(b.kind === 'score') - Number(a.kind === 'score'));
    if (list.length) return { key: 'export:' + list[0].i, url: `/api/jobs/${j.id}/review/${list[0].i}` };
    return j.saved ? { key: 'saved', url: `/api/jobs/${j.id}/saved/review` } : null;
  }
  async function loadReview() {
    const j = current, src = reviewSource(j); if (!src) return;
    const ident = j.id + src.key + j.finished_at + (j.saved?.at || '');
    if (ident === reviewKey) return;
    reviewKey = ident; review = null; closeNote(); renderState();
    if (window.DiezaScore) {
      try {
        const out = await DiezaScore.open({
          job: j, source: src.key, paper: $('result-paper'), toast,
          pitchOnly: true,
          onPitchEdit: (note, el) => { if (reviewKey === ident && review?.client) openNote(note, el); },
          onPages: (p, n) => { resultPage = p; if (review) review.page_count = n; updateNav(); },
          onDirty: d => { $('save-edits').hidden = !d || src.key === 'saved'; },
        });
        if (reviewKey !== ident) return;
        review = { client: true, page_count: out.pages, source: src.key, sha256: out.sha256 };
        resultPage = 1; $('player').hidden = false; renderState(); updateNav();
        return;
      } catch (e) { console.warn('browser renderer failed, using server view', e); }
    }
    try {
      if (reviewKey !== ident) return;
      review = { page_count: 1, source: src.key }; resultPage = 1;
      renderState(); await showResult();
    } catch (e) { reviewKey = ''; toast(e.message); }
  }
  async function showResult() {
    if (!review || !current) return;
    if (review.client) { DiezaScore.page(resultPage); updateNav(); return; }
    const r = await fetch(`/api/jobs/${current.id}/review/${encodeURIComponent(review.source)}/${resultPage}.svg`);
    if (!r.ok) { toast('Не удалось загрузить ноты'); return; }
    const svg = safeSvg(await r.text());
    $('result-paper').replaceChildren(svg); attachNotes(svg);
    updateNav();
  }
  function attachNotes(svg) {
    for (const note of review.notes || []) {
      if (note.render_page !== resultPage || !note.svg_id) continue;
      const t = svg.querySelector(`[id="${CSS.escape(note.svg_id)}"]`); if (!t) continue;
      t.classList.add('selectable-note');
      t.addEventListener('click', () => openNote(note, t));
    }
  }
  function openNote(note, el) {
    if (saving || active(current) || review?.source === 'saved' || !review?.sha256) return;
    selectedNote = note;
    $('result-paper').querySelectorAll('.selected-note').forEach(n => n.classList.remove('selected-note')); el.classList.add('selected-note');
    $('note-title').textContent = `${note.part_name || ''} · такт ${note.measure} · голос ${note.voice}`;
    $('pitch-step').value = note.pitch?.step || 'C'; $('pitch-alter').value = String(note.pitch?.alter || 0); $('pitch-octave').value = String(note.pitch?.octave ?? 4);
    $('note-save').disabled = !note.editable; $('note-pop').hidden = false;
  }
  function closeNote() { selectedNote = null; $('note-pop').hidden = true; $('result-paper').querySelectorAll('.selected-note').forEach(n => n.classList.remove('selected-note')); }
  async function saveNote() {
    if (!selectedNote || !review || saving) return;
    const pitch = { step: $('pitch-step').value, alter: Number($('pitch-alter').value), octave: Number($('pitch-octave').value) };
    const old = selectedNote.pitch;
    if (old && pitch.step === old.step && pitch.alter === old.alter && pitch.octave === old.octave) { closeNote(); return; }
    const job = current, key = reviewKey;
    saving = true; $('note-save').disabled = true;
    try {
      const res = await api(`/api/jobs/${job.id}/edits`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ source: review.source, sha256: review.sha256, note_id: selectedNote.id, pitch }) });
      jobs = jobs.map(x => x.id === res.job.id ? res.job : x);
      if (current?.id === job.id && reviewKey === key) { closeNote(); reviewKey = ''; setCurrent(res.job, false); }
      toast('Исправлено');
    } catch (e) { toast(e.message); }
    finally { saving = false; $('note-save').disabled = false; }
  }

  function fillPassport(j) {
    const set = (id, v) => { const el = $(id); if (el && document.activeElement !== el) el.value = v || ''; };
    set('passport-composer', j.composer); set('passport-lyricist', j.lyricist); set('passport-tempo', j.tempo);
    // Размер и тональность: после распознавания показываем найденное (можно исправить и распознать заново)
    const p = j.passport || {};
    if (p.meter && $('time').value === '') { const o = [...$('time').options].find(o => o.value === p.meter); if (o) o.selected = true; }
    if (p.fifths != null && $('key').value === '') {
      const og = [...$('key').querySelectorAll('optgroup')].find(g => g.label === (p.mode === 'minor' ? 'Минор' : 'Мажор'));
      const o = og && [...og.querySelectorAll('option')].find(o => o.value === String(p.fifths)); if (o) o.selected = true;
    }
  }
  async function savePassport() {
    if (!current) return;
    try { await api(`/api/jobs/${current.id}/passport`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ composer: $('passport-composer').value, lyricist: $('passport-lyricist').value, tempo: $('passport-tempo').value }) });
      current.composer = $('passport-composer').value; current.lyricist = $('passport-lyricist').value; current.tempo = $('passport-tempo').value;
    } catch (e) { toast(e.message); }
  }

  async function saveEdits() {
    if (!window.DiezaScore?.dirty || saving) return;
    saving = true; $('save-edits').disabled = true;
    try {
      const res = await DiezaScore.save();
      jobs = jobs.map(x => x.id === res.job.id ? res.job : x); reviewKey = ''; current = res.job;
      toast(`Правки сохранены (версия ${res.edit.number})`); renderState(); renderDownloads(); loadReview();
    } catch (e) { toast(e.message); }
    finally { saving = false; $('save-edits').disabled = false; }
  }

  /* ---------- original ---------- */
  function showOriginal() {
    const on = $('show-original').checked && current;
    $('pane-original').hidden = !on;
    $('stage').classList.toggle('show-orig', !!on);
    if (!on) return;
    const list = current.pages?.length ? current.pages : Array.from({ length: current.page_count }, (_, i) => i + 1);
    origIdx = Math.min(origIdx, list.length - 1);
    const src = `/api/jobs/${current.id}/preview/${list[origIdx]}`;
    if ($('original-img').getAttribute('src') !== src) $('original-img').src = src;
    updateNav();
  }
  function updateNav() {
    const total = review ? review.page_count : (current?.pages?.length || current?.page_count || 1);
    const cur = review ? resultPage : origIdx + 1;
    $('page-label').textContent = `${cur} / ${total}`;
    $('page-prev').disabled = cur <= 1; $('page-next').disabled = cur >= total;
  }
  function turn(d) {
    if (review) { resultPage = Math.min(Math.max(1, resultPage + d), review.page_count); origIdx = resultPage - 1; closeNote(); showResult(); }
    else origIdx = Math.max(0, origIdx + d);
    showOriginal(); updateNav();
  }

  /* ---------- zoom / fullscreen ---------- */
  function applyZoom() {
    $('stage').dataset.zoom = zoom === 'fit' ? 'fit' : 'width';
    $('stage').style.setProperty('--paper-width', zoom === 'fit' ? '100%' : zoom + '%');
    $('zoom-level').textContent = zoom === 'fit' ? 'Целиком' : zoom + '%';
    try { localStorage.setItem('omr-zoom', String(zoom)); } catch (e) { }
  }
  function step(dir) { const z = zoom === 'fit' ? 100 : zoom; zoom = Math.round(Math.min(400, Math.max(50, z * (dir > 0 ? 1.25 : 0.8))) / 5) * 5; applyZoom(); }

  /* ---------- menus ---------- */
  function closeMenus(except) { for (const id of ['pages-menu', 'download-menu', 'more-menu', 'pl-mixer-pop']) if (id !== except) $(id).hidden = true; }
  function toggle(id) { const m = $(id); const open = m.hidden; closeMenus(id); m.hidden = !open; }

  document.addEventListener('DOMContentLoaded', () => {
    $('keys-help').textContent = 'Клик — выбрать ноту; двойной клик или Enter — изменить высоту; ← / → — соседняя нота; пробел — играть; Esc — закрыть.';
    $('pitch-octave').replaceChildren(...Array.from({ length: 10 }, (_, i) => new Option(String(i))));
    try { const z = localStorage.getItem('omr-zoom'); if (z) zoom = z === 'fit' ? 'fit' : (Number(z) || 'fit'); } catch (e) { }
    applyZoom();
    $('file').onchange = e => upload([...e.target.files]);
    const drop = $('drop');
    drop.addEventListener('dragover', e => { e.preventDefault(); drop.classList.add('drag'); });
    drop.addEventListener('dragleave', () => drop.classList.remove('drag'));
    drop.addEventListener('drop', e => { e.preventDefault(); drop.classList.remove('drag'); upload([...e.dataTransfer.files]); });
    document.addEventListener('dragover', e => e.preventDefault());
    document.addEventListener('drop', e => { e.preventDefault(); if (e.dataTransfer?.files?.length) upload([...e.dataTransfer.files]); });
    $('pages-btn').onclick = e => { e.stopPropagation(); toggle('pages-menu'); };
    $('download-btn').onclick = e => { e.stopPropagation(); toggle('download-menu'); };
    window.addEventListener('hashchange', route);
    for (const id of ['pages-menu', 'download-menu', 'more-menu']) $(id).addEventListener('click', e => e.stopPropagation());
    $('more-btn').onclick = e => { e.stopPropagation(); toggle('more-menu'); };
    $('save-result').onclick = () => resultAction('/save', 'POST');
    $('discard-result').onclick = () => resultAction('/result', 'DELETE', 'Удалить результат распознавания? Файл останется.');
    $('delete-saved').onclick = () => resultAction('/saved', 'DELETE', 'Удалить сохранённый результат?');
    $('delete-file').onclick = () => { closeMenus(); deleteFile(current); };
    document.addEventListener('click', () => closeMenus());
    $('new-project').onclick = () => { closeMenus(); $('file').click(); };
    document.addEventListener('dragenter', () => { if (location.hash.match(/^#\/(files|saved)/)) location.hash = '#/'; });
    $('pages-all').onclick = () => { pages = new Set(Array.from({ length: current.page_count }, (_, i) => i + 1)); renderPagesMenu(); renderState(); };
    $('pages-none').onclick = () => { pages = new Set(); renderPagesMenu(); renderState(); };
    loadEngines();
    $('start').onclick = start;
    $('stop').onclick = stop;
    $('page-prev').onclick = () => turn(-1); $('page-next').onclick = () => turn(1);
    $('zoom-in').onclick = () => step(1); $('zoom-out').onclick = () => step(-1);
    $('zoom-fit').onclick = () => { zoom = 'fit'; applyZoom(); }; $('zoom-width').onclick = () => { zoom = 100; applyZoom(); };
    for (const id of ['original-scroll', 'result-scroll']) $(id).addEventListener('wheel', e => { if (e.ctrlKey || e.metaKey) { e.preventDefault(); step(e.deltaY < 0 ? 1 : -1); } }, { passive: false });
    for (const id of ['passport-composer', 'passport-lyricist', 'passport-tempo']) $(id).addEventListener('change', savePassport);
    $('show-original').onchange = () => { try { localStorage.setItem('omr-original', $('show-original').checked ? '1' : ''); } catch (e) { } showOriginal(); };
    try { $('show-original').checked = localStorage.getItem('omr-original') === '1'; } catch (e) { }
    $('fullscreen').onclick = () => { const w = $('work'); document.fullscreenElement ? document.exitFullscreen() : (w.requestFullscreen || w.webkitRequestFullscreen)?.call(w); };
    $('note-save').onclick = saveNote; $('note-close').onclick = closeNote;
    document.addEventListener('keydown', e => {
      if (e.key === 'Escape') { closeMenus(); closeNote(); $('keys-help').hidden = true; }
      if ($('work').hidden || e.target.closest('select,input,textarea')) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') { e.preventDefault(); if (!$('save-edits').hidden) saveEdits(); return; }
      if (window.DiezaScore?.active && review?.client) {
        const selected = DiezaScore.selected;
        DiezaScore.keydown(e).catch(err => toast(err.message));
        if (selected || e.key === ' ' || (e.metaKey || e.ctrlKey)) return;
      }
      if (e.key === 'ArrowRight') turn(1); if (e.key === 'ArrowLeft') turn(-1);
    });
    window.addEventListener('beforeunload', e => { if (window.DiezaScore?.dirty) { e.preventDefault(); e.returnValue = ''; } });
    $('save-edits').onclick = saveEdits;
    const P = () => DiezaScore.player;
    $('pl-play').onclick = () => P().toggle(DiezaScore.selected);
    $('pl-start').onclick = () => P().stop(true);
    $('pl-pos').oninput = e => P().seek(Number(e.target.value));
    $('pl-slower').onclick = () => P().setRate(Math.round((P().rate - 0.1) * 10) / 10);
    $('pl-faster').onclick = () => P().setRate(Math.round((P().rate + 0.1) * 10) / 10);
    $('pl-sound').value = (() => { try { return localStorage.getItem('dz-sound') || 'choir_aahs'; } catch (e) { return 'choir_aahs'; } })();
    $('pl-sound').onchange = e => P().setSound(e.target.value).catch(err => toast(err.message));
    $('pl-metro').onchange = e => P().setMetro(e.target.checked);
    $('pl-mixer').onclick = e => { e.stopPropagation(); $('pl-mixer-pop').hidden = !$('pl-mixer-pop').hidden; };
    $('pl-mixer-pop').addEventListener('click', e => e.stopPropagation());
    $('pl-help').onclick = e => { e.stopPropagation(); $('keys-help').hidden = !$('keys-help').hidden; };
    route();
    loadJobs().then(() => { if (jobs.length && !current) setCurrent(jobs[0], true); route(); ensurePolling(); }).catch(e => toast(e.message));
  });
})();

/* Высота шапки меняется (поля переносятся на вторую строку): держим --bar равной реальной,
   чтобы рабочая область с плеером всегда помещалась в окно. */
(function () {
  const bar = document.querySelector('.bar'); if (!bar) return;
  const sync = () => document.documentElement.style.setProperty('--bar', bar.getBoundingClientRect().height + 'px');
  sync(); window.addEventListener('resize', sync);
  if (window.ResizeObserver) new ResizeObserver(sync).observe(bar);
})();
