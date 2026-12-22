package agent

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cctomato03/sdwan-agent/internal/host"
)

// currentRegistration 返回本地向导状态，并兼容通过配置文件或引导脚本
// 完成控制面入网的节点。后者无需重复经过本地注册页。
func (w *WebServer) currentRegistration() Registration {
	w.mu.Lock()
	reg := Registration{}
	if w.reg != nil {
		reg = *w.reg
	}
	w.mu.Unlock()
	if reg.Registered || !w.agent.IsEnrolled() {
		return reg
	}
	reg.Registered = true
	reg.ControllerURL = w.agent.cfg.ControllerURL
	return reg
}

// isRegistered 返回本地管理界面是否可以开放。
func (w *WebServer) isRegistered() bool {
	return w.currentRegistration().Registered
}

// registrationView 是注册页需要的公开信息（不含任何凭据）。
func (w *WebServer) registrationView() gin.H {
	reg := w.currentRegistration()
	hostname, _ := os.Hostname()
	// 设备标识实时按当前硬件解析（不读缓存文件），保证每台设备读到自己的标识。
	info := w.agent.DeviceIDInfo()
	out := gin.H{
		"registered":     reg.Registered,
		"deviceId":       info.ID,
		"deviceIdSource": info.Source,
		"hardware":       info.Hardware,
		"hostname":       hostname,
	}
	if reg.Registered {
		out["controllerUrl"] = reg.ControllerURL
		out["registeredAt"] = reg.RegisteredAt
		if reg.TokenHint != "" {
			out["tokenHint"] = reg.TokenHint
		}
	}
	return out
}

// handlePublicDeviceID 返回设备标识（无需登录）。
//
// 用于仓储入库/现场登记：直接读取硬件派生结果，不依赖任何落盘文件，
// 因此同一台设备刷机、重装或还原镜像后始终返回该设备自身的唯一标识。
func (w *WebServer) handlePublicDeviceID(c *gin.Context) {
	info := w.agent.DeviceIDInfo()
	hostname, _ := os.Hostname()
	ok(c, gin.H{
		"deviceId":       info.ID,
		"deviceIdSource": info.Source,
		"hardware":       info.Hardware,
		"hostname":       hostname,
	})
}

// handlePublicRegistration 返回注册状态（未注册时用于注册页展示 device-id）。
func (w *WebServer) handlePublicRegistration(c *gin.Context) {
	ok(c, w.registrationView())
}

