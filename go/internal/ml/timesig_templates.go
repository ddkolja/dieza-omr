package ml

// Шрифтовые шаблоны цифр размера (timesig.py _templates/_score/_classify): .npz —
// обычный zip-архив из .npy-массивов bool, сохранённый np.savez(models/timesig-templates.npz,
// <Font>_<label>=mask, ...). Здесь — минимальный читатель .npy/.npz (без зависимости от
// numpy) и сопоставление по пересечению масок (IoU) после подгонки шаблона под высоту
// вырезанного глифа.

import (
	"archive/zip"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// parseNPY — минимальный разбор формата .npy (версия 1 и 2), только для bool-массивов
// (|b1), C-порядка, 2D. Этого достаточно для models/timesig-templates.npz.
func parseNPY(data []byte) (w, h int, pix []bool, err error) {
	if len(data) < 10 || string(data[0:6]) != "\x93NUMPY" {
		return 0, 0, nil, fmt.Errorf("не .npy файл (нет магической строки)")
	}
	major := data[6]
	var headerLen, hdrStart int
	if major == 1 {
		headerLen = int(data[8]) | int(data[9])<<8
		hdrStart = 10
	} else {
		if len(data) < 12 {
			return 0, 0, nil, fmt.Errorf(".npy файл слишком короткий")
		}
		headerLen = int(data[8]) | int(data[9])<<8 | int(data[10])<<16 | int(data[11])<<24
		hdrStart = 12
	}
	if hdrStart+headerLen > len(data) {
		return 0, 0, nil, fmt.Errorf(".npy заголовок длиннее файла")
	}
	header := string(data[hdrStart : hdrStart+headerLen])
	dataStart := hdrStart + headerLen

	descrRe := regexp.MustCompile(`'descr':\s*'([^']+)'`)
	shapeRe := regexp.MustCompile(`'shape':\s*\(([^)]*)\)`)
	fortranRe := regexp.MustCompile(`'fortran_order':\s*(True|False)`)
	dm := descrRe.FindStringSubmatch(header)
	sm := shapeRe.FindStringSubmatch(header)
	if dm == nil || sm == nil {
		return 0, 0, nil, fmt.Errorf("не удалось разобрать заголовок .npy: %s", header)
	}
	if dm[1] != "|b1" && dm[1] != "b1" {
		return 0, 0, nil, fmt.Errorf("неожиданный dtype .npy %q (ожидался bool)", dm[1])
	}
	if fm := fortranRe.FindStringSubmatch(header); fm != nil && fm[1] == "True" {
		return 0, 0, nil, fmt.Errorf("fortran_order=True не поддерживается")
	}
	var dims []int
	for _, p := range strings.Split(sm[1], ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, e := strconv.Atoi(p)
		if e != nil {
			return 0, 0, nil, e
		}
		dims = append(dims, n)
	}
	if len(dims) != 2 {
		return 0, 0, nil, fmt.Errorf("ожидался 2D массив, получена форма %v", dims)
	}
	h, w = dims[0], dims[1]
	need := w * h
	raw := data[dataStart:]
	if len(raw) < need {
		return 0, 0, nil, fmt.Errorf(".npy данных меньше, чем заявлено: %d < %d", len(raw), need)
	}
	pix = make([]bool, need)
	for i := 0; i < need; i++ {
		pix[i] = raw[i] != 0
	}
	return w, h, pix, nil
}

// loadNPZTemplates — читает .npz (zip из <Font>_<label>.npy) в map[label][]*GridB
// (timesig.py _templates: _T.setdefault(label, []).append(mask)).
func loadNPZTemplates(path string) (map[string][]*GridB, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	out := map[string][]*GridB{}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".npy") {
			continue
		}
		key := strings.TrimSuffix(f.Name, ".npy")
		parts := strings.SplitN(key, "_", 2)
		if len(parts) != 2 {
			continue
		}
		label := parts[1]
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		w, h, pix, err := parseNPY(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		out[label] = append(out[label], &GridB{W: w, H: h, Pix: pix})
	}
	return out, nil
}

var (
	timesigTemplatesOnce sync.Once
	timesigTemplatesVal  map[string][]*GridB
)

