// Command server is a small demonstration agentgoon controller.
//
// HTTP endpoints:
//
//	GET  /api/task   -- an agent polls this for the next queued command
//	POST /api/result -- an agent posts command output
//	GET  /api/status -- queue and waiting-result counts
//
// The terminal UI queues commands from stdin and prints results as they arrive.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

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

type controller struct {
	mu      sync.Mutex
	queue   []task
	waiting []result
	seq     atomic.Uint64
}

func (c *controller) enqueue(command string, timeoutS int) task {
	c.seq.Add(1)
	t := task{
		ID:       fmt.Sprintf("t%d", c.seq.Load()),
		Command:  command,
		TimeoutS: timeoutS,
	}
	c.mu.Lock()
	c.queue = append(c.queue, t)
	c.mu.Unlock()
	return t
}

func (c *controller) next() (task, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) == 0 {
		return task{}, false
	}
	t := c.queue[0]
	c.queue = c.queue[1:]
	return t, true
}

func (c *controller) submit(r result) {
	c.mu.Lock()
	c.waiting = append(c.waiting, r)
	c.mu.Unlock()
}

func (c *controller) drain() []result {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.waiting
	c.waiting = nil
	return out
}

func (c *controller) status() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]int{"queue": len(c.queue), "results": len(c.waiting)}
}

func main() {
	listen := flag.String("listen", "0.0.0.0:9444", "listen address")
	flag.Parse()

	ctl := &controller{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/task", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		t, ok := ctl.next()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(t)
	})
	mux.HandleFunc("/api/result", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var res result
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := dec.Decode(&res); err != nil {
			http.Error(w, "bad result", http.StatusBadRequest)
			return
		}
		if res.ID == "" {
			http.Error(w, "missing id", http.StatusBadRequest)
			return
		}
		ctl.submit(res)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctl.status())
	})

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "serve:", err)
			os.Exit(1)
		}
	}()
	fmt.Printf("controller listening on %s\n", *listen)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go printLoop(ctx, ctl)

	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line == "quit" || line == "exit" {
			break
		}
		t := ctl.enqueue(line, 60)
		fmt.Printf("[queued] %s: %s\n", t.ID, t.Command)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func printLoop(ctx context.Context, ctl *controller) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, r := range ctl.drain() {
				fmt.Printf("\n[result] %s host=%s exit=%d\n%s\n", r.ID, r.Host, r.ExitCode, strings.TrimRight(r.Output, "\n"))
				if r.Error != "" {
					fmt.Printf("[error] %s: %s\n", r.ID, r.Error)
				}
			}
		}
	}
}
