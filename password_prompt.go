package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf16"
)

var errPromptCancelled = errors.New("已取消本机密码输入")

func readMaskedFromUnits(nextUnit func() (uint16, error), out io.Writer) (string, error) {
	var runes []rune
	defer clear(runes)
	for {
		u, err := nextUnit()
		if err != nil {
			return "", err
		}
		switch u {
		case '\r', '\n':
			_, _ = io.WriteString(out, "\r\n")
			return string(runes), nil
		case 0x03: // Ctrl+C
			_, _ = io.WriteString(out, "\r\n")
			return "", errPromptCancelled
		case 0x08, 0x7f: // Backspace / Delete
			if len(runes) > 0 {
				runes = runes[:len(runes)-1]
				_, _ = io.WriteString(out, "\b \b")
			}
		default:
			if u < 0x20 {
				continue
			}
			var r rune
			if utf16.IsSurrogate(rune(u)) {
				u2, err := nextUnit()
				if err != nil {
					return "", err
				}
				r = utf16.DecodeRune(rune(u), rune(u2))
			} else {
				r = rune(u)
			}
			runes = append(runes, r)
			_, _ = io.WriteString(out, "*")
		}
	}
}

func promptPasswordConfirmed(readLine func(prompt string) (string, error), out io.Writer, allowShort bool) (string, error) {
	ruleHint := "至少 16 字节"
	if allowShort {
		ruleHint = "至少 8 个字符"
	}
	for {
		first, err := readLine(fmt.Sprintf("请输入本机登录密码（%s，输入时以 * 掩码显示，按 Ctrl+C 取消）：", ruleHint))
		if err != nil {
			return "", err
		}
		if !validPassword(first, allowShort) {
			fmt.Fprintf(out, "密码不符合要求（须%s、非全空白且不含控制字符），请重新输入。\n", ruleHint)
			continue
		}
		second, err := readLine("请再次输入本机登录密码以确认：")
		if err != nil {
			return "", err
		}
		if first != second {
			fmt.Fprintln(out, "两次输入的密码不一致，请重新输入。")
			continue
		}
		return first, nil
	}
}

func promptLocalPassword(allowShort bool) (string, error) {
	return promptPasswordConfirmed(func(prompt string) (string, error) {
		return readMaskedConsoleLine(prompt, os.Stderr)
	}, os.Stderr, allowShort)
}
