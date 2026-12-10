package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// runHealthcheck probes a running instance; used by Docker/Kubernetes health
// checks and by scripts. Exits 0 when the app answers "ok".
func runHealthcheck(args []string) {
	fs, _, _, _ := cliFlags("healthcheck")
	port := fs.Int("port", 8080, "cổng cần kiểm tra")
	url := fs.String("url", "", "URL đầy đủ của /api/health (ghi đè -port)")
	fs.Parse(args)

	target := *url
	if target == "" {
		target = fmt.Sprintf("http://127.0.0.1:%d/api/health", *port)
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	ok := resp.StatusCode == http.StatusOK &&
		(bytes.Contains(body, []byte(`"status": "ok"`)) || bytes.Contains(body, []byte(`"status":"ok"`)))
	if !ok {
		fmt.Fprintf(os.Stderr, "healthcheck: HTTP %d\n%s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}
	fmt.Println("ok")
}
