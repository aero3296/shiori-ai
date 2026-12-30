package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

type config struct {
	source, token, provider, endpoint, model, key, path, password, webDir string
	localShortPassword                                                    bool
}

var address = "127.0.0.1:8787"

func isLoopback127Address(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	return err == nil && host == "127.0.0.1"
}

func validPassword(pw string, allowLocalShort bool) bool {
	if pw == "" || strings.TrimSpace(pw) == "" {
		return false
	}
	for _, r := range pw {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if allowLocalShort {
		return utf8.RuneCountInString(pw) >= 8
	}
	return len(pw) >= 16
}

func configFrom(env func(string) string) (config, error) {
	shortMode := env("ALLOW_LOCAL_SHORT_PASSWORD") == "1"
	if shortMode && !isLoopback127Address(address) {
		return config{}, errors.New("短密码模式仅允许绑定 127.0.0.1 本机地址")
	}
	c := config{
		provider:           env("AI_PROVIDER"),
		source:             strings.TrimRight(env("SHIORI_URL"), "/"),
		token:              env("SHIORI_TOKEN"),
		model:              env("AI_MODEL"),
		endpoint:           strings.TrimRight(env("AI_BASE_URL"), "/"),
		password:           env("APP_PASSWORD"),
		localShortPassword: shortMode,
	}
	if c.provider == "" && c.password != "" {
		c.provider = "offline"
	}
	if c.provider == "" && shortMode {
		return config{}, errors.New("本机短密码模式须提供至少 8 个字符的本地密码")
	}
	if c.provider == "" || c.provider == "demo" {
		if c.source != "" || c.token != "" {
			return config{}, errors.New("请显式指定 AI_PROVIDER")
		}
		return config{provider: "demo", source: "demo", path: "data/demo.db"}, nil
	}
	c.path = "data/library.db"
	if c.provider == "ollama" && c.endpoint == "" {
		c.endpoint = "http://127.0.0.1:11434"
	}
	if c.provider == "compatible" && env("ALLOW_COMPATIBLE") == "1" {
		c.key = env("AI_API_KEY")
	} else if c.provider != "ollama" && c.provider != "offline" {
		return config{}, errors.New("模型接口未授权")
	}
	if c.provider == "offline" {
		c.endpoint = ""
		c.model = ""
	}
	for _, s := range []string{c.source, c.endpoint} {
		if s == "" {
			continue
		}
		u, err := url.Parse(s)
		if err != nil || !validURL(s) || u.RawQuery != "" || u.Fragment != "" {
			return config{}, errors.New("配置 URL 无效")
		}
		local := u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
		if !local && (u.Scheme != "https" || env("ALLOW_REMOTE") != "1") {
			return config{}, errors.New("远端连接须显式授权并启用 HTTPS")
		}
	}
	if (c.provider != "offline" && (c.model == "" || c.endpoint == "")) || (c.source == "") != (c.token == "") || !validPassword(c.password, shortMode) {
		if shortMode {
			return config{}, errors.New("需要模型、Shiori 令牌和至少 8 个字符的本机密码")
		}
		return config{}, errors.New("需要模型、Shiori 令牌和至少 16 字节的本地密码")
	}
	return c, nil
}
func main() {
	promptPassword := flag.Bool("prompt-password", false, "从本机控制台掩码输入登录密码（不写入环境变量或磁盘）")
	allowLocalShort := flag.Bool("allow-local-short-password", false, "仅在 127.0.0.1 本机模式下显式允许至少 8 个字符的密码")
	webDirFlag := flag.String("web-dir", "", "前端静态资源目录（默认读取 WEB_DIST，未设置时使用 web/dist）")
	flag.Parse()

	if port := os.Getenv("APP_PORT"); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			log.Fatal("无效端口")
		}
		address = "127.0.0.1:" + strconv.Itoa(n)
	}

	shortMode := *allowLocalShort || os.Getenv("ALLOW_LOCAL_SHORT_PASSWORD") == "1"
	var promptedPass string
	if *promptPassword {
		if os.Getenv("APP_PASSWORD") != "" {
			log.Fatal("已启用本机掩码输入模式，请勿同时设置 APP_PASSWORD 环境变量")
		}
		if !isLoopback127Address(address) {
			log.Fatal("本机掩码密码输入仅支持绑定 127.0.0.1")
		}
		fmt.Fprintf(os.Stderr, "拾页 Shiori AI 正式版启动准备（监听 http://%s，登录用户名: reader）\n", address)
		var err error
		promptedPass, err = promptLocalPassword(shortMode)
		if err != nil {
			log.Fatal(err)
		}
	}

	c, err := configFrom(func(k string) string {
		switch k {
		case "APP_PASSWORD":
			if *promptPassword {
				return promptedPass
			}
		case "ALLOW_LOCAL_SHORT_PASSWORD":
			if shortMode {
				return "1"
			}
		}
		return os.Getenv(k)
	})
	if err != nil {
		log.Fatal(err)
	}
	c.webDir = strings.TrimSpace(*webDirFlag)
	if c.webDir == "" {
		c.webDir = strings.TrimSpace(os.Getenv("WEB_DIST"))
	}
	if c.webDir == "" {
		c.webDir = "web/dist"
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		log.Fatal(err)
	}
	c.webDir = strings.TrimSpace(*webDirFlag)
	if c.webDir == "" {
		c.webDir = strings.TrimSpace(os.Getenv("WEB_DIST"))
	}
	if c.webDir == "" {
		c.webDir = "web/dist"
	}
	defer listener.Close()
	if err = os.MkdirAll("data", 0700); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	a, err := open(ctx, c)
	if err != nil {
		log.Fatal(err)
	}
	c.webDir = strings.TrimSpace(*webDirFlag)
	if c.webDir == "" {
		c.webDir = strings.TrimSpace(os.Getenv("WEB_DIST"))
	}
	if c.webDir == "" {
		c.webDir = "web/dist"
	}
	defer a.close()
	server := http.Server{
		Addr:              address,
		Handler:           a.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      110 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	a.start(a.worker)
	a.start(a.worker)
	if c.provider == "demo" {
		a.syncNow()
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		stop, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		server.Shutdown(stop)
	}()
	fmt.Println("Shiori AI http://" + address + " / " + c.provider)
	if *promptPassword {
		fmt.Printf("登录用户名: reader | 兼容接口授权(ALLOW_COMPATIBLE): %v | 远端HTTPS授权(ALLOW_REMOTE): %v\n", os.Getenv("ALLOW_COMPATIBLE") == "1", os.Getenv("ALLOW_REMOTE") == "1")
	}
	if err = server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
		cancel()
	}
	<-stopped
	a.wg.Wait()
}
