// checker runs only inside a disposable container. It reads one ZIP on stdin
// and emits one report on stdout; it never runs the submitted binary or tests.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/monoid52/vyshbuild-go/internal/api"
	"golang.org/x/mod/modfile"
)

type boundedLog struct{ strings.Builder }

func (b *boundedLog) Write(p []byte) (int, error) {
	if left := 8192 - b.Len(); left > 0 {
		b.Builder.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}

func goCommand(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var output boundedLog
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	text := strings.TrimSpace(strings.ToValidUTF8(output.String(), "�"))
	if err != nil {
		if ctx.Err() != nil {
			return "", errors.New("превышен лимит времени проверки")
		}
		if text == "" {
			text = err.Error()
		}
		return "", errors.New(text)
	}
	return text, nil
}

func module(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if os.IsNotExist(err) {
		return "", errors.New("в корне проекта нет go.mod")
	}
	if err != nil {
		return "", err
	}
	mod, err := modfile.Parse("go.mod", raw, nil)
	if err != nil {
		return "", err
	}
	if mod.Module == nil {
		return "", errors.New("нет директивы module")
	}
	found := false
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")) {
			return fs.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("нет нетестовых .go-файлов")
	}
	return mod.Module.Mod.Path, nil
}

func entrypoint(root string) (string, error) {
	dirs := []string{"."}
	cmds, err := os.ReadDir(filepath.Join(root, "cmd"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	for _, d := range cmds {
		if d.IsDir() {
			dirs = append(dirs, "./cmd/"+d.Name())
		}
	}
	for _, dir := range dirs {
		d := filepath.Join(root, dir)
		files, err := os.ReadDir(d)
		if err != nil {
			return "", err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
				continue
			}
			match, err := build.Default.MatchFile(d, f.Name())
			if err != nil {
				return "", err
			}
			if !match {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(d, f.Name()), nil, parser.SkipObjectResolution)
			if err != nil {
				return "", err
			}
			if file.Name.Name != "main" {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Name.Name == "main" && fn.Recv == nil && fn.Type.Params.NumFields() == 0 && fn.Type.Results.NumFields() == 0 && fn.Type.TypeParams.NumFields() == 0 {
					return dir, nil
				}
			}
		}
	}
	return "", errors.New("нет func main() в пакете main в корне или cmd/<имя>")
}

func check(ctx context.Context, data []byte, work string) api.Report {
	var report api.Report
	for _, name := range []string{"archive", "module", "entrypoint", "build", "vet"} {
		report.Steps = append(report.Steps, api.Step{Name: name, Status: "skipped"})
	}
	step := func(i int, detail string, err error) bool {
		s := &report.Steps[i]
		if err != nil {
			s.Status = "failed"
			detail = strings.ReplaceAll(err.Error(), work+"/", "")
			s.Detail = detail[:min(len(detail), 8192)]
			return false
		}
		s.Status = "passed"
		s.Detail = detail
		return true
	}
	root, err := unpack(data, work)
	if !step(0, "ZIP распакован", err) {
		return report
	}
	name, err := module(root)
	if !step(1, name, err) {
		return report
	}
	target, err := entrypoint(root)
	if !step(2, target, err) {
		return report
	}
	_, err = goCommand(ctx, root, "build", "-mod=vendor", "-buildvcs=false", "-o", "/tmp/student-bin", target)
	report.Built = step(3, "go build "+target, err)
	if !report.Built {
		return report
	}
	_, err = goCommand(ctx, root, "vet", "-mod=vendor", "-buildvcs=false", "./...")
	report.Success = step(4, "go vet ./...", err)
	return report
}

func main() {
	// Independent watchdog also terminates the container if its launcher dies.
	time.AfterFunc(100*time.Second, func() { os.Exit(124) })
	ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	defer cancel()
	data, err := api.Limit(os.Stdin, api.MaxZip)
	if err != nil {
		log.Fatal(err)
	}
	work, err := os.MkdirTemp("", "project-")
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(check(ctx, data, work)); err != nil {
		log.Fatal(fmt.Errorf("write report: %w", err))
	}
}
