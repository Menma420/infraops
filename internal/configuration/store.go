package configuration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/example/infraops/internal/patching"
)

type Store struct{ Dir string }

func (s Store) Save(r Record) error   { return (patching.Store{Dir: s.Dir}).SaveJSON(r.ID, r) }
func (s Store) Lock() (func(), error) { return (patching.Store{Dir: s.Dir}).Lock() }
func (s Store) History(node string) ([]Record, error) {
	out := []Record{}
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			return out, fmt.Errorf("audit symlink refused: %s", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			return out, err
		}
		var r Record
		if err = json.Unmarshal(data, &r); err != nil {
			return out, fmt.Errorf("audit %s: %w", e.Name(), err)
		}
		if node == "" || r.Node == node {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out, nil
}
