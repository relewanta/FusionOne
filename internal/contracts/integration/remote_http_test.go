package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCancellationIgnoringPanel(t *testing.T) {
	var mu sync.Mutex
	state := Desired{Active: false, Cap: 3}
	entered := make(chan struct{})
	release := make(chan struct{})
	applied := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/patch":
			var desired Desired
			if err := json.NewDecoder(r.Body).Decode(&desired); err != nil {
				http.Error(w, "fixture", 400)
				return
			}
			if r.Header.Get("X-Fixture-Attempt") == "late" {
				close(entered)
				<-release
			} // Deliberately ignores r.Context cancellation.
			mu.Lock()
			state = desired
			mu.Unlock()
			if r.Header.Get("X-Fixture-Attempt") == "late" {
				close(applied)
			}
			w.WriteHeader(204)
		case "/state":
			mu.Lock()
			snapshot := state
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(snapshot)
		case "/connect":
			mu.Lock()
			active := state.Active
			mu.Unlock()
			if !active {
				w.WriteHeader(403)
				return
			}
			_, _ = io.WriteString(w, "synthetic connection accepted")
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	send := func(ctx context.Context, d Desired, late bool) error {
		body, _ := json.Marshal(d)
		req, _ := http.NewRequestWithContext(ctx, "PATCH", server.URL+"/patch", strings.NewReader(string(body)))
		if late {
			req.Header.Set("X-Fixture-Attempt", "late")
		}
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	deadline, cancelDeadline := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelDeadline()
	request, cancel := context.WithCancel(deadline)
	result := make(chan error, 1)
	go func() { result <- send(request, Desired{Active: true, Cap: 3}, true) }()
	select {
	case <-entered:
	case <-deadline.Done():
		t.Fatal("fixture never received write")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancel not observed")
		}
	case <-deadline.Done():
		t.Fatal("cancel stuck")
	}
	if err := send(deadline, Desired{Active: false, Cap: 1}, false); err != nil {
		t.Fatal(err)
	}
	probe := func(want int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(deadline, "GET", server.URL+"/connect", nil)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("data-plane fixture status=%d want=%d", res.StatusCode, want)
		}
	}
	probe(403)
	unblock()
	select {
	case <-applied:
	case <-deadline.Done():
		t.Fatal("late write did not complete")
	}
	req, _ := http.NewRequestWithContext(deadline, "GET", server.URL+"/state", nil)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var actual Desired
	if err = json.NewDecoder(res.Body).Decode(&actual); err != nil {
		t.Fatal(err)
	}
	if !actual.Active || actual.Cap != 3 {
		t.Fatal("fixture failed to demonstrate stale ACTIVE after DISABLED")
	}
	probe(200)
	t.Log("Confirmed unsafe naive ordering on cancellation-ignoring HTTP fixture, not Remnawave/native VPN")
}
