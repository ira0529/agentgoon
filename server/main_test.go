package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskLifecycle(t *testing.T) {
	ctl := &controller{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/task", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		tsk, ok := ctl.next()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(tsk)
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

	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Empty queue yields 204 and no task.
	resp, err := http.Get(ts.URL + "/api/task")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("empty queue status = %d, want 204", resp.StatusCode)
	}

	queued := ctl.enqueue("echo hello", 30)
	resp, err = http.Get(ts.URL + "/api/task")
	if err != nil {
		t.Fatal(err)
	}
	var got task
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.ID != queued.ID || got.Command != "echo hello" {
		t.Fatalf("got task %+v, want %+v", got, queued)
	}

	payload, _ := json.Marshal(result{ID: got.ID, Host: "test", OS: "linux", Arch: "amd64", Output: "hello\n"})
	resp, err = http.Post(ts.URL+"/api/result", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("result status = %d, want 204", resp.StatusCode)
	}

	results := ctl.drain()
	if len(results) != 1 || results[0].ID != got.ID || strings.TrimSpace(results[0].Output) != "hello" {
		t.Fatalf("unexpected results: %+v", results)
	}

	resp, err = http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `"queue":0`) {
		t.Fatalf("unexpected status body: %s", body)
	}
}
