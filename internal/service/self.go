package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const mikoReleaseAPI = "https://api.github.com/repos/wangyuyan666/Miko/releases/latest"

// SelfUpdateMiko checks GitHub Releases for wangyuyan666/Miko and replaces the current executable if newer.
func SelfUpdateMiko(ctx context.Context, currentVersion, proxyURL string) (string, bool, error) {
	data, err := fetchWithFallback(ctx, mikoReleaseAPI, proxyURL)
	if err != nil {
		return "", false, fmt.Errorf("check latest miko release: %w", err)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &rel); err != nil {
		return "", false, fmt.Errorf("parse miko release metadata: %w", err)
	}
	if rel.TagName == "" {
		return "", false, fmt.Errorf("no release tag found on GitHub yet")
	}
	if strings.TrimPrefix(rel.TagName, "v") == strings.TrimPrefix(currentVersion, "v") {
		return rel.TagName, false, nil
	}

	wantAsset := fmt.Sprintf("miko_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		wantAsset = fmt.Sprintf("miko_%s_%s.zip", runtime.GOOS, runtime.GOARCH)
	}
	var downloadURL string
	for _, a := range rel.Assets {
		if a.Name == wantAsset {
			downloadURL = a.BrowserDownloadURL
			break
		}
	}
	if downloadURL == "" {
		return "", false, fmt.Errorf("release %s does not contain asset %s", rel.TagName, wantAsset)
	}

	fmt.Printf("Downloading %s (%s)...\n", wantAsset, rel.TagName)
	archiveBytes, err := fetchWithFallback(ctx, downloadURL, proxyURL)
	if err != nil {
		return "", false, fmt.Errorf("download %s: %w", wantAsset, err)
	}

	var binBytes []byte
	if runtime.GOOS == "windows" {
		binBytes, err = extractExeFromZip(archiveBytes)
	} else {
		binBytes, err = extractFileFromTarGz(archiveBytes, "miko")
	}
	if err != nil {
		return "", false, err
	}

	execPath, err := os.Executable()
	if err != nil {
		return "", false, fmt.Errorf("locate current executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}

	tmpFile, err := os.CreateTemp("", "miko-self-update-*")
	if err != nil {
		return "", false, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(binBytes); err != nil {
		_ = tmpFile.Close()
		return "", false, err
	}
	_ = tmpFile.Close()
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", false, err
	}

	if err := installFileWithSudoFallback(tmpPath, execPath, 0o755); err != nil {
		return "", false, fmt.Errorf("replace %s: %w", execPath, err)
	}
	return rel.TagName, true, nil
}

// RemoveDirWithSudoFallback removes dir, falling back to sudo rm -rf if root-owned files exist inside.
func RemoveDirWithSudoFallback(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("failed to remove %s (some files may be in use; close running processes and retry)", dir)
	}
	fmt.Printf("Elevated permission required to remove %s (running sudo)...\n", dir)
	return runCmd(true, "rm", "-rf", dir)
}

// UninstallMikoBinary removes the currently running miko executable.
func UninstallMikoBinary() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	if runtime.GOOS == "windows" {
		// Schedule self-deletion after process exits since Windows locks running .exe files.
		_ = runCmd(false, "cmd", "/C", "start", "/B", "cmd", "/C", fmt.Sprintf(`ping 127.0.0.1 -n 2 > nul & del /F /Q "%s" "%s.old"`, execPath, execPath))
		return execPath, nil
	}
	if err := os.Remove(execPath); err != nil {
		fmt.Printf("Elevated permission required to remove %s (running sudo)...\n", execPath)
		if err2 := runCmd(true, "rm", "-f", execPath); err2 != nil {
			return "", fmt.Errorf("remove %s: %w", execPath, err2)
		}
	}
	return execPath, nil
}

func extractFileFromTarGz(data []byte, targetBase string) ([]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("open gzip stream: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar entry: %w", err)
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == targetBase {
			return io.ReadAll(io.LimitReader(tr, 100<<20))
		}
	}
	return nil, fmt.Errorf("file %q not found inside archive", targetBase)
}
