package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/monoid52/vyshbuild-go/internal/api"
)

type analyzer struct {
	dir      string
	slot     chan struct{}
	launcher *http.Client
}

func (a *analyzer) report(id string) (*api.Report, error) {
	b, err := os.ReadFile(filepath.Join(a.dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var report api.Report
	err = json.Unmarshal(b, &report)
	return &report, err
}

func (a *analyzer) get(w http.ResponseWriter, r *http.Request) error {
	rep, err := a.report(r.PathValue("id"))
	if err != nil {
		return err
	}
	if rep == nil {
		return api.Fail(404, "Готового отчёта нет")
	}
	api.JSON(w, 200, rep)
	return nil
}

func (a *analyzer) run(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	acquired := false
	select {
	case a.slot <- struct{}{}:
		acquired = true
		defer func() { <-a.slot }()
	default:
	}
	// Check after acquiring the slot so a completed retry cannot race a
	// second build. Cached reports can still be served while another job runs.
	if rep, err := a.report(id); err != nil {
		return err
	} else if rep != nil {
		api.JSON(w, 200, rep)
		return nil
	}
	if !acquired {
		return api.Fail(429, "Сборщик занят, повторите анализ позже")
	}
	artifact, err := api.Call(r.Context(), http.DefaultClient, "Store", "GET", "http://store:8080/artifacts/"+id, nil, 8*time.Second)
	if err != nil {
		return err
	}
	b, err := api.Call(r.Context(), a.launcher, "Sandbox", "POST", "http://launcher/build", bytes.NewReader(artifact), 115*time.Second)
	if err != nil {
		return err
	}
	var rep api.Report
	if err = json.Unmarshal(b, &rep); err != nil {
		return err
	}
	rep.ID = id
	// There is only one writer. Readers never see a partial report.
	b, err = json.Marshal(rep)
	if err != nil {
		return err
	}
	path := filepath.Join(a.dir, id+".json")
	if err = os.WriteFile(path+".tmp", b, 0600); err != nil {
		return err
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return err
	}
	api.JSON(w, 200, rep)
	return nil
}

type row struct {
	api.Submission
	Status  string `json:"status"`
	Built   *bool  `json:"built"`
	Success *bool  `json:"success"`
}

func (a *analyzer) summary(w http.ResponseWriter, r *http.Request) error {
	b, err := api.Call(r.Context(), http.DefaultClient, "Store", "GET", "http://store:8080/assignments/"+url.PathEscape(r.PathValue("assignment"))+"/submissions", nil, 8*time.Second)
	if err != nil {
		return err
	}
	var subs []api.Submission
	if err = json.Unmarshal(b, &subs); err != nil {
		return err
	}
	rows := make([]row, 0, len(subs))
	for _, sub := range subs {
		item := row{Submission: sub, Status: "pending"}
		rep, err := a.report(sub.ID)
		if err != nil {
			return err
		}
		if rep != nil {
			item.Built = &rep.Built
			item.Success = &rep.Success
			item.Status = "failed"
			if rep.Success {
				item.Status = "passed"
			}
		}
		rows = append(rows, item)
	}
	api.JSON(w, 200, rows)
	return nil
}

func main() {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", "/run/build/launcher.sock")
	}}
	a := analyzer{dir: api.DataDir(), slot: make(chan struct{}, 1), launcher: &http.Client{Transport: tr}}
	m := http.NewServeMux()
	m.Handle("GET /reports/{id}", api.Handler(a.get))
	m.Handle("POST /reports/{id}", api.Handler(a.run))
	m.Handle("GET /assignments/{assignment}/reports", api.Handler(a.summary))
	api.Serve(m)
}
