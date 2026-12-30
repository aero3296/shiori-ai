//go:build windows

package main

import (
	"errors"
	"io"
	"syscall"
	"unsafe"
)

var (
	kernel32DLL        = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleMode = kernel32DLL.NewProc("GetConsoleMode")
	procSetConsoleMode = kernel32DLL.NewProc("SetConsoleMode")
	procReadConsoleW   = kernel32DLL.NewProc("ReadConsoleW")
)

const (
	winEnableProcessedInput uint32 = 0x0001
	winEnableLineInput      uint32 = 0x0002
	winEnableEchoInput      uint32 = 0x0004
)

func getConsoleMode(h syscall.Handle) (uint32, error) {
	var mode uint32
	r1, _, err := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode)))
	if r1 == 0 {
		return 0, err
	}
	return mode, nil
}

func setConsoleMode(h syscall.Handle, mode uint32) error {
	r1, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	if r1 == 0 {
		return err
	}
	return nil
}

func readConsoleUTF16Unit(h syscall.Handle) (uint16, error) {
	var ch uint16
	var read uint32
	r1, _, err := procReadConsoleW.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&ch)),
		1,
		uintptr(unsafe.Pointer(&read)),
		0,
	)
	if r1 == 0 {
		return 0, err
	}
	if read == 0 {
		return 0, io.EOF
	}
	return ch, nil
}

func readMaskedConsoleLine(prompt string, out io.Writer) (string, error) {
	h, err := syscall.GetStdHandle(syscall.STD_INPUT_HANDLE)
	if err != nil || h == syscall.InvalidHandle {
		return "", errors.New("无法访问本机控制台标准输入")
	}
	oldMode, err := getConsoleMode(h)
	if err != nil {
		return "", errors.New("本机掩码密码输入仅支持交互式控制台终端，不允许管道或文件重定向")
	}
	newMode := oldMode &^ (winEnableEchoInput | winEnableLineInput | winEnableProcessedInput)
	if err := setConsoleMode(h, newMode); err != nil {
		return "", errors.New("无法切换控制台掩码输入模式")
	}
	defer func() {
		_ = setConsoleMode(h, oldMode)
	}()
	if _, err := io.WriteString(out, prompt); err != nil {
		return "", err
	}
	return readMaskedFromUnits(func() (uint16, error) {
		return readConsoleUTF16Unit(h)
	}, out)
}
