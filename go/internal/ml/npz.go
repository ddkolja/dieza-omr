package ml

// Перенос dieza_ml/lyrics.py:_match_dynamic — читает models/dynamics-templates.npz через тот
// же минимальный .npy/.npz разбор, что уже есть в timesig_templates.go (parseNPY), но без
// префикса "<Font>_" в имени записи — здесь ключ .npz-записи ("p", "pp", "mf", "sfz", ...) это
// прямо имя динамики для <dynamics><NAME/></dynamics> в MusicXML.

import (
	"archive/zip"
	"io"
	"strings"
)

// loadDynamicsTemplates — dict(np.load(models/dynamics-templates.npz)) эквивалент: имя
// записи (без .npy) -> маска. Отсутствующий/битый файл -> (nil, false), без ошибки (та же
// политика no-op, что и для словарей lyrics_lex.go, когда ресурс не скопирован на эту машину).
func loadDynamicsTemplates(path string) (map[string]*GridB, bool) {
	if path == "" {
		return nil, false
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out := map[string]*GridB{}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".npy") {
			continue
		}
		name := strings.TrimSuffix(f.Name, ".npy")
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			continue
		}
		w, h, pix, err := parseNPY(data)
		if err != nil {
			continue
		}
		out[name] = &GridB{W: w, H: h, Pix: pix}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}
