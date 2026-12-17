// Command agent is an agentgoon client using a persistent WebSocket connection.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const defaultServer = "http://8.133.17.171:9445"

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
	taskTimeoutS := flag.Int("task-timeout", 60, "seconds per command")
	maxOutput := flag.Int("max-output", 256*1024, "max captured bytes per stream")
	flag.Parse()
	if *taskTimeoutS < 1 {
		*taskTimeoutS = 1
	}
	wsURL, err := websocketURL(*server)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for {
		ws, err := dialWebSocket(wsURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "connect failed: %v\n", err)
			time.Sleep(3 * time.Second)
			continue
		}
		fmt.Fprintf(os.Stderr, "connected: %s\n", wsURL)
		_ = readLoop(ws, *taskTimeoutS, *maxOutput)
		_ = ws.Close()
		time.Sleep(3 * time.Second)
	}
}

func websocketURL(server string) (string, error) {
	u, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported server scheme %q", u.Scheme)
	}
	if !strings.HasSuffix(u.Path, "/ws") {
		u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	}
	u.RawQuery = ""
	return u.String(), nil
}

type ws struct {
	conn net.Conn
	mu   sync.Mutex
}

func (w *ws) Close() error { return w.conn.Close() }

func (w *ws) write(opcode byte, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	n := len(payload)
	header := []byte{0x80 | opcode}
	switch {
	case n < 126:
		header = append(header, byte(0x80|n))
	case n <= 65535:
		header = append(header, 0x80|126, byte(n>>8), byte(n))
	default:
		header = append(header, 0x80|127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		header = append(header, b[:]...)
	}
	masked := make([]byte, len(payload))
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	header = append(header, mask[:]...)
	_, err := w.conn.Write(append(header, masked...))
	return err
}

func (w *ws) read() ([]byte, error) {
	for {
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
			return nil, fmt.Errorf("websocket message too large")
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
			_ = w.write(0xA, payload)
			continue
		}
		if opcode == 0x1 || opcode == 0x2 || opcode == 0x0 {
			return payload, nil
		}
	}
}

func dialWebSocket(rawURL string) (*ws, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	addr := u.Host
	if !strings.Contains(addr, ":") {
		addr += ":80"
	}
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes[:])
	path := u.RequestURI()
	if path == "" {
		path = "/ws"
	}
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, u.Host, key)
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufioNewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !strings.Contains(status, "101") {
		conn.Close()
		return nil, fmt.Errorf("websocket handshake failed: %s", strings.TrimSpace(status))
	}
	expected := websocketAccept(key)
	found := false
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, err
		}
		if line == "\r\n" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "sec-websocket-accept:") {
			if strings.TrimSpace(strings.TrimPrefix(strings.ToLower(line), "sec-websocket-accept:")) == strings.ToLower(expected) {
				found = true
			}
		}
	}
	if !found {
		conn.Close()
		return nil, fmt.Errorf("websocket accept header mismatch")
	}
	return &ws{conn: conn}, nil
}

func readLoop(w *ws, taskTimeoutS, maxOutput int) error {
	for {
		msg, err := w.read()
		if err != nil {
			return err
		}
		if len(msg) == 0 {
			continue
		}
		var t task
		if err := json.Unmarshal(msg, &t); err != nil || t.ID == "" {
			continue
		}
		timeout := time.Duration(t.TimeoutS) * time.Second
		if timeout <= 0 {
			timeout = time.Duration(taskTimeoutS) * time.Second
		}
		r := runTask(t, timeout, maxOutput)
		payload, _ := json.Marshal(r)
		if err := w.write(0x1, payload); err != nil {
			return err
		}
	}
}

func runTask(t task, timeout time.Duration, maxOutput int) result {
	host, _ := os.Hostname()
	r := result{ID: t.ID, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH, CompletedAt: time.Now().UTC().Format(time.RFC3339)}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	shell := "/bin/sh"
	if _, err := os.Stat(shell); err != nil {
		shell = "sh"
	}
	cmd := exec.CommandContext(ctx, shell, "-c", t.Command)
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

func websocketAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

// bufioNewReader keeps the handshake reader local while returning all bytes.
type bufioReader struct {
	conn net.Conn
	rest []byte
}

func bufioNewReader(conn net.Conn) *bufioReader { return &bufioReader{conn: conn} }
func (b *bufioReader) ReadString(delim byte) (string, error) {
	var out []byte
	if len(b.rest) > 0 {
		if i := bytes.IndexByte(b.rest, delim); i >= 0 {
			out = append(out, b.rest[:i+1]...)
			b.rest = b.rest[i+1:]
			return string(out), nil
		}
		out = append(out, b.rest...)
		b.rest = nil
	}
	buf := make([]byte, 1)
	for {
		if _, err := b.conn.Read(buf); err != nil {
			return "", err
		}
		out = append(out, buf[0])
		if buf[0] == delim {
			return string(out), nil
		}
	}
}
