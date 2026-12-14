package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/browser"
	"github.com/xpzouying/xiaohongshu-mcp/configs"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
)

// version 构建版本号，发布时通过 -ldflags "-X main.version=vX.Y.Z" 注入。
var version = "dev"

func main() {
	syscall.Umask(0077)
	const port = "127.0.0.1:18060"
	const headless = true
	flag.Parse()
	home, err := os.UserHomeDir()
	if err != nil {
		logrus.Fatal("No home directory")
	}
	private := filepath.Join(home, "Library", "Application Support", "XHS-ReadOnly", "native")
	data, err := os.ReadFile(filepath.Join(private, "http.key"))
	token := strings.TrimSpace(string(data))
	if err != nil || len(token) < 32 {
		logrus.Fatal("Local MCP authorization unavailable")
	}
	if err = os.Setenv("COOKIES_PATH", filepath.Join(private, "cookies.json")); err != nil {
		logrus.Fatal("Missing session directory")
	}
	logrus.SetLevel(logrus.ErrorLevel)
	logrus.Infof("xiaohongshu-mcp version: %s", version)

	// 启动前确认独立浏览器路径。
	binPath, err := browser.EnsureBrowser()
	if err != nil {
		logrus.Fatalf("%v", err)
	}
	logrus.Infof("using browser binary: %s", binPath)

	configs.InitHeadless(headless)
	// 入口层解析出 seed 和代理，经 configs 透传给浏览器工厂。
	// seed 取值：环境变量 > 会话文件 > 新生成并写回，保证同一账号每次启动一致。
	configs.SetFingerprintSeed(configs.ResolveFingerprintSeed(
		cookies.NewLoadCookie(cookies.GetCookiesFilePath())))
	configs.SetProxy(configs.ProxyFromEnv())

	// 初始化服务
	xiaohongshuService := NewXiaohongshuService()

	// 创建并启动应用服务器
	appServer := NewAppServer(xiaohongshuService, token)
	if err := appServer.Start(port); err != nil {
		logrus.Fatalf("failed to run server: %v", err)
	}
}
