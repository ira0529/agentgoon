// Command agent is a small demonstration agentgoon client.
// It connects outbound to the configured controller and executes commands
// in a shell. Each command runs in its own request so results stay aligned.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const defaultServer = "http://10.152.108.26:9444"

type task struct {
	ID       string `json:"id"`
	Command  string `json:"command"`
	TimeoutS int    `json:"timeout_s,omitempty"`
}

type result struct {
	ID          string `json:"id"`
	Host        string `json:"host"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Output      string `json:"output"`
	ExitCode    int    `json:"exit_code"`
	Error       string `json:"error,omitempty"`
	CompletedAt string `json:"completed_at"`
}

func main() {
	server := flag.String("server", defaultServer, "controller base URL")
	pollS := flag.Int("poll", 3, "seconds between task polls")
	taskTimeoutS := flag.Int("task-timeout", 60, "seconds per command")
	maxOutput := flag.Int("max-output", 256*1024, "max captured bytes per stream")
	flag.Parse()

	if *pollS < 1 {
		*pollS = 1
	}
	if *taskTimeoutS < 1 {
		*taskTimeoutS = 1
	}
	base := strings.TrimRight(*server, "/")
	client := &http.Client{Timeout: 30 * time.Second}

	for {
		t, ok := pollTask(client, base)
		if !ok {
			time.Sleep(time.Duration(*pollS) * time.Second)
			continue
		}
		if t.ID == "" {
			time.Sleep(time.Duration(*pollS) * time.Second)
			continue
		}
		timeout := time.Duration(t.TimeoutS) * time.Second
		if timeout <= 0 {
			timeout = time.Duration(*taskTimeoutS) * time.Second
		}
		r := runTask(t, timeout, *maxOutput)
		if err := postResult(client, base, r); err != nil {
			fmt.Fprintf(os.Stderr, "post result failed: %v\n", err)
			time.Sleep(time.Duration(*pollS) * time.Second)
		}
	}
}

func pollTask(client *http.Client, base string) (task, bool) {
	var t task
	resp, err := client.Get(base + "/api/task")
	if err != nil {
		return t, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return t, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return t, false
	}
	if err := json.Unmarshal(body, &t); err != nil {
		return t, false
	}
	return t, true
}

func postResult(client *http.Client, base string, r result) error {
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/result", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("controller returned %s", resp.Status)
	}
	return nil
}

func runTask(t task, timeout time.Duration, maxOutput int) result {
	host, _ := os.Hostname()
	r := result{
		ID:          t.ID,
		Host:        host,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CompletedAt: time.Now().UTC().Format(time.RFC3339),
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	shell := "/bin/sh"
	if _, err := os.Stat(shell); err != nil {
		shell = "sh"
	}
	cmd := exec.CommandContext(ctx, shell, "-c", t.Command)
	// A new process group lets cancellation terminate children as well.
	setProcessGroup(cmd)

	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &out, remaining: maxOutput}
	cmd.Stderr = &limitedWriter{buf: &out, remaining: maxOutput}
	err := cmd.Run()

	if ctx.Err() == context.DeadlineExceeded {
		r.Error = "command timed out"
		r.ExitCode = 124
	} else if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			r.ExitCode = exitErr.ExitCode()
		} else {
			r.Error = err.Error()
			r.ExitCode = 1
		}
	}
	r.Output = out.String()
	return r
}

type limitedWriter struct {
	buf       *bytes.Buffer
	remaining int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		return len(p), nil
	}
	n := len(p)
	if n > w.remaining {
		n = w.remaining
	}
	_, _ = w.buf.Write(p[:n])
	w.remaining -= n
	return len(p), nil
}

// Keep net imported on every supported platform and make the intended
// dependency explicit for static cross builds.
var _ = net.IPv4len

func init() {
	// Match the writer type used by bufio in the server package only in tests.
	_ = bufio.ErrInvalidUnreadByte
}