// timesigTemplatesPath — путь к шаблонам: переменная окружения; копия рядом с этим
// файлом пакета (go/internal/ml/data/timesig-templates.npz — работает независимо от
// текущей рабочей директории, в т.ч. в `go test`, который запускается из каталога
// пакета, а не из корня репозитория); рабочая директория (models/timesig-templates.npz,
// как models/dieza-unet-v3.onnx в segment.go/worker.go для боевого запуска из корня);
// либо рядом с исполняемым файлом.
func timesigTemplatesPath() string {
	if p := os.Getenv("OMR_TIMESIG_TEMPLATES"); p != "" {
		return p
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		alt := filepath.Join(filepath.Dir(thisFile), "data", "timesig-templates.npz")
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	const rel = "models/timesig-templates.npz"
	if _, err := os.Stat(rel); err == nil {
		return rel
	}
	if execPath, err := os.Executable(); err == nil {
		alt := filepath.Join(filepath.Dir(execPath), "..", "models", "timesig-templates.npz")
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	return rel
}

// timesigTemplates — ленивая загрузка шаблонов (как _templates() с кэшем в global _T).
// Если файл недоступен, возвращает пустую карту: чтение размера по цифрам просто не
// найдёт совпадений (score()==0 везде), остальной конвейер не падает.
func timesigTemplates() map[string][]*GridB {
	timesigTemplatesOnce.Do(func() {
		t, err := loadNPZTemplates(timesigTemplatesPath())
		if err != nil {
			timesigTemplatesVal = map[string][]*GridB{}
			return
		}
		timesigTemplatesVal = t
	})
	return timesigTemplatesVal
}

// resizeAreaBool — масштабирование bool-маски к (newW,newH) через площадное усреднение
// покрытия (box-фильтр с антиалиасингом, сепарабельно по осям), с порогом 0.5 на выходе.
// Приближение PIL Image.resize(..., BILINEAR) из _score: точное повторение C-резамплера
// Pillow здесь не воспроизводится (не нужно и не проверяемо в этом окружении без рабочего
// onnxruntime/сегментации — см. предыдущие задачи плана), но площадное усреднение даёт
// тот же общий эффект (антиалиасинг при сжатии/растяжении шаблона под высоту глифа).
func resizeAreaBool(src *GridB, newW, newH int) *GridB {
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	if src.W == 0 || src.H == 0 {
		return NewGridB(newW, newH)
	}
	tmp := make([]float64, newW*src.H)
	sx := float64(src.W) / float64(newW)
	for ox := 0; ox < newW; ox++ {
		a := float64(ox) * sx
		b := a + sx
		lo := int(math.Floor(a))
		hi := int(math.Ceil(b))
		if lo < 0 {
			lo = 0
		}
		if hi > src.W {
			hi = src.W
		}
		for y := 0; y < src.H; y++ {
			var sum, wsum float64
			for x := lo; x < hi; x++ {
				l := math.Max(a, float64(x))
				r := math.Min(b, float64(x+1))
				wgt := r - l
				if wgt <= 0 {
					continue
				}
				if src.At(y, x) {
					sum += wgt
				}
				wsum += wgt
			}
			if wsum > 0 {
				tmp[y*newW+ox] = sum / wsum
			}
		}
	}
	out := NewGridB(newW, newH)
	sy := float64(src.H) / float64(newH)
	for oy := 0; oy < newH; oy++ {
		a := float64(oy) * sy
		b := a + sy
		lo := int(math.Floor(a))
		hi := int(math.Ceil(b))
		if lo < 0 {
			lo = 0
		}
		if hi > src.H {
			hi = src.H
		}
		for x := 0; x < newW; x++ {
			var sum, wsum float64
			for y := lo; y < hi; y++ {
				l := math.Max(a, float64(y))
				r := math.Min(b, float64(y+1))
				wgt := r - l
				if wgt <= 0 {
					continue
				}
				sum += tmp[y*newW+x] * wgt
				wsum += wgt
			}
			val := 0.0
			if wsum > 0 {
				val = sum / wsum
			}
			out.Pix[oy*newW+x] = val > 0.5
		}
	}
	return out
}

// tsigScore — timesig.py _score(mask, tmpl): IoU маски и шаблона, подогнанного по высоте
// под mask и отцентрованного по ширине в общем холсте.
func tsigScore(mask, tmpl *GridB) float64 {
	h, w := mask.H, mask.W
	th, tw := tmpl.H, tmpl.W
	if th == 0 || h == 0 {
		return 0
	}
	sw := int(math.Round(float64(tw) * float64(h) / float64(th)))
	if sw < 1 {
		sw = 1
	}
	if !(0.5*float64(w) <= float64(sw) && float64(sw) <= 1.6*float64(w)) {
		return 0
	}
	t := resizeAreaBool(tmpl, sw, h)
	W := w
	if sw > W {
		W = sw
	}
	offA := (W - w) / 2
	offB := (W - sw) / 2
	inter, union := 0, 0
	for y := 0; y < h; y++ {
		row := make([]bool, W)
		for x := 0; x < w; x++ {
			if mask.At(y, x) {
				row[offA+x] = true
			}
		}
		for x := 0; x < sw; x++ {
			b := t.At(y, x)
			a := row[offB+x]
			if a || b {
				union++
			}
			if a && b {
				inter++
			}
		}
	}
	if union < 1 {
		union = 1
	}
	return float64(inter) / float64(union)
}

// tsigClassify — timesig.py _classify(mask, labels): лучший (ярлык, оценка) среди
// шаблонов всех шрифтов для перечисленных ярлыков; "" при отсутствии совпадения (> 0).
func tsigClassify(mask *GridB, labels []string) (string, float64) {
	tmpls := timesigTemplates()
	best, bestScore := "", 0.0
	for _, lab := range labels {
		for _, t := range tmpls[lab] {
			sc := tsigScore(mask, t)
			if sc > bestScore {
				best, bestScore = lab, sc
			}
		}
	}
	return best, bestScore
}
