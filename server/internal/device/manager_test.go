package device

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mioreel-gateway/server/internal/signer"
	"mioreel-gateway/server/internal/upstream"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestLoadFromDiskValidatesAppVersion(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "device.json")

	// 1. Legacy device.json without app_version must be ignored so startup re-registers on 7.4.9.32
	legacyRaw := `{"iid":"4069772115858074","device_id":"4069772115853978","cdid":"5ecfd14f-e6e9-42f8-89ac-bb8e9ab842aa"}`
	if err := os.WriteFile(storePath, []byte(legacyRaw), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}
	mgr := NewManager(upstream.NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`{"install_id_str":"5069772115858074","device_id_str":"5069772115853978"}`)),
		}, nil
	})), storePath, slog.New(slog.DiscardHandler))
	if mgr.Ready() {
		t.Fatal("expected legacy device.json without app_version to be discarded")
	}

	dev, err := mgr.Get(context.Background(), time.Now().Add(5*time.Second))
	if err != nil || dev.DeviceID != "5069772115853978" {
		t.Fatalf("expected fresh registration, got dev=%+v err=%v", dev, err)
	}

	// 2. Persisted file must now contain current app_version and reload cleanly on restart
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("read saved device.json: %v", err)
	}
	var saved persistedDevice
	if err := json.Unmarshal(raw, &saved); err != nil || saved.AppVersion != signer.AppVersionName {
		t.Fatalf("expected saved app_version=%q, got %+v err=%v", signer.AppVersionName, saved, err)
	}

	mgr2 := NewManager(upstream.NewClientWithTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("should not re-register when persisted app_version matches")
		return nil, nil
	})), storePath, slog.New(slog.DiscardHandler))
	if !mgr2.Ready() {
		t.Fatal("expected matching persisted device.json to load")
	}
	dev2, err := mgr2.Get(context.Background(), time.Now().Add(5*time.Second))
	if err != nil || dev2 != dev {
		t.Fatalf("expected reloaded device %+v, got %+v err=%v", dev, dev2, err)
	}
}

func TestRotateDeduplicatesConcurrentCallers(t *testing.T) {
	var regCalls atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := regCalls.Add(1)
		// Brief delay so concurrent Rotate() callers coalesce on inflight registration
		time.Sleep(30 * time.Millisecond)
		body := fmt.Sprintf(`{"install_id_str":"600000000000000%d","device_id_str":"700000000000000%d"}`, n, n)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	mgr := NewManager(upstream.NewClientWithTransport(rt), filepath.Join(t.TempDir(), "device.json"), slog.New(slog.DiscardHandler))
	badDev, err := mgr.Get(context.Background(), time.Now().Add(5*time.Second))
	if err != nil || badDev.DeviceID != "7000000000000001" {
		t.Fatalf("initial Get failed: dev=%+v err=%v", badDev, err)
	}

	// 8 concurrent callers fail on badDev and invoke Rotate simultaneously
	const workers = 8
	results := make([]signer.Device, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = mgr.Rotate(context.Background(), badDev, time.Now().Add(5*time.Second))
		}()
	}
	wg.Wait()

	if got := regCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 total registrations (initial + 1 shared rotation), got %d", got)
	}
	for i := 0; i < workers; i++ {
		if errs[i] != nil || results[i].DeviceID != "7000000000000002" {
			t.Fatalf("worker %d got dev=%+v err=%v", i, results[i], errs[i])
		}
	}

	// A late caller passing stale badDev must receive the new device without triggering another registration
	lateDev, err := mgr.Rotate(context.Background(), badDev, time.Now().Add(5*time.Second))
	if err != nil || lateDev.DeviceID != "7000000000000002" || regCalls.Load() != 2 {
		t.Fatalf("late Rotate with stale device should reuse new device: dev=%+v err=%v calls=%d", lateDev, err, regCalls.Load())
	}
}
