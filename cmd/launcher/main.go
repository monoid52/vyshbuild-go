// The launcher is the only service with Docker access. The socket protocol
// accepts ZIP bytes, never image names, paths, flags or command lines.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/monoid52/vyshbuild-go/internal/api"
)

func main() {
	const sock = "/run/build/launcher.sock"
	if err := os.Remove(sock); err != nil && !os.IsNotExist(err) {
		log.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		log.Fatal(err)
	}
	if err = os.Chmod(sock, 0666); err != nil {
		log.Fatal(err)
	}
	slot := make(chan struct{}, 1)
	m := http.NewServeMux()
	m.Handle("POST /build", api.Handler(func(w http.ResponseWriter, r *http.Request) error {
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			return api.Fail(429, "Сборщик занят")
		}
		data, err := api.Limit(r.Body, api.MaxZip)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 108*time.Second)
		defer cancel()
		name := "vyshbuild-job-" + rand.Text()
		cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "--pull=never", "--name", name,
			"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
			"--user=65532:65532", "--cpus=0.8", "--memory=640m", "--memory-swap=640m",
			"--pids-limit=96", "--ulimit", "nofile=256:256", "--log-driver=none",
			"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=384m,mode=1777",
			"--entrypoint=/app/checker", "vyshbuild-sandbox:local")
		cmd.Stdin = bytes.NewReader(data)
		// Only our checker writes stdout; compiler diagnostics are capped by it.
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = os.Stderr
		if err = cmd.Run(); err != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
			defer stop()
			_ = exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
			log.Printf("sandbox: %v", err)
			return api.Fail(503, "Песочница не завершила проверку (сбой или лимит ресурсов)")
		}
		w.Header().Set("Content-Type", "application/json")
		_, err = w.Write(out.Bytes())
		return err
	}))
	log.Fatal(api.Server(m).Serve(l))
}
