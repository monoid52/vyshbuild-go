package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"
)

const MaxZip = 4 << 20

var ID = regexp.MustCompile(`^[a-z2-7]{26}$`)

type Submission struct {
	ID         string    `json:"id"`
	Student    string    `json:"student"`
	Assignment string    `json:"assignment"`
	Filename   string    `json:"filename"`
	CreatedAt  time.Time `json:"created_at"`
}

type Step struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type Report struct {
	ID      string `json:"submission_id"`
	Built   bool   `json:"built"`
	Success bool   `json:"success"`
	Steps   []Step `json:"steps"`
}

type Failure struct {
	Message    string      `json:"error"`
	Submission *Submission `json:"submission,omitempty"`
	Code       int         `json:"-"`
}

func (e *Failure) Error() string { return e.Message }

func Fail(code int, msg string) error { return &Failure{Code: code, Message: msg} }

func JSON(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(data)
}

type Handler func(http.ResponseWriter, *http.Request) error

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); id != "" && !ID.MatchString(id) {
		JSON(w, 400, Failure{Message: "Некорректный ID сдачи"})
		return
	}
	if err := h(w, r); err != nil {
		var f *Failure
		if !errors.As(err, &f) {
			log.Print(err)
			f = &Failure{Code: 500, Message: "Ошибка сервиса при обработке запроса"}
		}
		JSON(w, f.Code, f)
	}
}

func Limit(r io.Reader, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, n+1))
	if int64(len(b)) > n {
		return nil, Fail(413, "Превышен лимит размера данных")
	}
	return b, err
}

// Call keeps business failures distinct from transport failures and imposes
// a deadline even when a downstream service accepts a connection but stalls.
func Call(ctx context.Context, client *http.Client, service, method, url string, body io.Reader, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, Fail(503, service+": нет ответа от сервиса")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		f := Failure{}
		if json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&f) == nil && f.Message != "" {
			f.Code = resp.StatusCode
			return nil, &f
		}
		return nil, Fail(502, fmt.Sprintf("%s: неожиданный ответ HTTP %d", service, resp.StatusCode))
	}
	b, err := Limit(resp.Body, MaxZip)
	if err != nil {
		return nil, Fail(502, service+": не удалось прочитать ответ")
	}
	return b, nil
}

func Server(h http.Handler) *http.Server {
	return &http.Server{Addr: ":8080", Handler: h, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 20 * time.Second, WriteTimeout: 150 * time.Second, IdleTimeout: 30 * time.Second}
}

func Serve(h http.Handler) { log.Fatal(Server(h).ListenAndServe()) }

func DataDir() string {
	p := os.Getenv("DATA_DIR")
	if p == "" {
		p = "/data"
	}
	if err := os.MkdirAll(p, 0700); err != nil {
		log.Fatal(err)
	}
	return p
}