// handlePublicRegister 提交控制器地址与一次性入网令牌完成注册。
//
// 未注册状态下本地平台只开放注册页与站点配置接口，其余接口一律 403。
func (w *WebServer) handlePublicRegister(c *gin.Context) {
	if w.isRegistered() {
		fail(c, http.StatusConflict, "设备已完成注册；如需更换控制器或令牌，请先回滚到未注册状态")
		return
	}
	var req struct {
		ControllerURL string `json:"controllerUrl"`
		EnrollToken   string `json:"enrollToken"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	rawURL := strings.TrimSpace(req.ControllerURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fail(c, http.StatusBadRequest, "控制器地址必须以 http:// 或 https:// 开头并包含主机名")
		return
	}
	token := strings.TrimSpace(req.EnrollToken)
	if token == "" {
		fail(c, http.StatusBadRequest, "入网令牌不能为空（控制面「节点管理 → 入网令牌」创建）")
		return
	}
	if len(token) < 16 || len(token) > 512 {
		fail(c, http.StatusBadRequest, "入网令牌长度不合法")
		return
	}

	normalized := strings.TrimRight(rawURL, "/")
	// 1) 先落 setup.json：Agent 重启后按此地址/令牌入网
	if err := SaveSetup(w.agent.cfg.SetupPath, &Setup{ControllerURL: normalized, EnrollToken: token}); err != nil {
		fail(c, http.StatusInternalServerError, "保存连接配置失败: "+err.Error())
		return
	}
	// 2) 再落注册状态：标记“现场已注册”，开放本地平台其余功能
	now := time.Now()
	reg := &Registration{
		Registered:    true,
		ControllerURL: normalized,
		TokenHint:     tokenHint(token),
		RegisteredAt:  &now,
		RegisteredBy:  clientIP(c.Request),
	}
	if err := SaveRegistration(w.agent.cfg.StateDir, reg); err != nil {
		fail(c, http.StatusInternalServerError, "保存注册状态失败: "+err.Error())
		return
	}
	w.mu.Lock()
	w.reg = reg
	w.mu.Unlock()

	if w.local != nil {
		ev := host.NewAuditEvent(host.AuditOperation)
		ev.Action = "device.register"
		ev.Detail = normalized + " token=" + reg.TokenHint
		ev.Result = "success"
		ev.Actor = "admin"
		ev.IP = clientIP(c.Request)
		w.local.RecordAudit(ev)
	}
	w.log.Info("设备已完成现场注册", "controller", normalized, "token", reg.TokenHint)
	ok(c, gin.H{"message": "注册成功，Agent 正在重启并申请入网", "registered": true})
	// 注册后重启 Agent，使其按新地址/令牌发起入网
	w.scheduleRestart()
}

// handleRollback 一键回滚到未注册状态（清除注册状态与入网凭据）。
//
// 需要当前登录口令确认，避免误操作；回滚后清除 setup.json、Agent 令牌状态与
// 各虚拟网络证书，Agent 重启后重新进入未注册状态，只显示注册页。
func (w *WebServer) handleRollback(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
		Confirm  string `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(req.Confirm) != "ROLLBACK" {
		fail(c, http.StatusBadRequest, "请输入 ROLLBACK 确认回滚")
		return
	}
	w.mu.Lock()
	current := w.pin
	w.mu.Unlock()
	if !equalSecret(strings.TrimSpace(req.Password), current) {
		w.recordLogin(clientIP(c.Request), "admin", "failed", "回滚确认口令不正确")
		unauthorized(c, "登录口令不正确")
		return
	}

	// 1) 清除注册状态：之后本地平台回到未注册闸门
	if err := ClearRegistration(w.agent.cfg.StateDir); err != nil {
		fail(c, http.StatusInternalServerError, "清除注册状态失败: "+err.Error())
		return
	}
	w.mu.Lock()
	w.reg = &Registration{}
	w.mu.Unlock()

	// 2) 清除连接配置与入网凭据，避免重启后仍按旧令牌入网
	_ = ClearSetup(w.agent.cfg.SetupPath)
	rollbackErr := w.agent.ResetEnrollment()

	if w.local != nil {
		ev := host.NewAuditEvent(host.AuditOperation)
		ev.Action = "device.rollback"
		ev.Detail = "回滚到未注册状态"
		ev.Result = "success"
		ev.Actor = "admin"
		ev.IP = clientIP(c.Request)
		w.local.RecordAudit(ev)
	}
	w.log.Warn("设备已回滚到未注册状态")
	msg := "已回滚到未注册状态，Agent 正在重启"
	if rollbackErr != nil {
		msg += "（凭据清理告警：" + rollbackErr.Error() + "）"
	}
	ok(c, gin.H{"message": msg, "registered": false})
	w.scheduleRestart()
}

// registrationRequired 未完成注册时只允许注册页相关接口。
func (w *WebServer) registrationRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !w.isRegistered() {
			// 未注册也允许自助修改口令（便于现场重置），其余接口一律 403
			if c.FullPath() != "/api/v1/agent/pin" {
				fail(c, http.StatusForbidden, "设备尚未完成注册，请先在注册页填写控制器地址与入网令牌")
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

// tokenHint 返回令牌的脱敏摘要，用于注册页回显。
func tokenHint(token string) string {
	token = strings.TrimSpace(token)
	if len(token) <= 8 {
		return "****"
	}
	return token[:4] + "…" + token[len(token)-4:]
}
