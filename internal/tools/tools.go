//go:build tools

// Package tools 固定构建期依赖：发布脚本会编译 go.mod 中的 nebula 命令，
// 但该命令包不被业务代码 import，go mod tidy 看不到它的传递依赖。
// 这里以 tools 标签显式引用其核心包，保证 go.sum 完整。
package tools

import (
	_ "github.com/slackhq/nebula"
	_ "github.com/slackhq/nebula/config"
	_ "github.com/slackhq/nebula/logging"
	_ "github.com/slackhq/nebula/overlay"
	_ "github.com/slackhq/nebula/pkclient"
	_ "github.com/slackhq/nebula/sshd"
	_ "github.com/slackhq/nebula/util"
)
