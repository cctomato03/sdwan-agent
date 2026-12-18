package agent

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cctomato03/sdwan-agent/internal/host"
)

// accessLogMiddleware 记录所有 API 访问日志（静态资源不记）。
func (w *WebServer) accessLogMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if w.local == nil || !strings.HasPrefix(c.Request.URL.Path, "/api/") {
			return
		}
		path := c.FullPath()
		if path == "" {
			path = c.Request.URL.Path
		}
		ev := host.NewAuditEvent(host.AuditAccess)
		ev.Method = c.Request.Method
		ev.Path = path
		ev.Status = c.Writer.Status()
		ev.LatencyMS = time.Since(start).Milliseconds()
		ev.IP = clientIP(c.Request)
		ev.Actor = "admin"
		ev.Result = "success"
		if ev.Status >= 400 {
			ev.Result = "failed"
		}
		ev.Message = c.Request.Method + " " + path
		w.local.RecordAudit(ev)
	}
}

func (w *WebServer) auditOp(action, detail, result string) {
	if w.local == nil {
		return
	}
	ev := host.NewAuditEvent(host.AuditOperation)
	ev.Action = action
	ev.Detail = detail
	ev.Result = result
	ev.Actor = "admin"
	ev.IP = "local"
	w.local.RecordAudit(ev)
}

// registerHostRoutes 注册主机管理、网络管理与设备管理接口。
func (w *WebServer) registerHostRoutes(auth *gin.RouterGroup) {
	auth.POST("/agent/rollback", w.handleRollback)

	auth.GET("/agent/host/overview", w.handleHostOverview)
	auth.GET("/agent/host/hardware", w.handleHostHardware)
	auth.GET("/agent/host/monitor/config", w.handleMonitorConfigGet)
	auth.PUT("/agent/host/monitor/config", w.handleMonitorConfigSet)
	auth.GET("/agent/host/monitor/data", w.handleMonitorData)
	auth.GET("/agent/host/audit", w.handleAudit)
	auth.GET("/agent/host/settings", w.handleSettingsGet)
	auth.PUT("/agent/host/settings/time", w.handleSetTime)
	auth.PUT("/agent/host/settings/timezone", w.handleSetTimezone)
	auth.PUT("/agent/host/settings/ntp", w.handleSetNTP)
	auth.PUT("/agent/host/settings/hostname", w.handleSetHostname)
	auth.PUT("/agent/host/settings/dns", w.handleSetDNS)
	auth.GET("/agent/host/alerts/config", w.handleAlertConfigGet)
	auth.PUT("/agent/host/alerts/config", w.handleAlertConfigSet)
	auth.GET("/agent/host/alerts/records", w.handleAlertRecords)
	auth.POST("/agent/host/tools/run", w.handleToolRun)
	auth.GET("/agent/host/network-status", w.handleNetworkStatus)

	auth.GET("/agent/net/interfaces", w.handleInterfaces)
	auth.GET("/agent/net/netplan", w.handleNetplan)
	auth.PUT("/agent/net/netplan/file", w.handleNetplanFileSave)
	auth.DELETE("/agent/net/netplan/file", w.handleNetplanFileDelete)
	auth.POST("/agent/net/netplan/apply", w.handleNetplanApply)
	auth.PUT("/agent/net/interface", w.handleInterfaceSave)
	auth.DELETE("/agent/net/interface", w.handleInterfaceDelete)
	auth.GET("/agent/net/routes", w.handleNetRoutes)
	auth.POST("/agent/net/routes", w.handleRouteAdd)
	auth.PUT("/agent/net/routes", w.handleRouteUpdate)
	auth.DELETE("/agent/net/routes", w.handleRouteDelete)
	auth.GET("/agent/net/bridges", w.handleBridges)
	auth.POST("/agent/net/bridges", w.handleBridgeSave)
	auth.PUT("/agent/net/bridges", w.handleBridgeSave)
	auth.DELETE("/agent/net/bridges", w.handleBridgeDelete)
}

func (w *WebServer) handleHostOverview(c *gin.Context) {
	ok(c, w.local.Overview())
}

func (w *WebServer) handleHostHardware(c *gin.Context) {
	minutes, _ := strconv.Atoi(c.Query("minutes"))
	ok(c, gin.H{"history": w.local.HardwareHistory(minutes), "current": w.local.Overview().Current})
}

func (w *WebServer) handleMonitorConfigGet(c *gin.Context) {
	ok(c, w.local.GetMonitorConfig())
}

