// Sonrai 服务端入口。子命令：serve（默认）/ scan / doctor / health / backup / version。
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"runtime"

	"sonrai/internal/config"
	"sonrai/web"
)

var Version = "0.3.6"

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !isFlag(args[0]) {
		cmd = args[0]
		args = args[1:]
	}

	globals := flag.NewFlagSet(cmd, flag.ContinueOnError)
	cfgFile := globals.String("config", "", "配置文件路径（默认 $DATA_DIR/sonrai.toml）")
	dataDir := globals.String("data-dir", "", "数据目录（覆盖 SONRAI_DATA_DIR）")
	port := globals.Int("port", 0, "端口（覆盖 SONRAI_PORT）")
	report := globals.Bool("report", false, "doctor：生成脱敏诊断包")
	backupOut := globals.String("o", "", "backup：输出目录")
	mode := globals.String("mode", "incremental", "scan：full|incremental")
	libID := globals.Int64("library", 0, "scan：仅扫描指定库 id")
	importFrom := globals.String("from", "", "import：navidrome | audiobookshelf")
	musicRoot := globals.String("music-root", "", "import：Navidrome 音乐根（media_file.path 的相对基准）")
	importUser := globals.String("user", "", "import：并入的 Sonrai 用户名（默认管理员）")
	if err := globals.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if *dataDir != "" {
		_ = os.Setenv("SONRAI_DATA_DIR", *dataDir)
	}
	if *port > 0 {
		_ = os.Setenv("SONRAI_PORT", fmt.Sprint(*port))
	}

	cfg, err := config.Load(*cfgFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置错误:", err)
		os.Exit(1)
	}
	logger := newLogger(cfg.LogLevel)

	static, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		fmt.Fprintln(os.Stderr, "内嵌资源错误:", err)
		os.Exit(1)
	}

	switch cmd {
	case "serve":
		os.Exit(runServe(cfg, logger, static))
	case "scan":
		os.Exit(runScan(cfg, logger, *mode, *libID))
	case "doctor":
		os.Exit(runDoctor(cfg, logger, *report))
	case "health":
		os.Exit(runHealthCheck(cfg))
	case "backup":
		os.Exit(runBackup(cfg, logger, *backupOut))
	case "import":
		// 源路径 = 第一个位置参数（globals.Parse 后取）
		os.Exit(runImport(cfg, logger, *importFrom, globals.Arg(0), *musicRoot, *importUser))
	case "users":
		os.Exit(runUsers(cfg, logger))
	case "progress":
		// progress export <user> <out.json> | progress import <user> <in.json>
		os.Exit(runProgress(cfg, logger, globals.Arg(0), globals.Arg(1), globals.Arg(2)))
	case "version":
		fmt.Printf("sonrai %s %s/%s\n", Version, goOS(), goArch())
	default:
		fmt.Fprintf(os.Stderr, "未知命令：%s（可用：serve scan doctor health backup import users progress version）\n", cmd)
		os.Exit(2)
	}
}

func isFlag(s string) bool { return len(s) > 0 && s[0] == '-' }

func goOS() string   { return runtime.GOOS }
func goArch() string { return runtime.GOARCH }

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv})) // 结构化 JSON（DEP-12）
}

// import 子命令注册在 main switch 之后（见 importCmd）。
