// Command viewer_check — проверка просмотрщика нот (app/static/score.js) в настоящем headless Chrome на
// записанном выводе движка по «Сосне» (стр. 1–2). Без скриншотов: страница считает нужные величины в
// DOM/SVG и отдаёт JSON.
//
//	go run ./test/viewer_check            # exit 1 при FAIL
//
// Проверяет: нет гигантских линий тире Verovio через пустые такты; номера систем 6 и 10 (затакт — такт 1);
// шрифт ноты метронома (Leipzig/Bravura) загружен.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const harness = `<!doctype html><meta charset=utf-8>
<link rel=stylesheet href="/static/fonts.css"><link rel=stylesheet href="/static/ui.css">
<div id=paper class=paper style="width:1100px"></div><pre id=o>wait</pre>
<script>
const _f = window.fetch;
window.fetch = async (u, o) => String(u).includes('/score')
  ? { ok: true, json: async () => ({ sha256: 'x', musicxml: await (await _f('/s.xml')).text() }) }
  : _f(u, o);
</script>
<script src="/static/score.js"></script>
<script>const si2 = sys => [...sys.parentNode.querySelectorAll('g.system')].indexOf(sys) + 1;(async () => { try {
  const r = await DiezaScore.open({ job: { id: 1 }, source: 'engine', paper: document.getElementById('paper'), toast: () => {} });
  const out = { pages: r.pages, spans: [], numbers: [], heads: [], lone: 0, loneInfo: [] };
  for (let p = 1; p <= r.pages; p++) {
    DiezaScore.page(p);
    const svg = document.querySelector('#paper svg');
    for (const g of svg.querySelectorAll('g.syl.spanning')) out.spans.push(Math.round(g.getBBox().width));
    for (const t of svg.querySelectorAll('text.measure-number, g.mNum')) out.numbers.push(t.textContent.trim());
    // Дефис без слога по обе стороны в строке текста — звено цепочки тире через такты без текста.
    for (const sys of svg.querySelectorAll('g.system')) {
      const rows = new Map();
      sys.querySelectorAll('g.measure').forEach(m => m.querySelectorAll('g.staff').forEach((st, si) => {
        [...st.querySelectorAll('g.verse')].forEach((v, vi) => {
          const items = rows.get(si + ':' + vi) || rows.set(si + ':' + vi, []).get(si + ':' + vi);
          for (const el of v.querySelectorAll('g.syl tspan, g.syl rect')) items.push({ dash: el.tagName === 'rect', x: el.getBBox().x, t: el.textContent.trim() });
        });
      }));
      for (const items of rows.values()) {
        items.sort((a, b) => a.x - b.x);
        items.forEach((it, i) => {
          if (it.dash && !(i > 0 && !items[i - 1].dash) && !(i + 1 < items.length && !items[i + 1].dash)) {
            out.lone++;
            const left = items.slice(0, i).reverse().find(x => !x.dash), right = items.slice(i + 1).find(x => !x.dash);
            if (out.loneInfo.length < 400) out.loneInfo.push('стр' + p + ' сист' + (si2(sys)) + ' x=' + Math.round(it.x) + ' слева «' + (left?.t || '—') + '» справа «' + (right?.t || '—') + '»');
          }
        });
      }
    }
    if (p === 1) for (const t of svg.querySelectorAll('g.pgHead text')) {
      const txt = t.textContent.trim();
      if (txt) out.heads.push({ txt, h: Math.round(t.getBBox().height) });
    }
  }
  await document.fonts.load('720px Leipzig');
  out.leipzig = document.fonts.check('720px Leipzig');
  document.getElementById('o').textContent = JSON.stringify(out);
} catch (e) { document.getElementById('o').textContent = 'ERR ' + e.message; } })();</script>`

// Result — то, что страница отдаёт наружу.
type Result struct {
	Pages    int      `json:"pages"`
	Spans    []int    `json:"spans"`
	Numbers  []string `json:"numbers"`
	Leipzig  bool     `json:"leipzig"`
	Heads    []Head   `json:"heads"`
	Lone     int      `json:"lone"`
	LoneInfo []string `json:"loneInfo"`
}

// Head — строка шапки первой страницы и высота её текста в единицах SVG.
type Head struct {
	Txt string `json:"txt"`
	H   int    `json:"h"`
}

type finding struct {
	Name   string
	OK     bool
	Detail string
}

// maxDash — линия тире шире считается «через пустые такты» (нормальный дефис между слогами ≈ 100 единиц,
// баг давал ≈ 15000).
const maxDash = 2000

// chromePath ищет Chrome: переменная CHROME, затем типичные места.
func chromePath() string {
	for _, p := range []string{os.Getenv("CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chrome"} {
		if p == "" {
			continue
		}
		if filepath.IsAbs(p) {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		} else if full, err := exec.LookPath(p); err == nil {
			return full
		}
	}
	return ""
}

// run поднимает локальный сервер (статика + фикстура, transform правит score.js для «порчи»), открывает
// страницу в headless Chrome и разбирает JSON из <pre id=o>.
func run(staticDir, fixture string, transform func(string) string) (*Result, error) {
	chrome := chromePath()
	if chrome == "" {
		return nil, fmt.Errorf("Chrome не найден (задайте CHROME)")
	}
	xml, err := os.ReadFile(fixture)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/h.html", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, harness) })
	mux.HandleFunc("/s.xml", func(w http.ResponseWriter, r *http.Request) { w.Write(xml) })
	mux.HandleFunc("/static/score.js", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join(staticDir, "score.js"))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		s := string(b)
		if transform != nil {
			s = transform(s)
		}
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, s)
	})
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir(staticDir))))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	profile, err := os.MkdirTemp("", "viewer-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(profile)
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-first-run",
		"--user-data-dir="+profile, "--virtual-time-budget=40000", "--dump-dom",
		fmt.Sprintf("http://%s/h.html", ln.Addr()))
	// Страница грузит wasm асинхронно: иногда виртуальное время заканчивается раньше (в DOM остаётся
	// "wait") — повторяем запуск до трёх раз.
	var text string
	for attempt := 0; attempt < 3; attempt++ {
		var out bytes.Buffer
		c := exec.CommandContext(ctx, chrome, cmd.Args[1:]...)
		c.Stdout = &out
		if err := c.Run(); err != nil {
			return nil, fmt.Errorf("chrome: %w", err)
		}
		m := regexp.MustCompile(`(?s)<pre id="o">(.*?)</pre>`).FindStringSubmatch(out.String())
		if m == nil {
			return nil, fmt.Errorf("в DOM нет результата проверки")
		}
		text = strings.NewReplacer("&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(m[1])
		if text != "wait" {
			break
		}
	}
	if strings.HasPrefix(text, "ERR ") || text == "wait" {
		return nil, fmt.Errorf("страница: %s", text)
	}
	var res Result
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		return nil, fmt.Errorf("разбор результата %q: %w", text, err)
	}
	return &res, nil
}

func check(res *Result) []finding {
	var fs []finding
	add := func(name string, ok bool, format string, a ...any) {
		fs = append(fs, finding{name, ok, fmt.Sprintf(format, a...)})
	}
	wide := 0
	for _, w := range res.Spans {
		if w > maxDash {
			wide++
		}
	}
	add("нет линий тире через пустые такты", wide == 0, "линий шире %d: %d из %d", maxDash, wide, len(res.Spans))
	has := map[string]bool{}
	for _, n := range res.Numbers {
		has[n] = true
	}
	add("номера систем: затакт — такт 1 (6 и 10)", has["6"] && has["10"], "найдены номера %v", res.Numbers)
	add("шрифт ноты метронома загружен", res.Leipzig, "document.fonts.check(Leipzig) = %v", res.Leipzig)
	add("нет цепочек тире без слогов", res.Lone == 0, "дефисов без слога по обе стороны: %d %v", res.Lone, firstN(res.LoneInfo, 400))
	for _, h := range res.Heads { // проверка применима, только если в шапке есть оба автора «Сосны»
		if strings.Contains(h.Txt, "Танеев") || strings.Contains(h.Txt, "Лермонтов") {
			add("композитор и автор слов одного размера", sameAuthorSize(res.Heads), "шапка %v", res.Heads)
			break
		}
	}
	return fs
}

// sameAuthorSize: композитор и автор слов стоят в одной строке шапки и обязаны быть одного размера
// (движок отдаёт им разный font-size). Допуск 2% на округление.
func sameAuthorSize(heads []Head) bool {
	var music, text int
	for _, h := range heads {
		switch {
		case strings.Contains(h.Txt, "Танеев"):
			music = h.H
		case strings.Contains(h.Txt, "Лермонтов"):
			text = h.H
		}
	}
	if music == 0 || text == 0 {
		return false
	}
	d := music - text
	if d < 0 {
		d = -d
	}
	return d*50 <= max(music, text)
}

func failed(fs []finding) []string {
	var bad []string
	for _, f := range fs {
		if !f.OK {
			bad = append(bad, f.Name)
		}
	}
	return bad
}

func main() {
	static := filepath.Join("..", "app", "static")
	fixture := filepath.Join("test", "sosna_eval", "testdata", "sosna-engine.musicxml")
	if len(os.Args) > 1 {
		static = os.Args[1]
	}
	if x := os.Getenv("VIEWER_XML"); x != "" { // другой вывод движка, например выгрузка с прода
		fixture = x
	}
	res, err := run(static, fixture, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(2)
	}
	fs := check(res)
	for _, f := range fs {
		status := "OK  "
		if !f.OK {
			status = "FAIL"
		}
		fmt.Printf("%s %s — %s\n", status, f.Name, f.Detail)
	}
	if len(failed(fs)) > 0 {
		os.Exit(1)
	}
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
