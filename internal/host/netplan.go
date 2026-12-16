package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const managedNetplanFile = "99-sdwan-local.yaml"

var ifaceNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,32}$`)

// NetplanFile 是 /etc/netplan 下的一个配置文件。
type NetplanFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// InterfaceConfig 是一个网卡或网桥的 netplan 配置。
type InterfaceConfig struct {
	Name   string         `json:"name"`
	Kind   string         `json:"kind"`
	Config map[string]any `json:"config"`
	Source string         `json:"source"`
}

// NetplanView 是 netplan 的只读视图。
type NetplanView struct {
	Dir       string            `json:"dir"`
	Available bool              `json:"available"`
	Version   int               `json:"version"`
	Renderer  string            `json:"renderer"`
	Files     []NetplanFile     `json:"files"`
	Ethernets []InterfaceConfig `json:"ethernets"`
	Bridges   []InterfaceConfig `json:"bridges"`
}

// Route 是一条路由表记录。
type Route struct {
	ID          string `json:"id"`
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Interface   string `json:"interface"`
	Metric      int    `json:"metric"`
	Table       string `json:"table"`
	Scope       string `json:"scope"`
	Protocol    string `json:"protocol"`
	Type        string `json:"type"`
	Managed     bool   `json:"managed"`
}

// RouteRequest 是新增/修改路由的请求。
type RouteRequest struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Interface   string `json:"interface"`
	Metric      int    `json:"metric"`
	Table       string `json:"table"`
	OnLink      bool   `json:"onLink"`
	// Old 仅修改时使用：要替换的旧路由。
	Old *Route `json:"old,omitempty"`
}

// BridgeView 是网桥信息。
type BridgeView struct {
	Name       string         `json:"name"`
	Addresses  []string       `json:"addresses"`
	Gateway    string         `json:"gateway"`
	State      string         `json:"state"`
	Interfaces []string       `json:"interfaces"`
	Config     map[string]any `json:"config"`
}

// NetplanView 读取并解析 netplan 配置。
func (m *Manager) NetplanView() (NetplanView, error) {
	dir := m.netplanDir
	view := NetplanView{Dir: dir, Available: m.netplanAvailable()}
	files, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return view, nil
		}
		return view, err
	}
	ethernets := map[string]map[string]any{}
	bridges := map[string]map[string]any{}
	for _, f := range files {
		if f.IsDir() || (!strings.HasSuffix(f.Name(), ".yaml") && !strings.HasSuffix(f.Name(), ".yml")) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			continue
		}
		view.Files = append(view.Files, NetplanFile{Name: f.Name(), Content: string(raw)})
		doc := map[string]any{}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			continue
		}
		net := mapAny(doc["network"])
		if net == nil {
			continue
		}
		if v, ok := net["version"].(int); ok && v > view.Version {
			view.Version = v
		}
		if v, ok := net["renderer"].(string); ok && view.Renderer == "" {
			view.Renderer = v
		}
		for name, cfg := range mapAny(net["ethernets"]) {
			ethernets[name] = mergeConfig(ethernets[name], mapAny(cfg), f.Name())
		}
		for name, cfg := range mapAny(net["bridges"]) {
			bridges[name] = mergeConfig(bridges[name], mapAny(cfg), f.Name())
		}
	}
	sort.Slice(view.Files, func(i, j int) bool { return view.Files[i].Name < view.Files[j].Name })
	view.Ethernets = toInterfaceList(ethernets, "ethernet")
	view.Bridges = toInterfaceList(bridges, "bridge")
	return view, nil
}

func mergeConfig(dst, src map[string]any, source string) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range src {
		dst[k] = v
	}
	dst["_source"] = source
	return dst
}

func toInterfaceList(m map[string]map[string]any, kind string) []InterfaceConfig {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]InterfaceConfig, 0, len(names))
	for _, name := range names {
		cfg := m[name]
		source := str(cfg["_source"])
		delete(cfg, "_source")
		out = append(out, InterfaceConfig{Name: name, Kind: kind, Config: cfg, Source: source})
	}
	return out
}

func mapAny(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if m, ok := v.(map[any]any); ok {
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[fmt.Sprint(k)] = normalizeAny(val)
		}
		return out
	}
	return nil
}

func normalizeAny(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeAny(val)
		}
		return out
	case map[string]any:
		for k, val := range x {
			x[k] = normalizeAny(val)
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = normalizeAny(val)
		}
		return x
	default:
		return v
	}
}

// SaveNetplanFile 保存一个 netplan 配置文件并校验 YAML。
func (m *Manager) SaveNetplanFile(name, content string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\`) || (!strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml")) {
		return fmt.Errorf("配置文件必须是不含路径的 .yaml/.yml 文件")
	}
	doc := map[string]any{}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("YAML 格式错误: %w", err)
	}
	net := mapAny(doc["network"])
	if net == nil {
		return fmt.Errorf("缺少 network 节点")
	}
	if _, ok := net["version"]; !ok {
		return fmt.Errorf("缺少 network.version")
	}
	if err := m.backupNetplan(); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(m.netplanDir, name), []byte(content), 0o600)
}

// DeleteNetplanFile 删除一个 netplan 配置文件（备份后）。
func (m *Manager) DeleteNetplanFile(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("非法文件名")
	}
	if err := m.backupNetplan(); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(m.netplanDir, name))
	if os.IsNotExist(err) {
		return fmt.Errorf("配置文件 %s 不存在", name)
	}
	return err
}

// UpdateInterface 更新/新增一个以太网或网桥配置到托管文件。
func (m *Manager) UpdateInterface(kind, name string, cfg map[string]any) error {
	if !ifaceNameRe.MatchString(name) {
		return fmt.Errorf("接口名称非法")
	}
	if kind != "ethernet" && kind != "bridge" {
		return fmt.Errorf("kind 必须是 ethernet 或 bridge")
	}
	doc, err := m.loadManagedDoc()
	if err != nil {
		return err
	}
	net := mapAny(doc["network"])
	section := "ethernets"
	if kind == "bridge" {
		section = "bridges"
	}
	sec := mapAny(net[section])
	if sec == nil {
		sec = map[string]any{}
		net[section] = sec
	}
	sec[name] = cfg
	return m.saveManagedDoc(doc)
}

// DeleteInterface 从托管文件中删除接口配置。
func (m *Manager) DeleteInterface(kind, name string) error {
	if kind != "ethernet" && kind != "bridge" {
		return fmt.Errorf("kind 必须是 ethernet 或 bridge")
	}
	doc, err := m.loadManagedDoc()
	if err != nil {
		return err
	}
	section := "ethernets"
	if kind == "bridge" {
		section = "bridges"
	}
	if net := mapAny(doc["network"]); net != nil {
		if sec := mapAny(net[section]); sec != nil {
			delete(sec, name)
		}
	}
	return m.saveManagedDoc(doc)
}

func (m *Manager) loadManagedDoc() (map[string]any, error) {
	path := filepath.Join(m.netplanDir, managedNetplanFile)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	doc := map[string]any{}
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("托管 netplan 文件损坏: %w", err)
		}
	}
	if mapAny(doc["network"]) == nil {
		doc["network"] = map[string]any{
			"version": 2, "renderer": "networkd",
			"ethernets": map[string]any{}, "bridges": map[string]any{},
		}
	}
	net := mapAny(doc["network"])
	if net["version"] == nil {
		net["version"] = 2
	}
	if net["ethernets"] == nil {
		net["ethernets"] = map[string]any{}
	}
	if net["bridges"] == nil {
		net["bridges"] = map[string]any{}
	}
	return doc, nil
}

func (m *Manager) saveManagedDoc(doc map[string]any) error {
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.netplanDir, 0o755); err != nil {
		return err
	}
	if err := m.backupNetplan(); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(m.netplanDir, managedNetplanFile), raw, 0o600)
}

func (m *Manager) backupNetplan() error {
	src := m.netplanDir
	entries, err := os.ReadDir(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	dst := filepath.Join(m.store.Dir(), "netplan-backup", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || (!strings.HasSuffix(e.Name(), ".yaml") && !strings.HasSuffix(e.Name(), ".yml")) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(dst, e.Name()), raw, 0o600)
	}
	return nil
}

// ApplyNetplan 让 netplan 配置生效。
func (m *Manager) ApplyNetplan() (string, error) {
	if !m.netplanAvailable() {
		return "", fmt.Errorf("当前系统未安装 netplan，配置已保存但无法自动生效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var out strings.Builder
	bin, err := m.resolveNetplan()
	if err != nil {
		return "", err
	}
	for _, args := range [][]string{{"generate"}, {"apply"}} {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "NETPLAN_CONFIG_ROOT="+m.netplanDir)
		raw, err := cmd.CombinedOutput()
		out.Write(raw)
		if err != nil {
			// 容器/无 systemd 环境无法执行 netplan apply（需要 systemctl daemon-reload），
			// 回退为按 netplan 配置直接调用 ip 命令应用，保证界面修改可以生效。
			if len(args) == 1 && args[0] == "apply" {
				if fb, fbErr := m.applyNetplanDirect(); fbErr == nil {
					out.WriteString("\n[fallback] systemd 不可用，已通过 ip 命令直接应用 netplan 配置\n")
					out.WriteString(fb)
					return strings.TrimSpace(out.String()), nil
				}
			}
			return strings.TrimSpace(out.String()), fmt.Errorf("netplan %s 失败: %w", strings.Join(args, " "), err)
		}
	}
	return strings.TrimSpace(out.String()), nil
}

// applyNetplanDirect 是不具备 systemd/networkd 时的降级应用路径：
// 只处理界面支持的主要字段（静态地址、网关、路由、网桥成员与 STP），
// DHCP 等依赖 networkd 的特性仍需 systemd 环境生效。
func (m *Manager) applyNetplanDirect() (string, error) {
	view, err := m.NetplanView()
	if err != nil {
		return "", err
	}
	var out strings.Builder
	run := func(args ...string) error {
		raw, err := exec.Command("ip", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("ip %s: %s", strings.Join(args, " "), strings.TrimSpace(string(raw)))
		}
		return nil
	}
	linkExists := func(name string) bool {
		return exec.Command("ip", "link", "show", "dev", name).Run() == nil
	}
	applyAddr := func(name string, cfg map[string]any) error {
		addrs := stringList(cfg["addresses"])
		if len(addrs) > 0 {
			_ = run("addr", "flush", "dev", name, "scope", "global")
			for _, a := range addrs {
				if strings.Contains(a, ":") {
					continue
				}
				if err := run("addr", "add", a, "dev", name); err != nil {
					return err
				}
			}
		}
		if gw := str(cfg["gateway4"]); gw != "" {
			if err := run("route", "replace", "default", "via", gw, "dev", name); err != nil {
				return err
			}
		}
		for _, raw := range listAny(cfg["routes"]) {
			r := mapAny(raw)
			if r == nil {
				continue
			}
			args := []string{"route", "replace"}
			to := str(r["to"])
			if to == "" {
				to = "default"
			}
			args = append(args, to)
			if via := str(r["via"]); via != "" {
				args = append(args, "via", via)
			}
			args = append(args, "dev", name)
			if metric := int(num(r["metric"])); metric > 0 {
				args = append(args, "metric", fmt.Sprint(metric))
			}
			if table := str(r["table"]); table != "" && table != "main" {
				args = append(args, "table", table)
			}
			if err := run(args...); err != nil {
				return err
			}
		}
		return run("link", "set", "dev", name, "up")
	}
	for _, e := range view.Ethernets {
		if !linkExists(e.Name) {
			continue
		}
		if err := applyAddr(e.Name, e.Config); err != nil {
			return out.String(), err
		}
		out.WriteString("已应用接口 " + e.Name + "\n")
	}
	for _, b := range view.Bridges {
		if !linkExists(b.Name) {
			if err := run("link", "add", "name", b.Name, "type", "bridge"); err != nil {
				return out.String(), err
			}
		}
		for _, port := range stringList(b.Config["interfaces"]) {
			if linkExists(port) {
				if err := run("link", "set", "dev", port, "master", b.Name); err != nil {
					return out.String(), err
				}
			}
		}
		if params := mapAny(b.Config["parameters"]); params != nil {
			if stp, ok := params["stp"]; ok {
				state := "0"
				if boolValue(stp) {
					state = "1"
				}
				_ = run("link", "set", "dev", b.Name, "type", "bridge", "stp_state", state)
			}
		}
		if err := applyAddr(b.Name, b.Config); err != nil {
			return out.String(), err
		}
		out.WriteString("已应用网桥 " + b.Name + "\n")
	}
	return out.String(), nil
}

func stringList(v any) []string {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := str(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	}
	return nil
}

func (m *Manager) netplanAvailable() bool {
	_, err := m.resolveNetplan()
	return err == nil
}

// resolveNetplan 每次解析 netplan 可执行文件，安装后无需重启 Agent 即可用。
func (m *Manager) resolveNetplan() (string, error) {
	if m.netplanBin != "" {
		if p, err := exec.LookPath(m.netplanBin); err == nil {
			return p, nil
		}
	}
	p, err := exec.LookPath("netplan")
	if err != nil {
		return "", fmt.Errorf("netplan 未安装")
	}
	m.netplanBin = p
	return p, nil
}

// Routes 返回系统路由表。
func (m *Manager) Routes() ([]Route, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "route", "show").Output()
	if err == nil {
		var rows []map[string]any
		if json.Unmarshal(raw, &rows) == nil {
			out := make([]Route, 0, len(rows))
			managed := m.managedRouteKeys()
			for _, r := range rows {
				rt := Route{
					Destination: str(r["dst"]), Gateway: str(r["gateway"]),
					Interface: str(r["dev"]), Metric: int(num(r["metric"])),
					Table: str(r["table"]), Scope: str(r["scope"]),
					Protocol: str(r["protocol"]), Type: str(r["type"]),
				}
				if rt.Destination == "" {
					rt.Destination = "default"
				}
				if rt.Table == "" {
					rt.Table = "main"
				}
				rt.ID = routeKey(rt)
				rt.Managed = managed[routeKey(rt)]
				out = append(out, rt)
			}
			return out, nil
		}
	}
	// 旧内核/精简系统回退为文本解析。
	raw, err = exec.CommandContext(ctx, "ip", "route", "show").Output()
	if err != nil {
		return nil, err
	}
	var out []Route
	managed := m.managedRouteKeys()
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		r := Route{Destination: fields[0], Table: "main"}
		for i := 1; i < len(fields); i++ {
			switch fields[i] {
			case "via":
				if i+1 < len(fields) {
					r.Gateway = fields[i+1]
				}
			case "dev":
				if i+1 < len(fields) {
					r.Interface = fields[i+1]
				}
			case "metric":
				if i+1 < len(fields) {
					r.Metric = int(num(fields[i+1]))
				}
			case "proto":
				if i+1 < len(fields) {
					r.Protocol = fields[i+1]
				}
			}
		}
		r.ID = routeKey(r)
		r.Managed = managed[r.ID]
		out = append(out, r)
	}
	return out, nil
}

func routeKey(r Route) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s", r.Destination, r.Gateway, r.Interface, r.Metric, r.Table)
}

func (m *Manager) managedRouteKeys() map[string]bool {
	out := map[string]bool{}
	view, err := m.NetplanView()
	if err != nil {
		return out
	}
	for _, iface := range append(view.Ethernets, view.Bridges...) {
		for _, raw := range listAny(iface.Config["routes"]) {
			r := mapAny(raw)
			if r == nil {
				continue
			}
			rt := Route{
				Destination: str(r["to"]), Gateway: str(r["via"]),
				Interface: iface.Name, Metric: int(num(r["metric"])), Table: str(r["table"]),
			}
			if rt.Table == "" {
				rt.Table = "main"
			}
			out[routeKey(rt)] = true
		}
	}
	return out
}

func listAny(v any) []any {
	if v == nil {
		return nil
	}
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

// AddRoute 新增静态路由：直接生效并写入 netplan 托管文件。
func (m *Manager) AddRoute(req RouteRequest) error {
	req.Destination = strings.TrimSpace(req.Destination)
	req.Gateway = strings.TrimSpace(req.Gateway)
	req.Interface = strings.TrimSpace(req.Interface)
	if req.Destination == "" || req.Interface == "" {
		return fmt.Errorf("目的网段和接口不能为空")
	}
	if !ifaceNameRe.MatchString(req.Interface) {
		return fmt.Errorf("接口名称非法")
	}
	if req.Table == "" {
		req.Table = "main"
	}
	args := []string{"route", "replace", req.Destination}
	if req.Gateway != "" {
		args = append(args, "via", req.Gateway)
	}
	args = append(args, "dev", req.Interface)
	if req.Metric > 0 {
		args = append(args, "metric", fmt.Sprint(req.Metric))
	}
	if req.Table != "" && req.Table != "main" {
		args = append(args, "table", req.Table)
	}
	if err := runIP(args...); err != nil {
		return err
	}
	return m.persistRoute(req, nil)
}

// UpdateRoute 替换一条静态路由。
func (m *Manager) UpdateRoute(req RouteRequest) error {
	if req.Old == nil {
		return fmt.Errorf("缺少旧路由信息")
	}
	if err := m.DeleteRoute(*req.Old); err != nil {
		return err
	}
	return m.AddRoute(req)
}

// DeleteRoute 删除一条静态路由并同步 netplan。
func (m *Manager) DeleteRoute(rt Route) error {
	args := []string{"route", "del", rt.Destination}
	if rt.Gateway != "" {
		args = append(args, "via", rt.Gateway)
	}
	if rt.Interface != "" {
		args = append(args, "dev", rt.Interface)
	}
	if rt.Metric > 0 {
		args = append(args, "metric", fmt.Sprint(rt.Metric))
	}
	if rt.Table != "" && rt.Table != "main" {
		args = append(args, "table", rt.Table)
	}
	persisted := m.managedRouteKeys()[routeKey(rt)]
	if err := runIP(args...); err != nil {
		// 内核中不存在也继续清理 netplan，保证配置一致。
		if !strings.Contains(err.Error(), "No such process") && !strings.Contains(err.Error(), "not found") {
			return err
		}
	}
	if !persisted && !rt.Managed {
		// 系统/内核路由不在 netplan 中，只删除运行时表项，避免写入空接口配置。
		return nil
	}
	return m.persistRoute(RouteRequest{}, &rt)
}

func runIP(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("ip %s 失败: %s", strings.Join(args, " "), msg)
	}
	return nil
}

func (m *Manager) persistRoute(add RouteRequest, del *Route) error {
	doc, err := m.loadManagedDoc()
	if err != nil {
		return err
	}
	net := mapAny(doc["network"])
	section := "ethernets"
	ifaceName := add.Interface
	if del != nil {
		ifaceName = del.Interface
	}
	if br := mapAny(net["bridges"]); br != nil {
		if _, ok := br[ifaceName]; ok {
			section = "bridges"
		}
	}
	sec := mapAny(net[section])
	if sec == nil {
		sec = map[string]any{}
		net[section] = sec
	}
	cfg := mapAny(sec[ifaceName])
	if cfg == nil {
		cfg = map[string]any{}
		sec[ifaceName] = cfg
	}
	routes := listAny(cfg["routes"])
	if del != nil {
		key := routeKey(*del)
		kept := make([]any, 0, len(routes))
		for _, raw := range routes {
			r := mapAny(raw)
			rt := Route{Destination: str(r["to"]), Gateway: str(r["via"]), Interface: ifaceName,
				Metric: int(num(r["metric"])), Table: str(r["table"])}
			if rt.Table == "" {
				rt.Table = "main"
			}
			if routeKey(rt) != key {
				kept = append(kept, raw)
			}
		}
		routes = kept
	} else {
		r := map[string]any{"to": add.Destination}
		if add.Gateway != "" {
			r["via"] = add.Gateway
		}
		if add.Metric > 0 {
			r["metric"] = add.Metric
		}
		if add.Table != "" && add.Table != "main" {
			r["table"] = add.Table
		}
		if add.OnLink {
			r["on-link"] = true
		}
		routes = append(routes, r)
	}
	if len(routes) == 0 {
		delete(cfg, "routes")
	} else {
		cfg["routes"] = routes
	}
	return m.saveManagedDoc(doc)
}

// Bridges 返回系统网桥及 netplan 配置。
func (m *Manager) Bridges() ([]BridgeView, error) {
	view, err := m.NetplanView()
	if err != nil {
		return nil, err
	}
	byName := map[string]BridgeView{}
	for _, b := range view.Bridges {
		byName[b.Name] = BridgeView{Name: b.Name, Config: b.Config}
	}
	// 读取内核中的网桥状态。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "link", "show", "type", "bridge").Output()
	if err == nil {
		var links []map[string]any
		if json.Unmarshal(raw, &links) == nil {
			for _, link := range links {
				name := str(link["ifname"])
				b := byName[name]
				b.Name = name
				b.State = str(link["operstate"])
				b.Interfaces = bridgePorts(name)
				b.Addresses, b.Gateway = linkAddr(name)
				byName[name] = b
			}
		}
	}
	out := make([]BridgeView, 0, len(byName))
	gws := defaultGateways()
	for _, b := range byName {
		if b.Addresses == nil {
			b.Addresses, _ = linkAddr(b.Name)
		}
		b.Gateway = gws[b.Name]
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func bridgePorts(name string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "link", "show", "master", name).Output()
	if err != nil {
		return nil
	}
	var links []map[string]any
	if json.Unmarshal(raw, &links) != nil {
		return nil
	}
	out := make([]string, 0, len(links))
	for _, l := range links {
		out = append(out, str(l["ifname"]))
	}
	return out
}

func linkAddr(name string) ([]string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "addr", "show", "dev", name).Output()
	if err != nil {
		return nil, ""
	}
	var links []map[string]any
	if json.Unmarshal(raw, &links) != nil || len(links) == 0 {
		return nil, ""
	}
	var addrs []string
	for _, a := range listAny(links[0]["addr_info"]) {
		m := mapAny(a)
		if m == nil {
			continue
		}
		if fam := str(m["family"]); fam != "" && fam != "inet" {
			continue
		}
		ip := str(m["local"])
		if ip == "" {
			continue
		}
		prefix := int(num(m["prefixlen"]))
		addrs = append(addrs, fmt.Sprintf("%s/%d", ip, prefix))
	}
	return addrs, ""
}

// SaveBridge 新增/修改网桥。
func (m *Manager) SaveBridge(name string, cfg map[string]any) error {
	if err := m.UpdateInterface("bridge", name, cfg); err != nil {
		return err
	}
	_, err := m.ApplyNetplan()
	return err
}

// DeleteBridge 删除网桥配置并尝试删除内核网桥。
func (m *Manager) DeleteBridge(name string) error {
	if err := m.DeleteInterface("bridge", name); err != nil {
		return err
	}
	_, err := m.ApplyNetplan()
	// 无论 netplan 是否成功，都确保内核中的网桥被删除；不存在时忽略错误。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "ip", "link", "del", name).Run()
	return err
}

// writeFileAtomic 原子写入文件。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// InterfaceView 是网卡配置与运行状态。
type InterfaceView struct {
	Name       string         `json:"name"`
	MAC        string         `json:"mac"`
	MTU        int            `json:"mtu"`
	State      string         `json:"state"`
	Physical   bool           `json:"physical"`
	Addresses  []string       `json:"addresses"`
	Gateway    string         `json:"gateway"`
	DHCP4      bool           `json:"dhcp4"`
	Config     map[string]any `json:"config"`
	Source     string         `json:"source"`
	HasNetplan bool           `json:"hasNetplan"`
}

// Interfaces 返回系统网卡及其 netplan 配置。
func (m *Manager) Interfaces() ([]InterfaceView, error) {
	view, err := m.NetplanView()
	if err != nil {
		return nil, err
	}
	np := map[string]InterfaceConfig{}
	for _, e := range view.Ethernets {
		np[e.Name] = e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "addr", "show").Output()
	if err != nil {
		return nil, err
	}
	var links []map[string]any
	if err := json.Unmarshal(raw, &links); err != nil {
		return nil, err
	}
	gws := defaultGateways()
	out := make([]InterfaceView, 0, len(links))
	for _, link := range links {
		name := str(link["ifname"])
		if name == "" || name == "lo" {
			continue
		}
		iv := InterfaceView{
			Name: name, MAC: str(link["address"]), MTU: int(num(link["mtu"])),
			State: str(link["operstate"]), Physical: isPhysicalName(name),
			Gateway: gws[name],
		}
		for _, a := range listAny(link["addr_info"]) {
			am := mapAny(a)
			if am == nil || str(am["family"]) != "inet" {
				continue
			}
			iv.Addresses = append(iv.Addresses, fmt.Sprintf("%s/%d", str(am["local"]), int(num(am["prefixlen"]))))
		}
		if cfg, ok := np[name]; ok {
			iv.Config = cfg.Config
			iv.Source = cfg.Source
			iv.HasNetplan = true
			iv.DHCP4 = boolValue(cfg.Config["dhcp4"])
		}
		out = append(out, iv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func isPhysicalName(name string) bool {
	if strings.HasPrefix(name, "sdw") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") ||
		strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "tun") ||
		strings.HasPrefix(name, "tap") {
		return false
	}
	return true
}

func boolValue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "yes" || x == "1"
	case int:
		return x != 0
	}
	return false
}

func defaultGateways() map[string]string {
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ip", "-j", "route", "show", "default").Output()
	if err != nil {
		return out
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil {
		return out
	}
	for _, r := range rows {
		if dev, gw := str(r["dev"]), str(r["gateway"]); dev != "" && gw != "" {
			out[dev] = gw
		}
	}
	return out
}
