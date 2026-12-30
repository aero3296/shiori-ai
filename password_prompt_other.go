//go:build !windows

package main

import (
	"errors"
	"io"
)

func readMaskedConsoleLine(string, io.Writer) (string, error) {
	return "", errors.New("当前平台暂未内置交互掩码输入，请通过受保护方式注入 APP_PASSWORD")
}
