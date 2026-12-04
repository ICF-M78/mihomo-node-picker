//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// lockInstance 持有当前用户唯一的进程锁，前后台及不同配置共用，退出时由系统释放。
// 锁文件持续保留，避免删除并重建文件时不同进程锁住不同 inode。
func lockInstance() (*os.File, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	lockDir := filepath.Join(homeDir, "local", "mihomo-node-picker")
	if err := os.MkdirAll(lockDir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(lockDir, "instance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errInstanceRunning
		}
		return nil, fmt.Errorf("获取进程锁: %w", err)
	}
	return file, nil
}

func reportRunError(err error) {
	fmt.Fprintln(os.Stderr, err)
}

func runInteractive(ctx context.Context, options Config, waitReady bool) error {
	outputInfo, err := os.Stdout.Stat()
	if err != nil {
		return err
	}
	refreshStatus := outputInfo.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
	return runPicker(ctx, options, waitReady, os.Stdout, refreshStatus, nil, notifyBackgroundReady)
}

// startBackground 拉起独立会话中的子进程，收到初始化成功通知才报告启动成功。
// 配置路径固定为绝对路径，子进程的文件输出继承自日志文件。
func startBackground(configPath string, options Config, waitReady bool) error {
	if configPath == "" {
		var err error
		configPath, err = defaultConfigPath()
		if err != nil {
			return err
		}
	}
	absoluteConfig, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(filepath.Dir(options.Database.Path), "picker.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	input, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer input.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()

	arguments := []string{"-config", absoluteConfig}
	if waitReady {
		arguments = append(arguments, "-wait-ready")
	}
	command := exec.Command(executable, arguments...)
	command.Stdin = input
	command.Stdout = log
	command.Stderr = log
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// fd 3 仅用于本次启动握手，不包含配置或密钥。
	command.ExtraFiles = []*os.File{writer}
	command.Env = append(os.Environ(), "MIHOMO_PICKER_READY_FD=3")
	if err := command.Start(); err != nil {
		return err
	}
	writer.Close()
	if err := reader.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		command.Process.Kill()
		command.Wait()
		return err
	}
	var ready [1]byte
	if _, err := io.ReadFull(reader, ready[:]); err != nil || ready[0] != 1 {
		command.Process.Kill()
		command.Wait()
		return fmt.Errorf("后台初始化失败或超时，请查看日志 %s", logPath)
	}
	pid := command.Process.Pid
	if err := command.Process.Release(); err != nil {
		return err
	}
	fmt.Printf("后台已启动，PID %d\n日志 %s\n停止命令 kill -TERM %d\n", pid, logPath, pid)
	return nil
}

// notifyBackgroundReady 在配置、密钥、数据库及信号处理初始化完成后通知启动方。
func notifyBackgroundReady() error {
	if os.Getenv("MIHOMO_PICKER_READY_FD") != "3" {
		return nil
	}
	os.Unsetenv("MIHOMO_PICKER_READY_FD")
	file := os.NewFile(3, "background-ready")
	defer file.Close()
	_, err := file.Write([]byte{1})
	return err
}