func (w *WebServer) handleMonitorConfigSet(c *gin.Context) {
	var cfg host.MonitorConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if cfg.IntervalMinutes < 1 || cfg.IntervalMinutes > 1440 {
		fail(c, http.StatusBadRequest, "采集间隔必须在 1～1440 分钟之间")
		return
	}
	if cfg.RetentionDays < 1 || cfg.RetentionDays > 365 {
		fail(c, http.StatusBadRequest, "保留天数必须在 1～365 天之间")
		return
	}
	if err := w.local.SetMonitorConfig(cfg); err != nil {
		fail(c, http.StatusInternalServerError, "保存监控配置失败: "+err.Error())
		return
	}
	w.auditOp("monitor.config", "更新系统监控参数", "success")
	ok(c, w.local.GetMonitorConfig())
}

func (w *WebServer) handleMonitorData(c *gin.Context) {
	ok(c, gin.H{"list": w.local.MonitorData(c.Query("start"), c.Query("end"))})
}

func (w *WebServer) handleAudit(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("pageSize"))
	rows, total := w.local.QueryAudit(c.Query("type"), c.Query("start"), c.Query("end"), c.Query("keyword"), page, pageSize)
	ok(c, gin.H{"list": rows, "total": total, "page": page, "pageSize": pageSize})
}

