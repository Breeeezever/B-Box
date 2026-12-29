package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"vpskit/internal/model"
)

func choice(label, def string, allowed ...string) string {
	for {
		v := strings.ToLower(ask(label, def))
		for _, item := range allowed {
			if v == item {
				return v
			}
		}
		fmt.Println("请选择", strings.Join(allowed, " / "))
	}
}

func required(label, def string) string {
	for {
		if v := ask(label, def); v != "" {
			return v
		}
		fmt.Println("此项必填。")
	}
}

func setupPort(label string, def int) int {
	for {
		if p, err := strconv.Atoi(ask(label, strconv.Itoa(def))); err == nil && p >= 1 && p <= 65535 {
			return p
		}
		fmt.Println("请输入 1–65535 的端口。")
	}
}

func protocolName(kind string) string {
	switch kind {
	case "reality":
		return "VLESS + REALITY Vision"
	case "anytls":
		return "AnyTLS + REALITY"
	case "hy2":
		return "Hysteria2"
	case "ws":
		return "VLESS WebSocket + TLS"
	case "subscription":
		return "HTTPS 订阅"
	default:
		return kind
	}
}

// quickSetup collects a fresh candidate without changing the init defaults.
func quickSetup(base *model.State) (*model.State, error) {
	s := model.Clone(base)
	fmt.Println("首次部署 · 单节点速配。多协议与高级参数可通过 vpskit configure --advanced 配置。")
	nat := choice("网络环境 public 公网 / nat 服务商端口映射", "public", "public", "nat") == "nat"
	s.Server = required("客户端连接地址（公网 IP 或域名，NAT 请填服务商提供的公网入口）", "")
	kind := choice("节点 reality VLESS + REALITY Vision / anytls AnyTLS + REALITY / hy2 Hysteria2", "reality", "reality", "anytls", "hy2")
	for k, n := range s.Nodes {
		n.Enabled = k == kind
	}
	s.Subscription = nil
	s.CertificateMode = ""
	n := s.Nodes[kind]
	transport := "TCP"
	if kind == "hy2" {
		transport = "UDP"
		fmt.Println("Hysteria2 需要 UDP 入站。NAT 小机须有服务商提供的 UDP 映射。")
	}
	n.Port = setupPort("本机 "+transport+" 监听端口", n.Port)
	if nat {
		n.ExternalPort = setupPort("服务商提供的公网 "+transport+" 端口", n.Port)
	}
	if kind == "reality" || kind == "anytls" {
		mode := choice("REALITY 目标 external 外部 TLS 站点 / self 自有域名和本机 TLS 站点", "external", "external", "self")
		if mode == "external" {
			fmt.Println("外部目标需要可从 VPS 到达，支持 TLS 1.3 和 h2，并提供可信证书。应用前会探测。")
			sni := required("外部目标 TLS 域名（SNI）", "")
			s.RealityMode = mode
			s.External = model.External{SNI: sni, Server: ask("外部目标连接域名或 IP", sni), Port: setupPort("外部目标 TCP 端口", 443)}
		}
	}
	if model.NeedsCert(s) {
		use := "为自有 REALITY 回落站点提供 HTTPS"
		if kind == "hy2" {
			use = "供 Hysteria2 客户端验证服务端身份"
		}
		fmt.Printf("需要本地 TLS 证书，%s。\n", use)
		s.Domain = required("证书域名（供 TLS 校验，可与客户端连接地址分开）", "")
		s.CertificateMode = choice("证书来源 files 已有 PEM 完整证书链和私钥 / cloudflare DNS-01 自动签发", "", "files", "cloudflare")
		if s.CertificateMode == "cloudflare" {
			s.Email = required("ACME 账户邮箱（需 Cloudflare 托管证书域名的 DNS）", "")
		} else if kind == "hy2" {
			if path := ask("HY2 私有根 CA 证书文件（使用公信证书时留空）", ""); path != "" {
				if err := loadCA(s, path); err != nil {
					return nil, err
				}
			}
		}
	}
	return s, model.Validate(s)
}

