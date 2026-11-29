/* Dieza OMR — score in the browser: Verovio rendering, Sibelius-style editing, MuseScore-style playback */
(() => {
  const NS = { svg: 'http://www.w3.org/2000/svg' };
  const STEPS = ['C', 'D', 'E', 'F', 'G', 'A', 'B'];
  const SEMI = { C: 0, D: 2, E: 4, F: 5, G: 7, A: 9, B: 11 };
  const SHARPS = ['F', 'C', 'G', 'D', 'A', 'E', 'B'];
  const TYPES = [[1 / 16, '64th'], [1 / 8, '32nd'], [1 / 4, '16th'], [1 / 2, 'eighth'], [1, 'quarter'], [2, 'half'], [4, 'whole'], [8, 'breve']];
  const KEYPAD = { '1': 1 / 16, '2': 1 / 8, '3': 1 / 4, '4': 1 / 2, '5': 1, '6': 2, '7': 4, '8': 8 };   // Sibelius keypad
  const VOICE_NAMES = ['Сопрано', 'Альт', 'Тенор', 'Бас'];

  let tk = null, loading = null;
  const S = {
    job: null, source: null, sha: null, doc: null, page: 1, pages: 0, sel: null, undo: [], redo: [], dirty: false,
    paper: null, onPages: null, onDirty: null, toast: () => {}, lyric: null,
  };

  /* ---------- engine ---------- */
  function engine() {
    if (tk) return Promise.resolve(tk);
    if (loading) return loading;
    loading = new Promise((resolve, reject) => {
      const s = document.createElement('script'); s.src = '/static/vendor/verovio-toolkit-wasm.js';
      s.onerror = () => reject(Error('Не удалось загрузить нотный движок'));
      s.onload = () => {
        const v = window.verovio;
        const ready = () => { tk = new v.toolkit(); resolve(tk); };
        if (v.module.calledRun) ready(); else v.module.onRuntimeInitialized = ready;
      };
      document.head.append(s);
    });
    return loading;
  }

  /* ---------- MusicXML model ---------- */
  const kids = (el, tag) => [...el.children].filter(c => c.localName === tag);
  const kid = (el, tag) => [...el.children].find(c => c.localName === tag) || null;
  const txt = (el, tag, d = '') => kid(el, tag)?.textContent ?? d;
  let idSeq = 0;
  function ensureIds() {
    const notes = [...S.doc.getElementsByTagName('note')];
    const used = new Set(notes.map(n => n.getAttribute('id')));
    for (const n of notes) if (!n.getAttribute('id')) {
      let id;
      do { id = 'dz' + (++idSeq).toString(36); } while (used.has(id));
      n.setAttribute('id', id);
    }
  }
  function partNames() {
    const out = {};
    for (const sp of S.doc.getElementsByTagName('score-part')) out[sp.getAttribute('id')] = txt(sp, 'part-name', sp.getAttribute('id'));
    return out;
  }
  /* events: per part, per voice, in time order across measures */
  function model() {
    const parts = [];
    for (const [pi, part] of kids(S.doc.documentElement, 'part').entries()) {
      let div = 1, fifths = 0, beats = 4, btype = 4;
      const measures = [];
      for (const [mi, m] of kids(part, 'measure').entries()) {
        const at = kid(m, 'attributes');
        if (at) {
          if (kid(at, 'divisions')) div = Number(txt(at, 'divisions'));
          const k = kid(at, 'key'); if (k) fifths = Number(txt(k, 'fifths', '0'));
          const t = kid(at, 'time'); if (t) { beats = Number(txt(t, 'beats', '4')); btype = Number(txt(t, 'beat-type', '4')); }
        }
        let pos = 0, last = null;
        const evs = [];
        for (const c of m.children) {
          if (c.localName === 'backup') pos -= Number(txt(c, 'duration', '0'));
          else if (c.localName === 'forward') pos += Number(txt(c, 'duration', '0'));
          else if (c.localName === 'note') {
            const d = Number(txt(c, 'duration', '0'));
            if (kid(c, 'chord') && last) { last.els.push(c); continue; }
            if (kid(c, 'grace')) continue;
            last = { els: [c], start: pos, dur: d, voice: txt(c, 'voice', '1'), staff: txt(c, 'staff', '1'), m, mi, pi, part, rest: !!kid(c, 'rest') };
            evs.push(last); pos += d;
          }
        }
        measures.push({ m, mi, div, fifths, beats, btype, evs, len: beats * 4 / btype * div });
      }
      parts.push({ part, pi, id: part.getAttribute('id'), measures });
    }
    return parts;
  }
  function locate(id) {
    for (const p of model()) for (const ms of p.measures) for (const e of ms.evs) {
      const i = e.els.findIndex(x => x.getAttribute('id') === id);
      if (i >= 0) return { p, ms, e, el: e.els[i] };
    }
    return null;
  }
  function voiceSeq(p, voice, staff) {
    const out = [];
    for (const ms of p.measures) for (const e of ms.evs) if (e.voice === voice && e.staff === staff) out.push({ ms, e });
    return out;
  }
  function pitchOf(el) {
    const p = kid(el, 'pitch'); if (!p) return null;
    return { step: txt(p, 'step'), octave: Number(txt(p, 'octave')), alter: Number(txt(p, 'alter', '0')) };
  }
  const midi = p => 12 * (p.octave + 1) + SEMI[p.step] + p.alter;
  function keyAlter(fifths, step) {
    if (fifths > 0) return SHARPS.slice(0, fifths).includes(step) ? 1 : 0;
    if (fifths < 0) return SHARPS.slice().reverse().slice(0, -fifths).includes(step) ? -1 : 0;
    return 0;
  }
  function setChild(el, tag, value, before) {
    let c = kid(el, tag);
    if (value === null) { c?.remove(); return; }
    if (!c) { c = S.doc.createElement(tag); const ref = before ? [...el.children].find(x => before.includes(x.localName)) : null; el.insertBefore(c, ref || null); }
    c.textContent = value; return c;
  }
  const AFTER_PITCH = ['duration', 'tie', 'instrument', 'voice', 'type', 'dot', 'accidental', 'time-modification', 'stem', 'notehead', 'staff', 'beam', 'notations', 'lyric', 'play'];
  function setPitch(el, p) {
    let pe = kid(el, 'pitch');
    const rest = kid(el, 'rest');
    if (!pe) { pe = S.doc.createElement('pitch'); el.insertBefore(pe, rest || [...el.children].find(x => AFTER_PITCH.includes(x.localName)) || null); rest?.remove(); }
    pe.replaceChildren();
    const add = (t, v) => { const c = S.doc.createElement(t); c.textContent = v; pe.append(c); };
    add('step', p.step); if (p.alter) add('alter', String(p.alter)); add('octave', String(p.octave));
  }
  /* accidentals shown where the sounding alteration differs from key / earlier notes of the bar */
  function respellAccidentals(ms) {
    const state = {};
    const notes = ms.evs.flatMap(e => e.els.map(el => ({ el, t: e.start, staff: e.staff }))).sort((a, b) => a.t - b.t);
    for (const { el, staff } of notes) {
      const p = pitchOf(el); if (!p) continue;
      const k = staff + p.step + p.octave;
      const cur = k in state ? state[k] : keyAlter(ms.fifths, p.step);
      kid(el, 'accidental')?.remove();
      if (cur !== p.alter) {
        const a = S.doc.createElement('accidental');
        a.textContent = { '-2': 'flat-flat', '-1': 'flat', '0': 'natural', '1': 'sharp', '2': 'double-sharp' }[p.alter];
        el.insertBefore(a, [...el.children].find(x => ['time-modification', 'stem', 'notehead', 'staff', 'beam', 'notations', 'lyric', 'play'].includes(x.localName)) || null);
      }
      state[k] = p.alter;
    }
  }
  function typeOf(q) {
    for (const [v, t] of TYPES) { if (Math.abs(q - v) < 1e-6) return [t, 0]; if (Math.abs(q - v * 1.5) < 1e-6) return [t, 1]; if (Math.abs(q - v * 1.75) < 1e-6) return [t, 2]; }
    return null;
  }
  function setDur(e, d, div) {
    const td = typeOf(d / div); if (!td) return false;
    for (const el of e.els) {
      setChild(el, 'duration', String(d));
      kids(el, 'dot').forEach(x => x.remove()); kid(el, 'time-modification')?.remove();
      const t = setChild(el, 'type', td[0], ['dot', 'accidental', 'time-modification', 'stem', 'notehead', 'staff', 'beam', 'notations', 'lyric', 'play']);
      for (let i = 0; i < td[1]; i++) { const dot = S.doc.createElement('dot'); t.after(dot); }
    }
    e.dur = d; return true;
  }
  /* split a span of divisions into standard values, longest first (a rest of 5 eighths = half + eighth) */
  function pieces(d, div) {
    const out = [];
    const vals = TYPES.flatMap(([v]) => [v * 1.5, v]).map(v => v * div).filter(v => Number.isInteger(v)).sort((a, b) => b - a);
    while (d > 0) { const v = vals.find(x => x <= d); if (!v) return null; out.push(v); d -= v; }
    return out;
  }
  function restLike(e, d) {
    const el = S.doc.createElement('note');
    const r = S.doc.createElement('rest'); el.append(r);
    const add = (t, v) => { const c = S.doc.createElement(t); c.textContent = v; el.append(c); return c; };
    add('duration', String(d)); add('voice', e.voice);
    const td = typeOf(d / divOf(e)); if (td) { add('type', td[0]); for (let i = 0; i < td[1]; i++) el.append(S.doc.createElement('dot')); }
    if (kid(e.els[0], 'staff')) add('staff', e.staff);
    el.setAttribute('id', 'dz' + (++idSeq).toString(36));
    return el;
  }
  const divOf = e => model()[e.pi].measures[e.mi].div;
  /* Sibelius beam groups: per quarter, per dotted quarter in compound meters; rests break beams */
  function rebeam(ms) {
    const voices = [...new Set(ms.evs.map(e => e.voice + '|' + e.staff))];
    const group = (ms.btype === 8 && ms.beats % 3 === 0) ? 1.5 * ms.div : (ms.btype === 2 ? 2 * ms.div : ms.div);
    for (const vk of voices) {
      const evs = ms.evs.filter(e => e.voice + '|' + e.staff === vk);
      for (const e of evs) for (const el of e.els) kids(el, 'beam').forEach(b => b.remove());
      let run = [];
      const flush = () => {
        if (run.length >= 2) run.forEach((e, i) => {
          const b = S.doc.createElement('beam'); b.setAttribute('number', '1');
          b.textContent = i === 0 ? 'begin' : i === run.length - 1 ? 'end' : 'continue';
          const el = e.els[0];
          el.insertBefore(b, [...el.children].find(x => ['notations', 'lyric', 'play'].includes(x.localName)) || null);
        });
        run = [];
      };
      for (const e of evs) {
        const beamable = !e.rest && e.dur < ms.div && typeOf(e.dur / ms.div);
        if (!beamable) { flush(); continue; }
        if (run.length && Math.floor(e.start / group) !== Math.floor(run[0].start / group)) flush();
        run.push(e);
      }
      flush();
    }
  }

  /* ---------- rendering ---------- */
  const OPTIONS = {
    pageWidth: 2100, pageHeight: 2970, scale: 40, adjustPageHeight: true, header: 'auto', footer: 'none',
    breaks: 'encoded', svgViewBox: true, minLastJustification: 0, xmlIdSeed: 1, inputFrom: 'xml',
    // Воздух вокруг знаков (темп, динамика, вилки, артикуляция): по умолчанию Verovio прижимает их к стану.
    defaultTopMargin: 2, defaultBottomMargin: 2, dynamDist: 2, topMarginArtic: 1.5, bottomMarginArtic: 1.5,
    spacingStaff: 14, spacingSystem: 10,
  };
  function pageHead() {
    const words = [...S.doc.querySelectorAll('credit > credit-words')].filter(w => w.textContent.trim());
    let head = '';
    if (words.length) {
      words.sort((a, b) => Number(b.getAttribute('default-y') || 0) - Number(a.getAttribute('default-y') || 0));
      const rows = [];
      for (const w of words) {
        const y = Number(w.getAttribute('default-y') || 0), fs = Number(w.getAttribute('font-size') || 12);
        if (rows.length && rows.at(-1).y - y < 0.8 * fs) rows.at(-1).ws.push(w); else rows.push({ y, ws: [w] });
      }
      const size = w => Math.round(Number(w.getAttribute('font-size') || 12) / 12 * 100);
      const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
      for (const align of ['left', 'center', 'right']) {
        const lines = rows.map(r => {
          // Одна строка шапки — один размер: композитор (справа) и автор слов (слева) стоят на одной высоте,
          // но движок отдаёт им разный font-size (14 и 10), в печати они одинаковые.
          const rowSize = Math.max(...r.ws.map(size));
          const mine = r.ws.filter(w => (['left', 'center', 'right'].includes(w.getAttribute('justify')) ? w.getAttribute('justify') : 'center') === align);
          if (mine.length) { const w = mine[0]; return `<rend halign="${align}" valign="top" fontsize="${rowSize}%"${w.getAttribute('font-weight') === 'bold' ? ' fontweight="bold"' : ''}>${esc(mine.map(m => m.textContent.trim()).join(' '))}</rend>`; }
          return `<rend halign="${align}" valign="top" fontsize="${rowSize}%"> </rend>`;
        });
        while (lines.length && lines.at(-1).endsWith('> </rend>')) lines.pop();
        head += lines.join('');
      }
      head = `<pgHead func="first">${head}</pgHead>`;
    }
    return head + '<pgHead func="all"><rend halign="right" valign="top" fontsize="110%"><num label="page">2</num></rend></pgHead>';
  }
  // Слово не продолжается через такт, в котором у партии нет ни одного слога этой строки текста (одни паузы
  // или ноты без текста): в оригинале там пусто, а Verovio тянет через такт цепочку тире. Слог «ма» в конце
  // такта и следующий слог через такт без текста — разные слова. Внутри такта (распев на одном такте) и
  // между соседними тактами слово не рвётся.
  function breakWordsOverRests(part) {
    const measures = [...part.getElementsByTagName('measure')];
    const byNum = new Map();
    measures.forEach((m, mi) => {
      for (const l of m.getElementsByTagName('lyric')) {
        const k = l.getAttribute('number') || '1';
        if (!byNum.has(k)) byNum.set(k, []);
        byNum.get(k).push({ l, mi });
      }
    });
    const set = (l, v) => { const s = l.getElementsByTagName('syllabic')[0]; if (s) s.textContent = v; };
    const val = l => l.getElementsByTagName('syllabic')[0]?.textContent.trim();
    for (const items of byNum.values()) {
      for (let i = 0; i + 1 < items.length; i++) {
        const a = items[i], b = items[i + 1], va = val(a.l), vb = val(b.l);
        if (!((va === 'begin' || va === 'middle') && (vb === 'middle' || vb === 'end'))) continue;
        if (b.mi - a.mi < 2) continue; // между слогами нет целого такта без текста
        set(a.l, va === 'begin' ? 'single' : 'end');
        set(b.l, vb === 'middle' ? 'begin' : 'single');
      }
    }
  }
  // Копия документа для Verovio (S.doc и MusicXML движка не меняются):
  //  1. нумерация тактов как в печати — затакт (number=0, implicit, так выдавал старый движок) становится
  //     тактом 1, дальше 2, 3, …; новый движок уже выдаёт затакт с number=1;
  //  2. последний слог строки текста в партии, у которого слово «продолжается» (begin/middle), но следующего
  //     слога нет (слово переходит на страницу, которой нет), показываем законченным: иначе Verovio тянет
  //     тире до конца системы через такты, где в оригинале нет ни текста, ни знаков.
  function displayDoc() {
    const copy = S.doc.cloneNode(true);
    const first = copy.querySelector('part > measure');
    if (first && /^0+$/.test(first.getAttribute('number') || '')) {
      for (const m of copy.getElementsByTagName('measure')) {
        const n = m.getAttribute('number');
        if (/^\d+$/.test(n || '')) m.setAttribute('number', String(Number(n) + 1));
      }
    }
    for (const part of copy.getElementsByTagName('part')) breakWordsOverRests(part);
    for (const part of copy.getElementsByTagName('part')) {
      const last = new Map();
      for (const l of part.getElementsByTagName('lyric')) last.set(l.getAttribute('number') || '1', l);
      for (const l of last.values()) {
        const syl = l.getElementsByTagName('syllabic')[0], v = syl?.textContent.trim();
        if (v === 'begin') syl.textContent = 'single'; else if (v === 'middle') syl.textContent = 'end';
      }
    }
    return copy;
  }
  async function render() {
    await engine();
    ensureIds();
    const xml = new XMLSerializer().serializeToString(displayDoc());
    tk.setOptions(OPTIONS);
    if (!tk.loadData(xml)) throw Error('Не удалось отобразить ноты');
    let mei = tk.getMEI();
    mei = mei.replace(/<pgHead\b[\s\S]*?<\/pgHead>/g, '').replace(/(<scoreDef\b[^>]*>)/, `$1${pageHead()}`);
    const above = new Set([...S.doc.getElementsByTagName('lyric')].filter(l => l.getAttribute('placement') === 'above').map(l => l.getAttribute('number')));
    for (const n of above) mei = mei.replace(new RegExp(`<verse ([^>]*)n="${n}"`, 'g'), `<verse $1n="${n}" place="above"`);
    tk.setOptions({ inputFrom: 'mei' });
    tk.loadData(mei);
    S.measureNums = new Map([...mei.matchAll(/<measure\b[^>]*>/g)].map(m => [(m[0].match(/xml:id="([^"]+)"/) || [])[1], (m[0].match(/\bn="([^"]*)"/) || [])[1]]));
    S.pages = tk.getPageCount();
    S.page = Math.min(Math.max(1, S.page), S.pages);
    Player.invalidate();
    showPage();
  }
  // Verovio рисует номер первого такта системы сам, но пропускает его там, где в начале такта стоит
  // другая пометка (рамка с цифрой на первой системе). Недостающие номера дорисовываем курсивом над
  // станом слева от стана (не над рамкой), как в печати и Sibelius. Нумерация сдвинута (см. displayDoc): затакт — такт 1. Самый первый такт партитуры не нумеруется.
  function systemNumbers(svg) {
    [...svg.querySelectorAll('g.system')].forEach((sys, i) => {
      const m = sys.querySelector('g.measure'), staff = m?.querySelector('g.staff');
      const n = m && S.measureNums?.get(m.getAttribute('id'));
      if (!staff || !n || n === '0' || (S.page === 1 && i === 0) || m.querySelector('g.mNum')) return;
      const lines = [...staff.querySelectorAll(':scope > path')].slice(0, 5); if (lines.length < 5) return;
      const b = lines[0].getBBox(), unit = (lines[4].getBBox().y - b.y) / 4;
      const t = document.createElementNS(NS.svg, 'text');
      t.setAttribute('class', 'measure-number');
      t.setAttribute('x', b.x - unit * 0.4); t.setAttribute('y', b.y - unit * 0.9); t.setAttribute('text-anchor', 'end');
      t.setAttribute('font-size', unit * 1.6); t.setAttribute('font-style', 'italic'); t.setAttribute('font-family', 'Times New Roman, serif');
      t.textContent = n;
      sys.append(t);
    });
  }
  // Темп (Adagio ♩ = 63): Verovio ставит блок вплотную к стану, а ноту — вплотную к слову. Поднимаем блок
  // и добавляем зазор перед нотой; всё в долях интервала между линиями стана (не зависит от масштаба).
  function tempoAir(svg) {
    for (const g of svg.querySelectorAll('g.tempo')) {
      const text = g.querySelector('text'), staff = g.closest('g.measure')?.querySelector('g.staff');
      const lines = staff ? [...staff.querySelectorAll(':scope > path')].slice(0, 5) : [];
      if (!text || lines.length < 5) continue;
      const unit = (lines[4].getBBox().y - lines[0].getBBox().y) / 4;
      for (const t of g.querySelectorAll('tspan[font-family="Leipzig"]')) t.setAttribute('dx', unit * 0.9);
      text.setAttribute('transform', `translate(0 ${-unit * 1.3})`);
    }
  }
  // Verovio между далёкими слогами одного слова рисует цепочку дефисов через весь распев. Оставляем один
  // дефис сразу после слога: цепочка в пустом месте (где в оригинале нет текста) — лишняя.
  function dashChains(svg) {
    for (const sys of svg.querySelectorAll('g.system')) {
      const rows = new Map();
      sys.querySelectorAll('g.measure').forEach(m => m.querySelectorAll('g.staff').forEach((st, si) => {
        [...st.querySelectorAll('g.verse')].forEach((v, vi) => {
          const key = si + ':' + vi;
          const items = rows.get(key) || rows.set(key, []).get(key);
          for (const el of v.querySelectorAll('g.syl tspan, g.syl rect')) items.push({ el, dash: el.tagName === 'rect', x: el.getBBox().x });
        });
      }));
      for (const items of rows.values()) {
        items.sort((a, b) => a.x - b.x);
        let prevDash = false;
        for (const it of items) { if (it.dash && prevDash) it.el.remove(); prevDash = it.dash; }
      }
    }
  }
  function showPage() {
    const svgText = tk.renderToSVG(S.page);
    const doc = new DOMParser().parseFromString(svgText, 'image/svg+xml');
    doc.querySelectorAll('style').forEach(x => x.remove());
    const svg = document.importNode(doc.documentElement, true);
    S.paper.replaceChildren(svg);
    systemNumbers(svg);
    tempoAir(svg);
    dashChains(svg);
    for (const g of svg.querySelectorAll('g.note, g.rest')) g.classList.add('selectable-note');
    if (S.sel) mark(S.sel);
    Player.repaint();
    S.onPages?.(S.page, S.pages);
  }
  function mark(id) {
    S.paper.querySelectorAll('.selected-note').forEach(n => n.classList.remove('selected-note'));
    const g = S.paper.querySelector(`[id="${CSS.escape(id)}"]`); g?.classList.add('selected-note');
    return g;
  }
  function select(id, follow = true) {
    S.sel = id;
    if (!id) { mark(''); status(); return; }
    if (follow) {
      const pg = tk.getPageWithElement(id);
      if (pg && pg !== S.page) { S.page = pg; showPage(); }
    }
    const g = mark(id); g?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    status();
  }
  function status() {
    const el = document.getElementById('edit-status'); if (!el) return;
    const loc = S.sel && locate(S.sel);
    if (!loc) { el.textContent = ''; el.hidden = true; return; }
    const p = pitchOf(loc.el);
    const names = partNames();
    const q = loc.e.dur / loc.ms.div;
    const tn = { '64th': '1/64', '32nd': '1/32', '16th': '1/16', eighth: 'восьмая', quarter: 'четверть', half: 'половинная', whole: 'целая', breve: 'бревис' };
    const td = typeOf(q);
    el.hidden = false;
    el.textContent = `${names[loc.p.id] || 'Партия ' + (loc.p.pi + 1)} · такт ${loc.ms.m.getAttribute('number')} · голос ${loc.e.voice} · ` +
      (p ? `${p.step}${p.alter > 0 ? '♯'.repeat(p.alter) : p.alter < 0 ? '♭'.repeat(-p.alter) : ''}${p.octave}` : 'пауза') +
      ` · ${td ? tn[td[0]] + (td[1] ? ' с точкой' : '') : q + ' четв.'}`;
  }

  /* ---------- editing ---------- */
  function snapshot() { S.undo.push(new XMLSerializer().serializeToString(S.doc)); if (S.undo.length > 200) S.undo.shift(); S.redo = []; }
  async function commit(selectId) {
    S.dirty = true; S.onDirty?.(true);
    if (selectId !== undefined) S.sel = selectId;
    await render(); if (S.sel) select(S.sel); else status();
  }
  async function restore(from, to) {
    if (!from.length) return;
    to.push(new XMLSerializer().serializeToString(S.doc));
    S.doc = new DOMParser().parseFromString(from.pop(), 'application/xml');
    S.dirty = true; S.onDirty?.(true);
    if (S.sel && !locate(S.sel)) S.sel = null;
    await render(); if (S.sel) select(S.sel);
  }
  async function changePitch(fn) {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    snapshot();
    let p = pitchOf(loc.el);
    if (!p) {   // a rest becomes a note near the previous note of the voice
      const seq = voiceSeq(loc.p, loc.e.voice, loc.e.staff);
      const i = seq.findIndex(x => x.e === loc.e);
      const prev = seq.slice(0, i).reverse().find(x => !x.e.rest) || seq.slice(i + 1).find(x => !x.e.rest);
      p = prev ? pitchOf(prev.e.els[0]) : { step: 'B', octave: 4, alter: 0 };
      kids(loc.el, 'rest').forEach(r => r.remove());
    }
    const np = fn(p, loc.ms);
    if (!np) { S.undo.pop(); return; }
    setPitch(loc.el, np);
    respellAccidentals(model()[loc.p.pi].measures[loc.ms.mi]);
    rebeam(model()[loc.p.pi].measures[loc.ms.mi]);
    await commit(S.sel);
    Player.preview(np);
  }
  const diatonic = (p, d, fifths) => {
    let i = STEPS.indexOf(p.step) + d, oct = p.octave;
    while (i < 0) { i += 7; oct--; } while (i > 6) { i -= 7; oct++; }
    return { step: STEPS[i], octave: oct, alter: keyAlter(fifths, STEPS[i]) };
  };
  function letter(p, step, fifths) {
    let best = null;
    for (const oct of [p.octave - 1, p.octave, p.octave + 1]) {
      const q = { step, octave: oct, alter: keyAlter(fifths, step) };
      if (!best || Math.abs(midi(q) - midi(p)) < Math.abs(midi(best) - midi(p))) best = q;
    }
    return best;
  }
  async function changeDuration(q, dotted) {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    const { ms, e } = loc;
    let d = q * ms.div * (dotted ? 1.5 : 1);
    if (!Number.isInteger(d)) { S.toast('Такая длительность не помещается в сетку такта'); return; }
    if (d === e.dur) return;
    const after = ms.evs.filter(x => x.voice === e.voice && x.staff === e.staff && x.start > e.start);
    snapshot();
    if (d < e.dur) {
      const rest = pieces(e.dur - d, ms.div);
      if (!rest) { S.undo.pop(); S.toast('Не получается разбить остаток такта'); return; }
      setDur(e, d, ms.div);
      let ref = e.els.at(-1);
      for (const r of rest) { const el = restLike(e, r); ref.after(el); ref = el; }
    } else {
      let need = d - e.dur;
      const free = after.reduce((s, x) => s + x.dur, 0) + Math.max(0, ms.len - (e.start + e.dur + after.reduce((s, x) => s + x.dur, 0)));
      if (need > free) { S.undo.pop(); S.toast('В такте не хватает места для такой длительности'); return; }
      for (const x of after) {
        if (need <= 0) break;
        if (x.dur <= need) { need -= x.dur; x.els.forEach(el => el.remove()); }
        else {
          const left = x.dur - need;
          if (!typeOf(left / ms.div)) {
            const ps = pieces(left, ms.div);
            if (!ps) { S.undo.pop(); S.toast('Не получается разбить остаток такта'); return; }
            if (x.rest) { setDur(x, ps[0], ms.div); let ref = x.els.at(-1); for (const r of ps.slice(1)) { const el = restLike(x, r); ref.after(el); ref = el; } }
            else { S.undo.pop(); S.toast('Следующая нота не делится — сначала укоротите её'); return; }
          } else setDur(x, left, ms.div);
          need = 0;
        }
      }
      setDur(e, d, ms.div);
    }
    const fresh = model()[loc.p.pi].measures[ms.mi];
    rebeam(fresh); respellAccidentals(fresh);
    await commit(S.sel);
  }
  async function toggleDot() {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    const td = typeOf(loc.e.dur / loc.ms.div); if (!td) return;
    const base = TYPES.find(t => t[1] === td[0])[0];
    await changeDuration(base, !td[1]);
  }
  async function toRest() {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    snapshot();
    if (kid(loc.el, 'chord')) { loc.el.remove(); await commit(loc.e.els[0].getAttribute('id')); return; }
    loc.e.els.slice(1).forEach(el => el.remove());
    const el = loc.e.els[0];
    for (const t of ['pitch', 'accidental', 'stem', 'beam', 'notations', 'lyric', 'tie', 'notehead']) kids(el, t).forEach(x => x.remove());
    if (!kid(el, 'rest')) el.insertBefore(S.doc.createElement('rest'), el.firstChild);
    rebeam(model()[loc.p.pi].measures[loc.ms.mi]);
    await commit(el.getAttribute('id'));
  }
  async function addInterval(n) {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    const p = pitchOf(loc.el); if (!p) return;
    snapshot();
    const np = diatonic(p, n - 1, loc.ms.fifths);
    const el = loc.e.els.at(-1).cloneNode(true);
    el.setAttribute('id', 'dz' + (++idSeq).toString(36));
    if (!kid(el, 'chord')) el.insertBefore(S.doc.createElement('chord'), el.firstChild);
    for (const t of ['lyric', 'beam', 'notations', 'tie']) kids(el, t).forEach(x => x.remove());
    setPitch(el, np);
    loc.e.els.at(-1).after(el);
    respellAccidentals(model()[loc.p.pi].measures[loc.ms.mi]);
    await commit(el.getAttribute('id'));
    Player.preview(np);
  }
  async function toggleTie() {
    const loc = S.sel && locate(S.sel); if (!loc) return;
    const p = pitchOf(loc.el); if (!p) return;
    const seq = voiceSeq(loc.p, loc.e.voice, loc.e.staff);
    const i = seq.findIndex(x => x.e === loc.e);
    const next = seq[i + 1]?.e.els.find(el => { const q = pitchOf(el); return q && midi(q) === midi(p); });
    if (!next) { S.toast('Следующая нота другой высоты — связать нельзя'); return; }
    snapshot();
    const has = [...kids(loc.el, 'tie')].some(t => t.getAttribute('type') === 'start');
    const tie = (el, type, on) => {
      kids(el, 'tie').filter(t => t.getAttribute('type') === type).forEach(t => t.remove());
      const nt = kid(el, 'notations');
      nt && kids(nt, 'tied').filter(t => t.getAttribute('type') === type).forEach(t => t.remove());
      if (!on) { if (nt && !nt.children.length) nt.remove(); return; }
      const t = S.doc.createElement('tie'); t.setAttribute('type', type);
      el.insertBefore(t, [...el.children].find(x => ['instrument', 'voice', 'type'].includes(x.localName)) || null);
      let n2 = kid(el, 'notations');
      if (!n2) { n2 = S.doc.createElement('notations'); el.insertBefore(n2, [...el.children].find(x => ['lyric', 'play'].includes(x.localName)) || null); }
      const td = S.doc.createElement('tied'); td.setAttribute('type', type); n2.append(td);
    };
    tie(loc.el, 'start', !has); tie(next, 'stop', !has);
    await commit(S.sel);
  }
  function neighbour(d) {
    const loc = S.sel && locate(S.sel); if (!loc) return null;
    const seq = voiceSeq(loc.p, loc.e.voice, loc.e.staff);
    const i = seq.findIndex(x => x.e === loc.e);
    return seq[i + d]?.e.els[0].getAttribute('id') || null;
  }

  /* lyrics (Ctrl/Cmd+L): type a syllable, "-" continues the word on the next note, space ends it */
  function lyricEditor() {
    const loc = S.sel && locate(S.sel); if (!loc || loc.e.rest) return;
    const g = mark(S.sel); if (!g) return;
    const box = g.getBoundingClientRect(), host = S.paper.getBoundingClientRect();
    let inp = document.getElementById('lyric-input');
    if (!inp) { inp = document.createElement('input'); inp.id = 'lyric-input'; inp.className = 'lyric-input'; inp.autocomplete = 'off'; S.paper.parentElement.append(inp); }
    const el = loc.e.els[0];
    const ly = kids(el, 'lyric').find(l => (l.getAttribute('number') || '1') === '1');
    inp.value = ly ? txt(ly, 'text') : '';
    const sc = S.paper.parentElement;
    inp.style.left = (box.left - host.left + sc.scrollLeft - 20) + 'px';
    inp.style.top = (box.bottom - host.top + sc.scrollTop + 30) + 'px';
    inp.hidden = false; inp.focus(); inp.select();
    S.lyric = { cont: S.lyric?.cont || false };
    inp.onkeydown = async ev => {
      const key = ev.key || ({ Minus: '-', NumpadSubtract: '-', Space: ' ' })[ev.code] || '';
      if (!['-', ' ', 'Enter', 'Escape', 'Tab'].includes(key)) return;
      ev.preventDefault(); ev.stopPropagation();
      if (key === 'Escape') { inp.hidden = true; S.lyric = null; return; }
      const word = inp.value.trim();
      const hyph = key === '-';
      if (word) {
        snapshot();
        const l = ly || S.doc.createElement('lyric');
        l.setAttribute('number', '1'); l.replaceChildren();
        const syl = S.doc.createElement('syllabic');
        syl.textContent = S.lyric?.cont ? (hyph ? 'middle' : 'end') : (hyph ? 'begin' : 'single');
        const t = S.doc.createElement('text'); t.textContent = word; l.append(syl, t);
        if (!ly) el.insertBefore(l, kid(el, 'play'));
      }
      S.lyric = { cont: hyph && !!word };
      const next = (key === 'Enter') ? null : neighbour(1);
      inp.hidden = true;
      if (word) await commit(next || S.sel); else if (next) select(next);
      if (next && key !== 'Enter') lyricEditor(); else S.lyric = null;
    };
    inp.onblur = () => { inp.hidden = true; };
  }

  async function keydown(e) {
    if (!S.doc || e.target.closest('input,select,textarea')) return false;
    if (!e.key) Object.defineProperty(e, 'key', { value: ({ Minus: '-', NumpadSubtract: '-', Equal: '=', NumpadAdd: '+', Space: ' ', Period: '.' })[e.code] || '' });
    const mod = e.metaKey || e.ctrlKey;
    if (S.pitchOnly && ![' ', 'p', 'P', 'Escape', 'ArrowRight', 'ArrowLeft'].includes(e.key)) {
      if (e.key === 'Enter' && S.sel) { e.preventDefault(); openPitchEditor(S.sel); return true; }
      return false;
    }
    if (mod && e.key.toLowerCase() === 'z') { e.preventDefault(); await (e.shiftKey ? restore(S.redo, S.undo) : restore(S.undo, S.redo)); return true; }
    if (mod && e.key.toLowerCase() === 'y') { e.preventDefault(); await restore(S.redo, S.undo); return true; }
    if (e.key === ' ' || (!mod && e.key.toLowerCase() === 'p' && !S.sel)) { e.preventDefault(); Player.toggle(S.sel); return true; }
    if (!S.sel) return false;
    const loc = locate(S.sel); if (!loc) { S.sel = null; return false; }
    const fifths = loc.ms.fifths;
    if (mod && e.key.toLowerCase() === 'l') { e.preventDefault(); lyricEditor(); return true; }
    switch (e.key) {
      case 'Escape': select(null); return true;
      case 'ArrowRight': case 'ArrowLeft': { e.preventDefault(); const n = neighbour(e.key === 'ArrowRight' ? 1 : -1); if (n) { select(n); const q = locate(n); const p = q && pitchOf(q.el); if (p) Player.preview(p); } return true; }
      case 'ArrowUp': case 'ArrowDown': e.preventDefault(); await changePitch(p => mod ? { ...p, octave: p.octave + (e.key === 'ArrowUp' ? 1 : -1) } : diatonic(p, e.key === 'ArrowUp' ? 1 : -1, fifths)); return true;
      case 'Delete': case 'Backspace': e.preventDefault(); await toRest(); return true;
      case '+': case '=': if (e.key === '=' && !e.shiftKey) { await changePitch(p => ({ ...p, alter: 0 })); return true; } await changePitch(p => ({ ...p, alter: Math.min(2, p.alter + 1) })); return true;
      case '-': await changePitch(p => ({ ...p, alter: Math.max(-2, p.alter - 1) })); return true;
      case '.': await toggleDot(); return true;
      case 'Enter': e.preventDefault(); await toggleTie(); return true;
      case '0': await toRest(); return true;
    }
    if (e.altKey && /^Digit[2-8]$/.test(e.code)) { e.preventDefault(); await addInterval(Number(e.code.slice(5))); return true; }
    if (!mod && !e.altKey && KEYPAD[e.key] !== undefined) { e.preventDefault(); await changeDuration(KEYPAD[e.key], false); return true; }
    if (!mod && /^[a-gA-G]$/.test(e.key)) { await changePitch(p => letter(p, e.key.toUpperCase(), fifths)); return true; }
    return false;
  }

  /* ---------- playback ---------- */
  const Player = (() => {
    let ctx = null, master = null, bank = {}, bankName = localStorage.getItem('dz-sound') || 'choir_aahs';
    let events = null, measures = [], total = 0, playing = false, startAt = 0, offset = 0, timer = null, raf = null, next = 0;
    let rate = 1, metro = false, channels = {}, lit = new Set();
    const now = () => playing ? offset + (ctx.currentTime - startAt) * 1000 * rate : offset;
    async function audio() {
      if (!ctx) { ctx = new (window.AudioContext || window.webkitAudioContext)(); master = ctx.createGain(); master.gain.value = 0.9; master.connect(ctx.destination); }
      if (ctx.state === 'suspended') await ctx.resume();
      if (!bank[bankName]) {
        const r = await fetch(`/static/vendor/sf/${bankName}.json`); const data = await r.json();
        const out = {};
        await Promise.all(Object.entries(data).map(async ([name, b64]) => {
          const bin = Uint8Array.from(atob(b64), c => c.charCodeAt(0));
          const m = name.match(/^([A-G])(b?)(-?\d)$/); if (!m) return;
          const n = 12 * (Number(m[3]) + 1) + SEMI[m[1]] - (m[2] ? 1 : 0);
          try { out[n] = await ctx.decodeAudioData(bin.buffer); } catch (e) { }
        }));
        bank[bankName] = out;
      }
    }
    function channelOf(id, ctx) {
      // ctx: the score model built once per prepare() (rebuilding it for every note froze the page for minutes)
      const loc = ctx ? ctx.idx.get(id) : locate(id); if (!loc) return null;
      const names = ctx ? ctx.names : partNames();
      const parts = ctx ? ctx.parts : model();
      const key = loc.p.id + ':' + loc.e.voice;
      if (!channels[key]) {
        const voices = [...new Set(loc.p.measures.flatMap(ms => ms.evs.map(e => e.voice)))];
        let name = names[loc.p.id] || loc.p.id;
        if (parts.length === 2 && voices.length === 2) name = VOICE_NAMES[loc.p.pi * 2 + voices.indexOf(loc.e.voice)] || name;
        else if (voices.length > 1) name += ' · ' + loc.e.voice;
        channels[key] = { name, vol: 0.8, mute: false, solo: false };
      }
      return key;
    }
    function prepare() {
      if (events) return;
      const tm = tk.renderToTimemap({ includeMeasures: true, includeRests: false });
      events = []; measures = [];
      const seen = new Set();
      const parts = model(), idx = new Map();
      for (const p of parts) for (const ms of p.measures) for (const e of ms.evs) for (const el of e.els) idx.set(el.getAttribute('id'), { p, ms, e, el });
      const ctx = { parts, idx, names: partNames() };
      // times from the timemap, pitches from the score itself: asking Verovio note by note took seconds
      const offAt = new Map();
      for (const en of tm) for (const id of en.off || []) offAt.set(id, en.tstamp);
      for (const en of tm) {
        if (en.measureOn) measures.push({ t: en.tstamp, id: en.measureOn });
        for (const id of en.on || []) {
          if (seen.has(id)) continue; seen.add(id);
          const loc = idx.get(id); if (!loc) continue;
          if (kids(loc.el, 'tie').some(t => t.getAttribute('type') === 'stop')) continue;   // sounding already
          const p = pitchOf(loc.el); if (!p || !(p.step in SEMI)) continue;
          const d = (offAt.get(id) ?? en.tstamp) - en.tstamp;
          if (!(d > 0)) continue;
          events.push({ t: en.tstamp, d, pitch: midi(p), id, ch: channelOf(id, ctx) });
        }
      }
      events.sort((a, b) => a.t - b.t);
      total = Math.max(0, ...events.map(e => e.t + e.d), ...tm.map(e => e.tstamp));
      renderMixer(); bar();
    }
    function audible(ch) {
      const c = channels[ch]; if (!c) return 0;
      const solo = Object.values(channels).some(x => x.solo);
      return c.mute || (solo && !c.solo) ? 0 : c.vol;
    }
    function voice(pitch, when, dur, vol) {
      const b = bank[bankName]; if (!b || !vol) return;
      let n = pitch; while (!b[n] && n > 21) n--; if (!b[n]) return;
      const src = ctx.createBufferSource(); src.buffer = b[n]; src.playbackRate.value = Math.pow(2, (pitch - n) / 12);
      const g = ctx.createGain(); const peak = 0.55 * vol;
      const end = when + Math.max(0.08, dur);
      g.gain.setValueAtTime(0, when); g.gain.linearRampToValueAtTime(peak, when + 0.03);
      g.gain.setValueAtTime(peak, end); g.gain.linearRampToValueAtTime(0, end + 0.18);
      src.connect(g).connect(master); src.start(when); src.stop(end + 0.25);
    }
    function click(when, strong) {
      const o = ctx.createOscillator(), g = ctx.createGain();
      o.frequency.value = strong ? 1600 : 1100; g.gain.setValueAtTime(0.25, when); g.gain.exponentialRampToValueAtTime(0.001, when + 0.05);
      o.connect(g).connect(master); o.start(when); o.stop(when + 0.06);
    }
    function schedule() {
      const horizon = now() + 250 * rate;
      while (next < events.length && events[next].t < horizon) {
        const e = events[next++];
        if (e.t < offset - 1) continue;
        const when = startAt + (e.t - offset) / 1000 / rate;
        voice(e.pitch, Math.max(ctx.currentTime, when), e.d / 1000 / rate, audible(e.ch));
      }
      if (metro) {
        while (beatNext < beats.length && beats[beatNext].t < horizon) {
          const b = beats[beatNext++]; if (b.t >= offset) click(startAt + (b.t - offset) / 1000 / rate, b.strong);
        }
      }
      if (now() >= total) stop(true);
    }
    let beats = [], beatNext = 0;
    function makeBeats() {
      beats = [];
      const tm = tk.renderToTimemap({ includeMeasures: true });
      const mOn = new Set(tm.filter(e => e.measureOn).map(e => Math.round(e.tstamp)));
      let tempo = 120;
      for (let i = 0; i < tm.length; i++) {
        const e = tm[i]; if (e.tempo) tempo = e.tempo;
        const q0 = e.qstamp, q1 = tm[i + 1]?.qstamp ?? q0;
        for (let q = Math.ceil(q0 - 1e-6); q < q1 - 1e-6; q++) {
          const t = e.tstamp + (q - q0) * 60000 / tempo;
          beats.push({ t, strong: mOn.has(Math.round(t)) });
        }
      }
    }
    let lastFollow = 0;
    function follow(el) {      // keep the sounding system in view, like a page turner
      const sc = S.paper.closest('.pane-scroll'); if (!sc || performance.now() - lastFollow < 400) return;
      const r = el.getBoundingClientRect(), v = sc.getBoundingClientRect();
      if (r.bottom > v.bottom - 40 || r.top < v.top + 20) {
        lastFollow = performance.now();
        sc.scrollTo({ top: sc.scrollTop + r.top - v.top - v.height * 0.3, behavior: 'smooth' });
      }
    }
    function frame() {
      const t = now();
      const on = new Set();
      for (let i = Math.max(0, next - 64); i < events.length && events[i].t <= t; i++) if (events[i].t + events[i].d > t) on.add(events[i].id);
      for (const id of lit) if (!on.has(id)) S.paper.querySelector(`[id="${CSS.escape(id)}"]`)?.classList.remove('playing');
      let followed = false;
      for (const id of on) {
        let el = S.paper.querySelector(`[id="${CSS.escape(id)}"]`);
        if (!el && !followed) { const pg = tk.getPageWithElement(id); if (pg && pg !== S.page) { S.page = pg; showPage(); followed = true; el = S.paper.querySelector(`[id="${CSS.escape(id)}"]`); } }
        el?.classList.add('playing');
        if (el && !followed) { followed = true; follow(el); }
      }
      lit = on;
      bar();
      if (playing) raf = requestAnimationFrame(frame);
    }
    async function play(fromId) {
      if (!tk) return;
      prepare(); await audio();
      if (fromId) { const e = events.find(x => x.id === fromId) || events.find(x => x.t >= (tk.getTimesForElement?.(fromId)?.realTimeOnsetMilliseconds?.[0] ?? 0)); if (e) offset = e.t; }
      if (offset >= total) offset = 0;
      makeBeats();
      next = events.findIndex(e => e.t >= offset); if (next < 0) next = events.length;
      beatNext = beats.findIndex(b => b.t >= offset); if (beatNext < 0) beatNext = beats.length;
      startAt = ctx.currentTime + 0.05; playing = true;
      timer = setInterval(schedule, 40); schedule(); raf = requestAnimationFrame(frame); bar();
    }
    function pause() {
      if (!playing) return;
      offset = now(); playing = false; clearInterval(timer); cancelAnimationFrame(raf);
      master.gain.cancelScheduledValues(ctx.currentTime);
      const old = master; master = ctx.createGain(); master.gain.value = 0.9; master.connect(ctx.destination);
      old.gain.setValueAtTime(old.gain.value, ctx.currentTime); old.gain.linearRampToValueAtTime(0, ctx.currentTime + 0.08);
      setTimeout(() => old.disconnect(), 300);
      bar();
    }
    function stop(toStart) {
      pause(); if (toStart) offset = 0;
      for (const id of lit) S.paper.querySelector(`[id="${CSS.escape(id)}"]`)?.classList.remove('playing');
      lit = new Set(); bar();
    }
    function seek(ms) { const was = playing; pause(); offset = Math.max(0, Math.min(total, ms)); if (was) play(); else { bar(); } }
    function fmt(ms) { const s = Math.max(0, Math.round(ms / 1000 / rate)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`; }
    function bar() {
      const b = document.getElementById('player'); if (!b) return;
      document.getElementById('pl-play').textContent = playing ? '❚❚' : '▶';
      document.getElementById('pl-play').title = playing ? 'Пауза (пробел)' : 'Играть (пробел)';
      const pos = document.getElementById('pl-pos');
      if (document.activeElement !== pos) { pos.max = String(Math.round(total) || 1); pos.value = String(Math.round(now())); }
      document.getElementById('pl-time').textContent = `${fmt(now())} / ${fmt(total)}`;
      document.getElementById('pl-tempo').textContent = `${Math.round(rate * 100)}%`;
      const m = [...measures].reverse().find(x => x.t <= now() + 1);
      document.getElementById('pl-measure').textContent = m ? `такт ${measures.indexOf(m) + 1}` : '';
    }
    function renderMixer() {
      const box = document.getElementById('pl-mixer-list'); if (!box) return;
      box.replaceChildren();
      for (const [key, c] of Object.entries(channels)) {
        const row = document.createElement('div'); row.className = 'mix-row';
        const name = document.createElement('span'); name.className = 'mix-name'; name.textContent = c.name;
        const vol = document.createElement('input'); vol.type = 'range'; vol.min = '0'; vol.max = '1'; vol.step = '0.05'; vol.value = String(c.vol);
        vol.oninput = () => c.vol = Number(vol.value);
        const mute = document.createElement('button'); mute.className = 'mix-btn' + (c.mute ? ' on' : ''); mute.textContent = 'M'; mute.title = 'Выключить';
        mute.onclick = () => { c.mute = !c.mute; mute.classList.toggle('on', c.mute); };
        const solo = document.createElement('button'); solo.className = 'mix-btn solo' + (c.solo ? ' on' : ''); solo.textContent = 'S'; solo.title = 'Только эта партия';
        solo.onclick = () => { c.solo = !c.solo; solo.classList.toggle('on', c.solo); };
        row.append(name, mute, solo, vol); box.append(row);
      }
    }
    return {
      toggle(fromId) { playing ? pause() : play(fromId); },
      stop, seek, repaint() { if (playing) { lit = new Set(); } },
      invalidate() { const was = playing; if (was) pause(); events = null; channels = channels; if (tk) { prepare(); } },
      setRate(r) { const was = playing; if (was) pause(); rate = Math.min(2, Math.max(0.25, r)); if (was) play(); else bar(); },
      get rate() { return rate; },
      setMetro(v) { metro = v; },
      async setSound(name) { const was = playing; if (was) pause(); bankName = name; try { localStorage.setItem('dz-sound', name); } catch (e) { } await audio(); if (was) play(); },
      async preview(p) { try { await audio(); voice(midi(p), ctx.currentTime + 0.01, 0.35, 0.8); } catch (e) { } },
      get sound() { return bankName; },
    };
  })();

  /* the notehead (or rest glyph) nearest to a click, within a few pixels */
  function nearest(x, y) {
    let best = null, bd = 14;
    for (const g of S.paper.querySelectorAll('g.note, g.rest')) {
      const head = g.classList.contains('note') ? (g.querySelector('.notehead use, .notehead') || g.querySelector('use')) : g;
      if (!head) continue;
      const r = head.getBoundingClientRect();
      const dx = Math.max(r.left - x, 0, x - r.right), dy = Math.max(r.top - y, 0, y - r.bottom);
      const d = Math.hypot(dx, dy);
      if (d < bd) { bd = d; best = g; }
    }
    return best;
  }

  /* ---------- public ---------- */
  function openPitchEditor(id) {
    const el = [...S.doc.getElementsByTagName('note')].find(n => n.getAttribute('id') === id);
    const pitch = el && pitchOf(el);
    const g = el && mark(id);
    if (!pitch || !g) return;
    const measure = el.parentElement;
    const part = measure.parentElement.getAttribute('id');
    S.onPitchEdit?.({ id, pitch, editable: true, part_name: partNames()[part], measure: measure.getAttribute('number'), voice: txt(el, 'voice', '1') }, g);
  }
  window.DiezaScore = {
    async open({ job, source, paper, onPages, onDirty, onPitchEdit, pitchOnly, toast }) {
      Object.assign(S, { paper, onPages, onDirty, onPitchEdit, pitchOnly, toast: toast || (() => {}) });
      const r = await fetch(`/api/jobs/${job.id}/score?source=${encodeURIComponent(source)}`);
      if (!r.ok) throw Error('Не удалось получить ноты');
      const data = await r.json();
      Player.stop(true);
      Object.assign(S, { job, source, sha: data.sha256, page: 1, sel: null, undo: [], redo: [], dirty: false });
      S.doc = new DOMParser().parseFromString(data.musicxml, 'application/xml');
      if (S.doc.querySelector('parsererror')) throw Error('Ноты повреждены');
      idSeq = 0;
      // beams belong to the first note of a chord (older exports repeated them on every chord note)
      for (const n of S.doc.getElementsByTagName('note')) if (kid(n, 'chord')) kids(n, 'beam').forEach(b => b.remove());
      await render();
      paper.onclick = ev => {
        if (ev.target.closest('#lyric-input')) return;
        const g = nearest(ev.clientX, ev.clientY);
        if (!g) { select(null); return; }
        select(g.getAttribute('id'), false);
        const loc = locate(g.getAttribute('id')); const p = loc && pitchOf(loc.el); if (p) Player.preview(p);
      };
      paper.ondblclick = ev => {
        const g = nearest(ev.clientX, ev.clientY);
        if (g) openPitchEditor(g.getAttribute('id'));
      };
      onDirty?.(false);
      return { pages: S.pages, sha256: S.sha };
    },
    get active() { return !!S.doc; },
    close() { Player.stop(true); S.doc = null; S.sel = null; },
    page(n) { if (!S.doc) return; S.page = n; showPage(); },
    get pages() { return S.pages; },
    keydown,
    get dirty() { return S.dirty; },
    get selected() { return S.sel; },
    player: Player,
    async save() {
      const xml = new XMLSerializer().serializeToString(S.doc);
      const r = await fetch(`/api/jobs/${S.job.id}/edits/score`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ source: S.source, sha256: S.sha, musicxml: xml }),
      });
      const body = await r.json().catch(() => ({}));
      if (!r.ok) throw Error(typeof body.detail === 'string' ? body.detail : 'Не удалось сохранить правки');
      S.dirty = false; S.onDirty?.(false);
      return body;
    },
  };
})();
