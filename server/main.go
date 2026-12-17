// Command server is a small agentgoon controller using a persistent WebSocket
// connection for task delivery and result upload.
package main

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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
	clients map[*wsConn]struct{}
	queue   []task
	waiting []result
	seq     atomic.Uint64
}

func newController() *controller {
	return &controller{clients: make(map[*wsConn]struct{})}
}

func (c *controller) addClient(ws *wsConn) {
	c.mu.Lock()
	c.clients[ws] = struct{}{}
	c.mu.Unlock()
}

func (c *controller) removeClient(ws *wsConn) {
	c.mu.Lock()
	delete(c.clients, ws)
	c.mu.Unlock()
	ws.close()
}

func (c *controller) enqueue(command string, timeoutS int) task {
	c.seq.Add(1)
	t := task{ID: fmt.Sprintf("t%d", c.seq.Load()), Command: command, TimeoutS: timeoutS}
	c.mu.Lock()
	clients := make([]*wsConn, 0, len(c.clients))
	for ws := range c.clients {
		clients = append(clients, ws)
	}
	if len(clients) == 0 {
		c.queue = append(c.queue, t)
	}
	c.mu.Unlock()
	for _, ws := range clients {
		ws.push(t)
	}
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
	return map[string]int{"clients": len(c.clients), "queue": len(c.queue), "results": len(c.waiting)}
}

// wsConn is a minimal RFC6455 server connection. It uses text frames and JSON
// payloads; no external dependency is required.
type wsConn struct {
	conn   net.Conn
	mu     sync.Mutex
	closed atomic.Bool
}

func (w *wsConn) push(t task) {
	payload, err := json.Marshal(t)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	_ = w.writeFrame(0x1, payload)
}

func (w *wsConn) writeFrame(opcode byte, payload []byte) error {
	var header []byte
	n := len(payload)
	header = append(header, 0x80|opcode)
	switch {
	case n < 126:
		header = append(header, byte(n))
	case n <= 65535:
		header = append(header, 126, byte(n>>8), byte(n))
	default:
		header = append(header, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		header = append(header, b[:]...)
	}
	_, err := w.conn.Write(append(header, payload...))
	return err
}

func (w *wsConn) close() {
	if !w.closed.CompareAndSwap(false, true) {
		return
	}
	w.mu.Lock()
	_ = w.writeFrame(0x8, nil)
	w.mu.Unlock()
	_ = w.conn.Close()
}

func (w *wsConn) readMessages() ([]byte, error) {
	h := make([]byte, 2)
	if _, err := io.ReadFull(w.conn, h); err != nil {
		return nil, err
	}
	opcode := h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(w.conn, b[:]); err != nil {
			return nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(w.conn, b[:]); err != nil {
			return nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > 8<<20 {
		return nil, errors.New("websocket message too large")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(w.conn, mask[:]); err != nil {
			return nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(w.conn, payload); err != nil {
		return nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	if opcode == 0x8 {
		return nil, io.EOF
	}
	if opcode == 0x9 {
		w.mu.Lock()
		_ = w.writeFrame(0xA, payload)
		w.mu.Unlock()
		return nil, nil
	}
	if opcode != 0x1 && opcode != 0x2 && opcode != 0x0 {
		return nil, nil
	}
	out := make([]byte, len(payload))
	copy(out, payload)
	return out, nil
}

func main() {
	listen := flag.String("listen", "0.0.0.0:9444", "listen address")
	flag.Parse()

	ctl := newController()
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		key := r.Header.Get("Sec-WebSocket-Key")
		if key == "" {
			http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + websocketAccept(key) + "\r\n\r\n")
		_ = rw.Flush()
		ws := &wsConn{conn: conn}
		ctl.addClient(ws)
		fmt.Printf("[connected] %s\n", conn.RemoteAddr())
		go readClient(ctl, ws)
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
	fmt.Printf("controller listening on %s (websocket /ws)\n", *listen)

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

func readClient(ctl *controller, ws *wsConn) {
	defer func() {
		ctl.removeClient(ws)
		fmt.Printf("[disconnected] %s\n", ws.conn.RemoteAddr())
	}()
	for {
		msg, err := ws.readMessages()
		if err != nil {
			return
		}
		if len(msg) == 0 {
			continue
		}
		var res result
		if err := json.Unmarshal(msg, &res); err != nil {
			continue
		}
		if res.ID != "" {
			ctl.submit(res)
		}
	}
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

func websocketAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}
