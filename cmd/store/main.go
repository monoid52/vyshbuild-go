package main

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/monoid52/vyshbuild-go/internal/api"
)

type store struct {
	dir string
	mu  sync.Mutex
}

func (s *store) save(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	sub := api.Submission{ID: strings.ToLower(rand.Text()), Student: q.Get("student"),
		Assignment: q.Get("assignment"), Filename: q.Get("filename"), CreatedAt: time.Now().UTC()}
	for _, v := range []string{sub.Student, sub.Assignment, sub.Filename} {
		if strings.TrimSpace(v) == "" || !utf8.ValidString(v) || len(v) > 256 {
			return api.Fail(400, "Студент, задание и имя файла обязательны (до 256 байт)")
		}
	}
	b, err := api.Limit(r.Body, api.MaxZip)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var used int64
	for _, e := range entries {
		if !api.ID.MatchString(e.Name()) {
			continue
		}
		fi, err := os.Stat(filepath.Join(s.dir, e.Name(), "artifact.zip"))
		if err != nil {
			return err
		}
		used += fi.Size()
	}
	if len(entries) >= 1500 || used+int64(len(b)) > 256<<20 {
		return api.Fail(507, "Хранилище демо заполнено")
	}
	// Publish the submission and its artifact together, or neither.
	tmp, err := os.MkdirTemp(s.dir, ".upload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	meta, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "submission.json"), meta, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "artifact.zip"), b, 0600); err != nil {
		return err
	}
	if err = os.Rename(tmp, filepath.Join(s.dir, sub.ID)); err != nil {
		return err
	}
	api.JSON(w, 201, sub)
	return nil
}

func (s *store) file(w http.ResponseWriter, r *http.Request) error {
	f, err := os.Open(filepath.Join(s.dir, r.PathValue("id"), "artifact.zip"))
	if os.IsNotExist(err) {
		return api.Fail(404, "Артефакт не найден")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/zip")
	_, err = io.Copy(w, f)
	return err
}

func (s *store) list(w http.ResponseWriter, r *http.Request) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	subs := []api.Submission{}
	for _, e := range entries {
		if !api.ID.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, e.Name(), "submission.json"))
		if err != nil {
			return err
		}
		var sub api.Submission
		if err = json.Unmarshal(b, &sub); err != nil {
			return err
		}
		if sub.Assignment == r.PathValue("assignment") {
			subs = append(subs, sub)
		}
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].CreatedAt.After(subs[j].CreatedAt) })
	api.JSON(w, 200, subs)
	return nil
}

func main() {
	s := store{dir: api.DataDir()}
	m := http.NewServeMux()
	m.Handle("POST /artifacts", api.Handler(s.save))
	m.Handle("GET /artifacts/{id}", api.Handler(s.file))
	m.Handle("GET /assignments/{assignment}/submissions", api.Handler(s.list))
	api.Serve(m)
}
