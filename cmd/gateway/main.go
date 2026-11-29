package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/monoid52/vyshbuild-go/internal/api"
)

const analyze = "http://analyze:8080"

var assignmentID = regexp.MustCompile(`^[\pL\pN_-]{1,64}$`)

func submit(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, api.MaxZip+64<<10)
	if err := r.ParseMultipartForm(api.MaxZip + 64<<10); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return api.Fail(413, "Архив превышает 4 МиБ")
		}
		return api.Fail(400, "Ожидается multipart/form-data: student, assignment, file")
	}
	defer r.MultipartForm.RemoveAll()
	student, assignment := strings.TrimSpace(r.PostFormValue("student")), strings.TrimSpace(r.PostFormValue("assignment"))
	if student == "" || len(student) > 256 || !assignmentID.MatchString(assignment) {
		return api.Fail(400, "Укажите студента и задание (до 64 букв, цифр, дефисов или подчёркиваний в ID задания)")
	}
	f, h, err := r.FormFile("file")
	if err != nil {
		return api.Fail(400, "Прикрепите ZIP в поле file")
	}
	defer f.Close()
	b, err := api.Limit(f, api.MaxZip)
	if err != nil {
		return err
	}
	params := url.Values{"student": {student}, "assignment": {assignment}, "filename": {h.Filename}}
	meta, err := api.Call(r.Context(), http.DefaultClient, "Store", "POST", "http://store:8080/artifacts?"+params.Encode(), bytes.NewReader(b), 8*time.Second)
	if err != nil {
		return err
	}
	var sub api.Submission
	if err = json.Unmarshal(meta, &sub); err != nil {
		return err
	}
	report, err := api.Call(r.Context(), http.DefaultClient, "Analyze", "POST", analyze+"/reports/"+sub.ID, nil, 128*time.Second)
	if err != nil {
		var failure *api.Failure
		if errors.As(err, &failure) {
			failure.Submission = &sub
			failure.Message = "Архив сохранён. " + failure.Message
		}
		return err
	}
	api.JSON(w, 201, map[string]any{"submission": sub, "report": json.RawMessage(report)})
	return nil
}

func relay(method string, path func(*http.Request) string, timeout time.Duration) api.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		b, err := api.Call(r.Context(), http.DefaultClient, "Analyze", method, analyze+path(r), nil, timeout)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, err = w.Write(b)
		return err
	}
}

func main() {
	m := http.NewServeMux()
	// Bound concurrent multipart buffers before reading request bodies.
	admissions := make(chan struct{}, 2)
	m.Handle("POST /submissions", api.Handler(func(w http.ResponseWriter, r *http.Request) error {
		select {
		case admissions <- struct{}{}:
			defer func() { <-admissions }()
		default:
			return api.Fail(429, "Демо занято, повторите отправку позже")
		}
		return submit(w, r)
	}))
	reportPath := func(r *http.Request) string { return "/reports/" + r.PathValue("id") }
	m.Handle("POST /submissions/{id}/analyze", relay("POST", reportPath, 128*time.Second))
	m.Handle("GET /reports/{id}", relay("GET", reportPath, 8*time.Second))
	m.Handle("GET /assignments/{assignment}/reports", relay("GET", func(r *http.Request) string {
		return "/assignments/" + url.PathEscape(r.PathValue("assignment")) + "/reports"
	}, 12*time.Second))
	m.Handle("GET /examples/", http.StripPrefix("/examples/", http.FileServerFS(os.DirFS("examples"))))
	m.Handle("GET /", http.FileServerFS(os.DirFS("web")))
	api.Serve(m)
}
