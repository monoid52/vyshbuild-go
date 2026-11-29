package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestUnsafeEntriesAreRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{"../outside.go", 0600},
		{"/absolute/main.go", 0600},
		{`cmd\main.go`, 0600},
		{"link", os.ModeSymlink | 0777},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data bytes.Buffer
			writer := zip.NewWriter(&data)
			header := &zip.FileHeader{Name: tc.name}
			header.SetMode(tc.mode)
			if _, err := writer.CreateHeader(header); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := unpack(data.Bytes(), t.TempDir()); err == nil {
				t.Fatal("accepted an unsafe ZIP entry")
			}
		})
	}
}

func TestVyshkatEntrypoint(t *testing.T) {
	data, err := os.ReadFile("../../examples/vyshkat-go.zip")
	if err != nil {
		t.Fatal(err)
	}
	root, err := unpack(data, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(root) != "vyshkat-go" {
		t.Fatalf("unexpected project root %s", root)
	}
	name, err := module(root)
	if err != nil || name != "github.com/monoid52/vyshkat-go" {
		t.Fatalf("module: %q, %v", name, err)
	}
	cmd, err := entrypoint(root)
	if err != nil || cmd != "./cmd/vyshkat" {
		t.Fatalf("entrypoint: %q, %v", cmd, err)
	}
}
