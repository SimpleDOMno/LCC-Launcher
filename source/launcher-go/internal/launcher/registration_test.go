package launcher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRegisterSendsMachineHashAndParsesIdentity(t *testing.T) {
	const machineHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/friends/register" {
			t.Errorf("request=%s %s", r.Method, r.URL.Path)
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["machine_hash"] != machineHash || payload["pc_name"] != "BOB-PC" {
			t.Errorf("registration payload=%v", payload)
		}
		if strings.Contains(strings.Join([]string{payload["machine_hash"], payload["pc_name"]}, " "), "raw-guid") {
			t.Fatal("raw MachineGuid was sent")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"key":"`+strings.Repeat("a", 64)+`","tester_id":"HH-7K3Q"}`)
	}))
	defer server.Close()

	registration, err := Register(context.Background(), server.URL, "BOB-PC", machineHash, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if registration.FriendKey != strings.Repeat("a", 64) || registration.TesterID != "HH-7K3Q" {
		t.Fatalf("registration=%+v", registration)
	}
}

func TestRegisterRejectsInvalidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"key":"short","tester_id":"not-an-id"}`)
	}))
	defer server.Close()
	if _, err := Register(context.Background(), server.URL, "BOB-PC", strings.Repeat("a", 64), server.Client()); err == nil {
		t.Fatal("invalid server identity was accepted")
	}
}

func TestMachineHashIsStableAndDoesNotExposeMachineID(t *testing.T) {
	const raw = "raw-guid-not-for-network"
	first := HashMachineID(raw)
	if len(first) != 64 || first != HashMachineID(raw) || strings.Contains(first, raw) {
		t.Fatalf("machine hash is not stable and opaque: %q", first)
	}
}

func TestWindowsMachineIDCanBeReadWithoutPrintingIt(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows registry is only available on Windows")
	}
	value, err := MachineID()
	if err != nil || strings.TrimSpace(value) == "" {
		t.Fatalf("MachineID() failed: %v", err)
	}
	if len(HashMachineID(value)) != 64 {
		t.Fatal("MachineGuid hash is invalid")
	}
}

func TestTesterIDAndFriendKeyPersistInConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.cfg")
	want := Config{TesterID: "HH-7K3Q", FriendKey: strings.Repeat("b", 64)}
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.TesterID != want.TesterID || got.FriendKey != want.FriendKey {
		t.Fatalf("got tester=%q key=%q", got.TesterID, got.FriendKey)
	}
}
