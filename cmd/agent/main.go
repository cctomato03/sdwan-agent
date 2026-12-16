// Command agent 是 SDWAN 节点侧 Agent：一次性入网、心跳、配置/证书同步，
// 并按配置托管 Nebula 进程。
//
// 令牌与私钥绝不打印到标准输出/日志；日志中的令牌一律脱敏。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cctomato03/sdwan-agent/internal/agent"
	"github.com/cctomato03/sdwan-agent/internal/config"
)

// 版本信息由构建参数注入（-ldflags "-X main.Version=... -X main.Commit=..."）。
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	if err := run(); err != nil {
		// 只输出错误本身：agent 包保证错误信息不包含令牌/私钥。
		fmt.Fprintf(os.Stderr, "agent 退出: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath   string
		verbose      bool
		sn           string
		enrollToken  string
		publicIP     string
		watch        time.Duration
		primary      string
		backup       string
		webListen    string
		deviceIDFile string
		setupPath    string
	)
	flag.StringVar(&configPath, "c", "config.yaml", "配置文件路径")
	flag.BoolVar(&verbose, "v", false, "输出调试日志")
	flag.StringVar(&sn, "sn", "", "节点序列号（默认读取 /etc/machine-id）")
	flag.StringVar(&enrollToken, "token", "", "一次性入网令牌（首次入网时使用，不会写入日志）")
	flag.StringVar(&publicIP, "public-ip", "", "节点对控制器可见的地址（默认自动探测）")
	flag.DurationVar(&watch, "netwatch-watch", 0, "独立运行主备链路探测并打印状态变化（如 10s），用于网络演练")
	flag.StringVar(&primary, "primary", "", "探测：主用接口")
	flag.StringVar(&backup, "backup", "", "探测：备用接口")
	flag.StringVar(&webListen, "web-listen", "", "设备本地管理界面监听地址（默认取配置 web_listen，0.0.0.0:8181）")
	flag.StringVar(&deviceIDFile, "device-id-file", "", "不可变设备标识文件（默认 /etc/sdwan/device-id）")
	flag.StringVar(&setupPath, "setup", "", "设备本地连接配置（默认 <state_dir>/setup.json）")
	showVersion := flag.Bool("version", false, "显示版本信息并退出")
	flag.Parse()

	if *showVersion {
		fmt.Printf("sdwan-agent %s (commit %s, built at %s)\n", version, commit, buildTime)
		return nil
	}

	if watch > 0 {
		return runNetwatchWatch(watch, primary, backup)
	}

	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	logBuf := agent.NewLogBuffer(500)
	logger := slog.New(agent.NewBufferHandler(
		slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}), logBuf))
	slog.SetDefault(logger)

	cfg, err := config.LoadAgent(configPath)
	if err != nil {
		return err
	}
	if cfg.ControllerURL == "" {
		// 仓库预安装/首次上电场景：控制器地址与令牌由现场通过本地 Web 配置。
		// 本地管理界面需要 Agent 进程保持运行，这里使用占位地址等待现场保存配置后重启。
		logger.Warn("未配置控制器地址，先启动本地管理界面等待现场配置")
		cfg.ControllerURL = "http://127.0.0.1:1"
	}
	if enrollToken == "" {
		enrollToken = cfg.EnrollToken
	}
	if publicIP == "" {
		publicIP = cfg.PublicIP
	}
	if webListen == "" {
		webListen = cfg.WebListen
	}
	if deviceIDFile == "" {
		deviceIDFile = cfg.DeviceIDFile
	}
	if setupPath == "" {
		setupPath = cfg.SetupPath
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	a, err := agent.New(agent.Config{
		ControllerURL:      cfg.ControllerURL,
		EnrollToken:        enrollToken,
		SN:                 sn,
		DataDir:            cfg.DataDir,
		NebulaBin:          cfg.NebulaBin,
		StateDir:           cfg.StateDir,
		PublicIP:           publicIP,
		ManageNebula:       cfg.ManageNebula,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
		HeartbeatInterval:  cfg.HeartbeatInterval,
		Interface:          cfg.Interface,
		BackupInterface:    cfg.BackupInterface,
		NetwatchInterval:   cfg.NetwatchInterval,
		DeviceIDFile:       deviceIDFile,
		SetupPath:          setupPath,
		WebListen:          webListen,
		WebPINFile:         cfg.WebPINFile,
		AgentVersion:       version,
		Logger:             logger,
		LogBuffer:          logBuf,
	})
	if err != nil {
		return err
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	if web, err := agent.NewWebServer(a, webListen); err != nil {
		logger.Warn("设备本地管理界面未启动", "error", err)
	} else if web != nil {
		go web.Start(runCtx)
	}
	// Agent 主循环因致命错误（例如设备尚未配置入网令牌）退出时，本地管理界面保持
	// 运行，供现场人员填写控制器地址与令牌后重启。
	for {
		err := a.Run(runCtx)
		if err == nil || ctx.Err() != nil {
			return err
		}
		logger.Error("Agent 主循环退出，等待本地管理界面重新配置", "error", err)
		if !sleepUnlessCanceled(ctx, 5*time.Second) {
			return nil
		}
	}
}

// runNetwatchWatch 独立运行主备链路探测，按 JSON 行输出状态变化，便于验收脚本断言。
// 不读取控制器配置、不发起任何控制面请求。
func runNetwatchWatch(d time.Duration, primary, backup string) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	nw := agent.NewNetwatch(primary, backup, 500*time.Millisecond, func(st agent.LinkState) {
		_ = enc.Encode(map[string]any{
			"interface": st.Interface,
			"address":   st.Address,
			"healthy":   st.Healthy,
			"backup":    st.Backup,
			"reason":    st.Reason,
		})
	})
	nw.Start(ctx)
	return nil
}

// sleepUnlessCanceled 等待 d；ctx 取消时返回 false。
func sleepUnlessCanceled(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
