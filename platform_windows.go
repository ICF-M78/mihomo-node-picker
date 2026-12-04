package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// Windows only accepts a local named pipe, never a remote SMB pipe.
var namedPipePath = regexp.MustCompile("^/pipe/[A-Za-z0-9_.-]+$")

func validNamedPipeController(controller string) bool {
	parsed, err := url.Parse(controller)
	return err == nil && parsed.Scheme == "npipe" && parsed.Host == "." && parsed.User == nil &&
		parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" &&
		namedPipePath.MatchString(parsed.EscapedPath())
}

func configureController(transport *http.Transport, controller string) string {
	if !validNamedPipeController(controller) {
		return controller
	}
	pipe := "\\\\.\\pipe\\" + filepath.Base(controller)
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return winio.DialPipeContext(ctx, pipe)
	}
	return "http://localhost"
}

func lockInstance() (*os.File, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "mihomo-node-picker")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "instance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{}); err != nil {
		file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errInstanceRunning
		}
		return nil, fmt.Errorf("获取进程锁: %w", err)
	}
	return file, nil
}

func startBackground(_ string, options Config, _ bool) error {
	return runWithLock(options, true)
}

func reportRunError(err error) {
	text, _ := windows.UTF16PtrFromString(err.Error())
	windows.MessageBox(0, text, windows.StringToUTF16Ptr(trayTitle), 0x10)
}

func replaceStatusFile(from, to string) error {
	to, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	destination, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	shareMode := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	file, err := windows.CreateFile(source, windows.DELETE, shareMode, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(file)

	// FILE_RENAME_INFO has a variable-length UTF-16 filename after its fixed fields.
	type fileRenameInfo struct {
		Flags    uint32
		Root     windows.Handle
		NameSize uint32
		Name     uint16
	}
	const offset = int(unsafe.Offsetof(fileRenameInfo{}.Name))
	byteCount := uint32((len(destination) - 1) * 2)
	buffer := make([]byte, offset+len(destination)*2)
	info := (*fileRenameInfo)(unsafe.Pointer(&buffer[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.NameSize = byteCount
	copy(unsafe.Slice(&info.Name, len(destination)), destination)
	return windows.SetFileInformationByHandle(file, windows.FileRenameInfoEx, &buffer[0], uint32(len(buffer)))
}
