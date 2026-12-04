package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	trayTitle      = "Mihomo 节点优选"
	wmNull         = 0
	wmClose        = 0x0010
	wmContextMenu  = 0x007b
	wmTrayIcon     = 0x8001
	ninSelect      = 0x0400
	ninKeySelect   = 0x0401
	nimAdd         = 0
	nimDelete      = 2
	nimSetVersion  = 4
	nifMessage     = 1
	nifIcon        = 2
	nifTip         = 4
	nifShowTip     = 0x80
	notifyVersion  = 4
	mfDisabled     = 0x0003
	mfSeparator    = 0x0800
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	menuOpenLog    = 1
	menuExit       = 2
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	registerClass         = user32.NewProc("RegisterClassExW")
	unregisterClass       = user32.NewProc("UnregisterClassW")
	registerWindowMessage = user32.NewProc("RegisterWindowMessageW")
	createWindow          = user32.NewProc("CreateWindowExW")
	destroyWindow         = user32.NewProc("DestroyWindow")
	defWindowProc         = user32.NewProc("DefWindowProcW")
	getMessage            = user32.NewProc("GetMessageW")
	dispatchMessage       = user32.NewProc("DispatchMessageW")
	postMessage           = user32.NewProc("PostMessageW")
	postQuitMessage       = user32.NewProc("PostQuitMessage")
	createPopupMenu       = user32.NewProc("CreatePopupMenu")
	appendMenu            = user32.NewProc("AppendMenuW")
	destroyMenu           = user32.NewProc("DestroyMenu")
	setForegroundWindow   = user32.NewProc("SetForegroundWindow")
	getCursorPos          = user32.NewProc("GetCursorPos")
	trackPopupMenu        = user32.NewProc("TrackPopupMenu")
	shellNotifyIcon       = shell32.NewProc("Shell_NotifyIconW")
)

type point struct {
	X, Y int32
}

type windowMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          point
	Private        uint32
}

type windowClass struct {
	Size, Style             uint32
	WndProc                 uintptr
	ClassExtra, WindowExtra int32
	Instance, Icon, Cursor  uintptr
	Background              uintptr
	Menu, Name              *uint16
	SmallIcon               uintptr
}

type notificationIcon struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

type windowsTray struct {
	window         uintptr
	icon           notificationIcon
	taskbarCreated uint32
	logPath        string
	status         atomic.Pointer[menuStatus]
}

func runInteractive(ctx context.Context, options Config, _ bool) error {
	logPath := filepath.Join(filepath.Dir(options.Database.Path), "picker.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tray := windowsTray{logPath: logPath}
	closeTray, err := tray.open()
	if err != nil {
		fmt.Fprintln(log, err)
		return err
	}
	defer closeTray()

	pickerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		err := runPicker(pickerCtx, options, true, log, false, func(status menuStatus) {
			tray.status.Store(&status)
		}, nil)
		if err != nil {
			fmt.Fprintln(log, err)
		}
		done <- err
		postMessage.Call(tray.window, wmClose, 0, 0)
	}()

	err = tray.messageLoop()
	stop()
	pickerErr := <-done
	if err != nil {
		fmt.Fprintln(log, err)
		return err
	}
	return pickerErr
}