func previewSetup(w io.Writer, s *model.State, fresh, quick bool) {
	fmt.Fprintln(w, "\n部署预览 · 凭据已隐藏")
	fmt.Fprintln(w, "客户端连接地址", s.Server)
	public := model.PublicListeners(s)
	for i, local := range model.Listeners(s, false) {
		transport := strings.ToUpper(local.Protocol)
		fmt.Fprintf(w, "  %s · 公网 %s %d → 本机 %s %d\n", protocolName(local.Purpose), transport, public[i].Number, transport, local.Number)
	}
	if h := s.Nodes["hy2"]; h.Enabled && h.Hop != "" {
		fmt.Fprintln(w, "  Hysteria2 UDP 跳跃范围（公网与本机同号）", h.Hop)
	}
	var uses []string
	for _, k := range []string{"reality", "anytls"} {
		if !s.Nodes[k].Enabled {
			continue
		}
		t := model.EffectiveTarget(s, k)
		addr := net.JoinHostPort(t.Server, strconv.Itoa(t.Port))
		if t.Mode == "self" {
			uses = append(uses, protocolName(k)+" 自有 TLS 回落站点")
			fmt.Fprintf(w, "  %s · 本机 TLS 回落 %s（%s）\n", protocolName(k), addr, t.SNI)
		} else {
			fmt.Fprintf(w, "  %s · 外部 TLS 目标 %s（SNI %s），应用前探测\n", protocolName(k), addr, t.SNI)
		}
	}
	fmt.Fprintln(w, "若使用 NAT，请核对服务商映射。应用后仍需从外部设备验证可达性。")
	if s.Nodes["ws"].Enabled {
		uses = append(uses, "WebSocket TLS 入口")
	}
	if s.Nodes["hy2"].Enabled {
		uses = append(uses, "Hysteria2 服务端身份验证")
	}
	if s.Subscription == nil {
		fmt.Fprintln(w, "HTTPS 在线订阅关闭。可用本地文件导入客户端。")
	} else {
		uses = append(uses, "HTTPS 订阅")
		domain, port := model.SubscriptionEndpoint(s)
		fmt.Fprintf(w, "HTTPS 在线订阅启用 · %s\n", net.JoinHostPort(domain, strconv.Itoa(port)))
	}
	if model.NeedsCert(s) {
		fmt.Fprintln(w, "本地证书用途", strings.Join(uses, "、"))
		fmt.Fprintln(w, "证书须覆盖", strings.Join(model.CertDomains(s), "、"))
		if s.CertificateMode == "cloudflare" {
			fmt.Fprintln(w, "证书来源为 Cloudflare DNS-01。若需签发，会联系 CA 并临时写入 DNS 验证记录。")
		} else {
			fmt.Fprintln(w, "证书来源为本地 PEM 文件。将校验证书与私钥、域名和有效期，证书需自行更新。")
			if s.HY2CA != "" && s.Nodes["hy2"].Enabled {
				fmt.Fprintln(w, "Hysteria2 将使用指定私有 CA，支持保留校验信息的客户端配置。")
			} else if quick {
				fmt.Fprintln(w, "快速部署会使用系统 CA 验证证书链。")
			}
		}
	} else {
		fmt.Fprintln(w, "仅使用外部 REALITY 目标，当前无需本地证书。")
	}
	if fresh {
		fmt.Fprintln(w, "确认后将校验并安装管理器与 sing-box，启动所需服务。")
	} else {
		fmt.Fprintln(w, "确认后将校验配置、刷新管理器并启动或重启所需服务。")
	}
}

func configureSession(base *model.State, fresh, advanced bool, w io.Writer, apply func(*model.State, bool) error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(cancelInput); ok {
				err = errors.New("输入已取消")
			} else {
				panic(v)
			}
		}
	}()
	var s *model.State
	quick := fresh && !advanced
	if quick {
		s, err = quickSetup(base)
	} else {
		s, err = wizard(base)
	}
	if err != nil {
		return err
	}
	previewSetup(w, s, fresh, quick)
	if !yes("确认应用以上配置", false) {
		fmt.Fprintln(w, "已取消，未应用配置。")
		return nil
	}
	return apply(s, quick)
}
