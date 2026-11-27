package evaluate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SetDiagnostic checks for source/reference filenames, not their validity or
// verification status. It always reports why no set-level metric was produced.
func SetDiagnostic(setPath string) string {
	originals, err := fileStems(filepath.Join(setPath, "scores"), ".pdf", ".png", ".jpg", ".jpeg")
	if err != nil {
		return err.Error()
	}
	if len(originals) == 0 {
		return "no score/reference pairs: scores has no PDF/PNG/JPG/JPEG files"
	}
	references, err := fileStems(filepath.Join(setPath, "ground_truth"), ".musicxml", ".xml")
	if err != nil {
		return err.Error()
	}
	for stem := range originals {
		if references[stem] {
			return "set recognition is not run; supply precomputed actual MusicXML and a verified reference: evaluate ACTUAL.musicxml REFERENCE.musicxml"
		}
	}
	return "no score/reference pairs: scores and ground_truth have no matching basenames"
}

func fileStems(dir string, extensions ...string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("no score/reference pairs: missing %s", dir)
	}
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		ext := filepath.Ext(entry.Name())
		for _, valid := range extensions {
			if strings.EqualFold(ext, valid) && len(entry.Name()) > len(ext) {
				result[strings.TrimSuffix(entry.Name(), ext)] = true
				break
			}
		}
	}
	return result, nil
}
