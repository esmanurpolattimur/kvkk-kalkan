package bench

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// LoadPredictions reads another tool's predictions, one JSON object per
// line: {"id":"e001","bulgular":[{"tur":"KISI","bas":10,"son":22}]}.
// Offsets are UTF-8 byte offsets into the example text.
func LoadPredictions(path string) (map[string][]detect.Finding, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string][]detect.Finding{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for n := 1; sc.Scan(); n++ {
		var row struct {
			ID       string `json:"id"`
			Bulgular []struct {
				Tur      string `json:"tur"`
				Bas, Son int
			} `json:"bulgular"`
		}
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		if _, dup := out[row.ID]; dup {
			return nil, fmt.Errorf("%s:%d: %s iki kez var", path, n, row.ID)
		}
		out[row.ID] = []detect.Finding{}
		for _, b := range row.Bulgular {
			k := detect.Kind(b.Tur)
			if !validKind(k) || b.Bas < 0 || b.Son <= b.Bas {
				return nil, fmt.Errorf("%s:%d: geçersiz bulgu %+v", path, n, b)
			}
			out[row.ID] = append(out[row.ID], detect.Finding{Kind: k, Start: b.Bas, End: b.Son})
		}
	}
	return out, sc.Err()
}
