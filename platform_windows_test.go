package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestNamedPipeController(t *testing.T) {
	name := fmt.Sprintf("picker-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	listener, err := winio.ListenPipe("\\\\.\\pipe\\"+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/version" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		io.WriteString(w, "{\"version\":\"pipe-test\"}")
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	controller := "npipe://./pipe/" + name
	if !validNamedPipeController(controller) || validNamedPipeController("npipe://remote/pipe/"+name) {
		t.Fatal("Only local named pipes should be accepted")
	}
	client := mihomoClient{baseURL: configureController(transport, controller), http: &http.Client{Transport: transport, Timeout: time.Second}}
	var version struct{ Version string }
	if err := client.get(context.Background(), "/version", &version); err != nil || version.Version != "pipe-test" {
		t.Fatalf("Expected HTTP over named pipe: %+v, %v", version, err)
	}
}

func TestWindowsHistoryAndSnapshotPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "测试 50% #")
	db, err := openHistory(DatabaseConfig{Path: filepath.Join(dir, "测速 历史.db"), BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var timeout int
	if err := db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 1000 {
		t.Fatalf("busy_timeout = %d: %v", timeout, err)
	}
	path := filepath.Join(dir, "托盘 状态.json")
	t.Setenv("MIHOMO_PICKER_STATUS_FILE", path)
	menuStatus{Phase: "starting"}.publish()
	filename := windows.StringToUTF16Ptr(path)
	handle, err := windows.CreateFile(filename, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	reader := os.NewFile(uintptr(handle), path)
	defer reader.Close()
	menuStatus{Phase: "measuring"}.publish()
	old, err := io.ReadAll(reader)
	if err != nil || string(old) == "" {
		t.Fatalf("The reader should retain the old snapshot: %q, %v", old, err)
	}
	current, err := os.ReadFile(path)
	if err != nil || string(current) == string(old) {
		t.Fatalf("New readers should see the replaced snapshot: %q, %v", current, err)
	}
}

func TestWindowsInstanceLockReleasedOnClose(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	first, err := lockInstance()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if other, err := lockInstance(); !errors.Is(err, errInstanceRunning) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("A second instance acquired the lock: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := lockInstance()
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}
