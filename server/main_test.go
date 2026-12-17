package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebSocketAccept(t *testing.T) {
	got := websocketAccept("dGhlIHNhbXBsZSBub25jZQ==")
	want := "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
	if got != want {
		t.Fatalf("websocketAccept() = %q, want %q", got, want)
	}
}

func TestControllerQueueAndStatus(t *testing.T) {
	ctl := newController()
	task := ctl.enqueue("echo hello", 30)
	if task.ID != "t1" || task.Command != "echo hello" {
		t.Fatalf("unexpected task: %+v", task)
	}
	got, ok := ctl.next()
	if !ok || got.ID != task.ID {
		t.Fatalf("next = %+v, %v", got, ok)
	}
	ctl.submit(result{ID: task.ID, Host: "test", Output: "hello\n"})
	if rs := ctl.drain(); len(rs) != 1 || rs[0].Output != "hello\n" {
		t.Fatalf("results = %+v", rs)
	}
}

func TestStatusEndpoint(t *testing.T) {
	ctl := newController()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ctl.status())
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]int
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["queue"] != 0 || body["clients"] != 0 {
		t.Fatalf("unexpected body: %v", body)
	}
}