func (tray *windowsTray) open() (func(), error) {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return nil, err
	}
	className := windows.StringToUTF16Ptr("MihomoNodePickerTray")
	registeredMessage, _, _ := registerWindowMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	tray.taskbarCreated = uint32(registeredMessage)
	class := windowClass{
		Size:     uint32(unsafe.Sizeof(windowClass{})),
		WndProc:  windows.NewCallback(tray.windowProc),
		Instance: uintptr(instance),
		Name:     className,
	}
	registered, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class)))
	if registered == 0 {
		return nil, fmt.Errorf("注册托盘窗口: %w", err)
	}
	unregister := func() { unregisterClass.Call(uintptr(unsafe.Pointer(className)), uintptr(instance)) }
	window, _, err := createWindow.Call(
		0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0,
	)
	if window == 0 {
		unregister()
		return nil, fmt.Errorf("创建托盘窗口: %w", err)
	}
	tray.window = window
	icon, err := createTrayIcon()
	if err != nil {
		destroyWindow.Call(window)
		unregister()
		return nil, err
	}
	tray.icon = notificationIcon{
		Size: uint32(unsafe.Sizeof(notificationIcon{})), Window: window, ID: 1,
		Flags: nifMessage | nifIcon | nifTip | nifShowTip, Callback: wmTrayIcon,
		Icon: icon, Version: notifyVersion,
	}
	copy(tray.icon.Tip[:], windows.StringToUTF16(trayTitle))
	if !tray.addIcon() {
		user32.NewProc("DestroyIcon").Call(icon)
		destroyWindow.Call(window)
		unregister()
		return nil, fmt.Errorf("无法添加系统托盘图标")
	}
	return func() {
		shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&tray.icon)))
		user32.NewProc("DestroyIcon").Call(icon)
		destroyWindow.Call(window)
		unregister()
	}, nil
}

func (tray *windowsTray) addIcon() bool {
	icon := uintptr(unsafe.Pointer(&tray.icon))
	added, _, _ := shellNotifyIcon.Call(nimAdd, icon)
	if added == 0 {
		return false
	}
	shellNotifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(&tray.icon)))
	return true
}

func (tray *windowsTray) messageLoop() error {
	var msg windowMessage
	for {
		result, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(result) {
		case -1:
			return fmt.Errorf("读取托盘消息: %w", err)
		case 0:
			return nil
		default:
			dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func (tray *windowsTray) windowProc(window, message, wParam, lParam uintptr) uintptr {
	switch uint32(message) {
	case wmClose:
		postQuitMessage.Call(0)
		return 0
	case wmTrayIcon:
		switch uint16(lParam) {
		case wmContextMenu, ninSelect, ninKeySelect:
			tray.showMenu()
		}
		return 0
	default:
		if tray.taskbarCreated != 0 && uint32(message) == tray.taskbarCreated {
			tray.addIcon()
			return 0
		}
		result, _, _ := defWindowProc.Call(window, message, wParam, lParam)
		return result
	}
}

func (tray *windowsTray) showMenu() {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	if status := tray.status.Load(); status != nil {
		appendMenuText(menu, mfDisabled, 0, trayStatusText(*status))
		if status.Node != "" {
			appendMenuText(menu, mfDisabled, 0, "当前节点  "+status.Node)
		}
		if next, err := time.Parse(time.RFC3339, status.NextRound); err == nil {
			appendMenuText(menu, mfDisabled, 0, "下轮测速  "+next.Local().Format("15:04:05"))
		}
	} else {
		appendMenuText(menu, mfDisabled, 0, "正在启动")
	}
	appendMenu.Call(menu, mfSeparator, 0, 0)
	appendMenuText(menu, 0, menuOpenLog, "查看日志")
	appendMenuText(menu, 0, menuExit, "退出")
	var cursor point
	getCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	setForegroundWindow.Call(tray.window)
	command, _, _ := trackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(cursor.X), uintptr(cursor.Y), 0, tray.window, 0)
	postMessage.Call(tray.window, wmNull, 0, 0)
	switch command {
	case menuOpenLog:
		if err := exec.Command("notepad.exe", tray.logPath).Start(); err != nil {
			reportRunError(fmt.Errorf("打开日志: %w", err))
		}
	case menuExit:
		postQuitMessage.Call(0)
	}
}

func appendMenuText(menu, flags, id uintptr, label string) {
	if text, err := windows.UTF16PtrFromString(label); err == nil {
		appendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(text)))
	}
}

func trayStatusText(status menuStatus) string {
	phase := "正在启动"
	switch status.Phase {
	case "waiting_mihomo":
		phase = "等待 Mihomo 就绪"
	case "measuring":
		phase = "正在测速"
	case "waiting":
		phase = "等待下轮测速"
	case "error":
		phase = "本轮异常，详见日志"
	}
	if status.Observe {
		return "观察模式 · " + phase
	}
	return "自动优选 · " + phase
}
