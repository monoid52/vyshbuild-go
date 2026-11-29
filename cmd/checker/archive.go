package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Extract only regular files and directories into a private, initially empty
// directory. Enforce the budget on actual bytes as well as ZIP metadata.
func unpack(data []byte, dst string) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("не удалось открыть ZIP: %w", err)
	}
	if len(z.File) == 0 || len(z.File) > 1000 {
		return "", fmt.Errorf("ожидалось от 1 до 1000 записей в ZIP")
	}
	var remaining int64 = 16 << 20
	for _, entry := range z.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || len(name) > 512 || strings.ContainsAny(name, "\\:\x00") {
			return "", fmt.Errorf("недопустимый путь: %.100q", name)
		}
		path := filepath.Join(dst, filepath.FromSlash(name))
		if entry.FileInfo().IsDir() {
			if err = os.MkdirAll(path, 0700); err != nil {
				return "", err
			}
			continue
		}
		if !entry.Mode().IsRegular() {
			return "", fmt.Errorf("ожидался обычный файл: %.100q", name)
		}
		if entry.UncompressedSize64 > uint64(remaining) {
			return "", fmt.Errorf("распакованный проект превышает 16 МиБ")
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
		n, err := copyEntry(entry, path, remaining)
		if err != nil {
			return "", err
		}
		remaining -= n
	}
	entries, err := os.ReadDir(dst)
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(dst, entries[0].Name()), nil
	}
	return dst, nil
}

func copyEntry(entry *zip.File, path string, remaining int64) (int64, error) {
	src, err := entry.Open()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	n, err := io.Copy(out, io.LimitReader(src, remaining+1))
	if err == nil && n > remaining {
		return 0, fmt.Errorf("распакованный проект превышает 16 МиБ")
	}
	return n, err
}
