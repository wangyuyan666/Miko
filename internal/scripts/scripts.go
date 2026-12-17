package scripts

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/wangyuyan666/Miko/internal/config"
)

//go:embed raycast/*.sh
var raycastFS embed.FS

// ExportRaycast extracts the embedded Raycast / Tinycast script commands into <dataDir>/scripts/.
func ExportRaycast(dataDir string) (string, []string, error) {
	outDir := filepath.Join(config.ExpandPath(dataDir), "scripts")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("create scripts dir %s: %w", outDir, err)
	}

	entries, err := fs.ReadDir(raycastFS, "raycast")
	if err != nil {
		return "", nil, err
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := raycastFS.ReadFile("raycast/" + e.Name())
		if err != nil {
			return "", nil, err
		}
		dst := filepath.Join(outDir, e.Name())
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			return "", nil, fmt.Errorf("write %s: %w", dst, err)
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)
	return outDir, files, nil
}