func (w *WebServer) handleSettingsGet(c *gin.Context) {
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleSetTime(c *gin.Context) {
	var req struct {
		Time string `json:"time"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetTime(req.Time); err != nil {
		w.auditOp("system.time", req.Time, "failed")
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleSetTimezone(c *gin.Context) {
	var req struct {
		Timezone string `json:"timezone"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetTimezone(req.Timezone); err != nil {
		w.auditOp("system.timezone", req.Timezone, "failed")
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleSetNTP(c *gin.Context) {
	var req struct {
		Enabled bool     `json:"enabled"`
		Servers []string `json:"servers"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetNTP(req.Enabled, req.Servers); err != nil {
		w.auditOp("system.ntp", strings.Join(req.Servers, ","), "failed")
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleSetHostname(c *gin.Context) {
	var req struct {
		Hostname string `json:"hostname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetHostname(req.Hostname); err != nil {
		w.auditOp("system.hostname", req.Hostname, "failed")
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleSetDNS(c *gin.Context) {
	var req struct {
		Servers []string `json:"servers"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetDNS(req.Servers); err != nil {
		w.auditOp("system.dns", strings.Join(req.Servers, ","), "failed")
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, w.local.SystemSettings())
}

func (w *WebServer) handleAlertConfigGet(c *gin.Context) {
	ok(c, w.local.GetAlertConfig())
}

func (w *WebServer) handleAlertConfigSet(c *gin.Context) {
	var cfg host.AlertConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SetAlertConfig(cfg); err != nil {
		fail(c, http.StatusInternalServerError, "保存告警配置失败: "+err.Error())
		return
	}
	w.auditOp("alert.config", "更新运行告警配置", "success")
	ok(c, w.local.GetAlertConfig())
}

func (w *WebServer) handleAlertRecords(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("pageSize"))
	rows, total := w.local.AlertRecords(c.Query("type"), c.Query("start"), c.Query("end"), page, pageSize)
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	ok(c, gin.H{"list": rows, "total": total, "page": page, "pageSize": pageSize})
}

func (w *WebServer) handleToolRun(c *gin.Context) {
	var req struct {
		Tool       string   `json:"tool"`
		Args       []string `json:"args"`
		TimeoutSec int      `json:"timeoutSec"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	ok(c, w.local.RunTool(req.Tool, req.Args, req.TimeoutSec))
}

func (w *WebServer) handleNetworkStatus(c *gin.Context) {
	ok(c, w.local.NetworkStatus())
}

func (w *WebServer) handleInterfaces(c *gin.Context) {
	list, err := w.local.Interfaces()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list})
}

func (w *WebServer) handleNetplan(c *gin.Context) {
	view, err := w.local.NetplanView()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, view)
}

func (w *WebServer) handleNetplanFileSave(c *gin.Context) {
	var req struct {
		Name    string `json:"name"`
		Content string `json:"content"`
		Apply   *bool  `json:"apply"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SaveNetplanFile(req.Name, req.Content); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	resp := gin.H{"saved": true, "applied": false, "message": "配置已保存"}
	if apply(req.Apply) {
		out, err := w.local.ApplyNetplan()
		resp["output"] = out
		if err != nil {
			resp["message"] = "配置已保存，但生效失败：" + err.Error()
			w.auditOp("netplan.file", req.Name, "saved-not-applied")
		} else {
			resp["applied"] = true
			resp["message"] = "配置已保存并生效"
			w.auditOp("netplan.file", req.Name, "success")
		}
	}
	ok(c, resp)
}

func (w *WebServer) handleNetplanFileDelete(c *gin.Context) {
	var req struct {
		Name  string `json:"name"`
		Apply *bool  `json:"apply"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.DeleteNetplanFile(req.Name); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	resp := gin.H{"deleted": true, "applied": false}
	if apply(req.Apply) {
		out, err := w.local.ApplyNetplan()
		resp["output"] = out
		resp["applied"] = err == nil
		if err != nil {
			resp["message"] = "文件已删除，但生效失败：" + err.Error()
		}
	}
	w.auditOp("netplan.file.delete", req.Name, "success")
	ok(c, resp)
}

func (w *WebServer) handleNetplanApply(c *gin.Context) {
	out, err := w.local.ApplyNetplan()
	if err != nil {
		w.auditOp("netplan.apply", "应用 netplan 配置", "failed")
		ok(c, gin.H{"applied": false, "output": out, "message": "配置已生成，但生效失败：" + err.Error()})
		return
	}
	w.auditOp("netplan.apply", "应用 netplan 配置", "success")
	ok(c, gin.H{"applied": true, "output": out, "message": "配置已生效"})
}

func (w *WebServer) handleInterfaceSave(c *gin.Context) {
	var req struct {
		Kind   string         `json:"kind"`
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
		Apply  *bool          `json:"apply"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.UpdateInterface(req.Kind, req.Name, req.Config); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	resp := gin.H{"saved": true, "applied": false, "message": "配置已保存"}
	if apply(req.Apply) {
		out, err := w.local.ApplyNetplan()
		resp["output"] = out
		if err != nil {
			resp["message"] = "配置已保存，但生效失败：" + err.Error()
			w.auditOp("net.interface", req.Kind+"/"+req.Name, "saved-not-applied")
		} else {
			resp["applied"] = true
			resp["message"] = "配置已保存并生效"
			w.auditOp("net.interface", req.Kind+"/"+req.Name, "success")
		}
	}
	ok(c, resp)
}

func (w *WebServer) handleInterfaceDelete(c *gin.Context) {
	var req struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Apply *bool  `json:"apply"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.DeleteInterface(req.Kind, req.Name); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	resp := gin.H{"deleted": true, "applied": false}
	if apply(req.Apply) {
		out, err := w.local.ApplyNetplan()
		resp["output"] = out
		resp["applied"] = err == nil
		if err != nil {
			resp["message"] = "配置已删除，但生效失败：" + err.Error()
		}
	}
	w.auditOp("net.interface.delete", req.Kind+"/"+req.Name, "success")
	ok(c, resp)
}

func (w *WebServer) handleNetRoutes(c *gin.Context) {
	list, err := w.local.Routes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list})
}

func (w *WebServer) handleRouteAdd(c *gin.Context) {
	var req host.RouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.AddRoute(req); err != nil {
		w.auditOp("net.route.add", req.Destination, "failed")
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	w.auditOp("net.route.add", req.Destination, "success")
	ok(c, gin.H{"message": "路由已添加并持久化"})
}

func (w *WebServer) handleRouteUpdate(c *gin.Context) {
	var req host.RouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.UpdateRoute(req); err != nil {
		w.auditOp("net.route.update", req.Destination, "failed")
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	w.auditOp("net.route.update", req.Destination, "success")
	ok(c, gin.H{"message": "路由已修改并持久化"})
}

func (w *WebServer) handleRouteDelete(c *gin.Context) {
	var rt host.Route
	if err := c.ShouldBindJSON(&rt); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.DeleteRoute(rt); err != nil {
		w.auditOp("net.route.delete", rt.Destination, "failed")
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	w.auditOp("net.route.delete", rt.Destination, "success")
	ok(c, gin.H{"message": "路由已删除"})
}

func (w *WebServer) handleBridges(c *gin.Context) {
	list, err := w.local.Bridges()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list})
}

func (w *WebServer) handleBridgeSave(c *gin.Context) {
	var req struct {
		Name   string         `json:"name"`
		Config map[string]any `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.SaveBridge(req.Name, req.Config); err != nil {
		w.auditOp("net.bridge", req.Name, "failed")
		fail(c, http.StatusBadRequest, "配置已保存，但生效失败："+err.Error())
		return
	}
	w.auditOp("net.bridge", req.Name, "success")
	ok(c, gin.H{"message": "网桥配置已保存并生效"})
}

func (w *WebServer) handleBridgeDelete(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := w.local.DeleteBridge(req.Name); err != nil {
		w.auditOp("net.bridge.delete", req.Name, "failed")
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	w.auditOp("net.bridge.delete", req.Name, "success")
	ok(c, gin.H{"message": "网桥已删除"})
}

func apply(v *bool) bool {
	return v == nil || *v
}
