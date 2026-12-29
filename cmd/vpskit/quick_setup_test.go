package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"vpskit/internal/client"
	"vpskit/internal/model"
)

func withSetupInput(t *testing.T, inputText string) {
	t.Helper()
	old := input
	input = bufio.NewReader(strings.NewReader(inputText))
	t.Cleanup(func() { input = old })
}

func TestQuickSetupNATMapsPublicPortToLocalReality(t *testing.T) {
	base, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	withSetupInput(t, "nat\n203.0.113.20\nreality\n443\n24430\nexternal\ntarget.example.net\n\n\n")
	candidate, err := quickSetup(base)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Nodes["reality"].Port != 443 || candidate.Nodes["reality"].ExternalPort != 24430 {
		t.Fatalf("unexpected listener mapping: %+v", candidate.Nodes["reality"])
	}
	public, local := model.PublicListeners(candidate), model.Listeners(candidate, false)
	if len(public) != 1 || len(local) != 1 || public[0].Number != 24430 || local[0].Number != 443 {
		t.Fatalf("unexpected ports public=%v local=%v", public, local)
	}
	if model.NeedsCert(candidate) {
		t.Fatal("external-only REALITY unexpectedly requires a local certificate")
	}
	files, err := client.Render(candidate)
	if err != nil {
		t.Fatal(err)
	}
	var singBox struct {
		Outbounds []struct {
			Port int `json:"server_port"`
		} `json:"outbounds"`
	}
	var mihomo struct {
		Proxies []struct {
			Port int `json:"port"`
		} `json:"proxies"`
	}
	if err := json.Unmarshal(files["sing-box-outbounds.json"], &singBox); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(files["mihomo.yaml"], &mihomo); err != nil {
		t.Fatal(err)
	}
	if len(singBox.Outbounds) != 1 || singBox.Outbounds[0].Port != 24430 || len(mihomo.Proxies) != 1 || mihomo.Proxies[0].Port != 24430 || !bytes.Contains(files["links.txt"], []byte("203.0.113.20:24430")) {
		t.Fatal("expected public port in sing-box, Mihomo and URI exports")
	}
}

func TestQuickSetupRequiresCertificateForSelfRealityAndHY2(t *testing.T) {
	t.Run("self reality", func(t *testing.T) {
		base, err := model.New()
		if err != nil {
			t.Fatal(err)
		}
		withSetupInput(t, "public\n203.0.113.20\nreality\n\nself\norigin.example.net\nfiles\n")
		candidate, err := quickSetup(base)
		if err != nil {
			t.Fatal(err)
		}
		if !model.NeedsCert(candidate) || candidate.CertificateMode != "files" || !strings.Contains(strings.Join(model.CertDomains(candidate), ","), "origin.example.net") {
			t.Fatalf("self REALITY did not retain its certificate requirement: %+v", candidate)
		}
	})
	t.Run("hysteria2", func(t *testing.T) {
		base, err := model.New()
		if err != nil {
			t.Fatal(err)
		}
		withSetupInput(t, "public\n203.0.113.20\nhy2\n\norigin.example.net\nfiles\n\n")
		candidate, err := quickSetup(base)
		if err != nil {
			t.Fatal(err)
		}
		if !model.NeedsCert(candidate) || candidate.CertificateMode != "files" {
			t.Fatal("Hysteria2 accepted a setup without selecting its required certificate source")
		}
	})
}

func TestConfigureSessionCancellationNeverApplies(t *testing.T) {
	base, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	withSetupInput(t, "public\n203.0.113.20\nreality\n\nexternal\ntarget.example.net\n\n\nn\n")
	called := false
	var output bytes.Buffer
	if err := configureSession(base, true, false, &output, func(*model.State, bool) error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if called || !strings.Contains(output.String(), "已取消，未应用配置") {
		t.Fatalf("cancelled session applied or missed its message, called=%t output=%q", called, output.String())
	}
}

func TestConfigureSessionEOFStopsBeforeApply(t *testing.T) {
	base, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	withSetupInput(t, "")
	called := false
	if err := configureSession(base, true, false, &bytes.Buffer{}, func(*model.State, bool) error { called = true; return nil }); err == nil || called {
		t.Fatalf("EOF should stop configuration before applying, err=%v called=%t", err, called)
	}
}

func TestSetupPreviewDoesNotPrintCredentials(t *testing.T) {
	s, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	s.Server, s.Domain, s.Nodes["reality"].Enabled = "203.0.113.20", "origin.example.net", true
	s.Nodes["reality"].Target = &model.Target{Mode: "self"}
	s.Nodes["anytls"].Enabled, s.Nodes["ws"].Enabled, s.Nodes["hy2"].Enabled = false, false, false
	s.CertificateMode, s.Nodes["reality"].ExternalPort = "files", 24430
	sub, err := model.NewSubscription()
	if err != nil {
		t.Fatal(err)
	}
	s.Subscription = sub
	if err := model.Validate(s); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	previewSetup(&output, s, true, true)
	for _, secret := range []string{s.Nodes["reality"].UUID, s.Nodes["reality"].PrivateKey, sub.Token} {
		if strings.Contains(output.String(), secret) {
			t.Fatal("preview disclosed a node credential or subscription token")
		}
	}
	if !strings.Contains(output.String(), "公网 TCP 24430 → 本机 TCP 443") || !strings.Contains(output.String(), "证书须覆盖") {
		t.Fatalf("preview omitted mapping or certificate coverage: %s", output.String())
	}
}

func TestConfigureSessionCallsApplyAfterPreview(t *testing.T) {
	base, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	withSetupInput(t, "nat\n203.0.113.20\nanytls\n9443\n29443\nself\norigin.example.net\ncloudflare\nadmin@example.net\ny\n")
	var output bytes.Buffer
	calls := 0
	err = configureSession(base, true, false, &output, func(s *model.State, quick bool) error {
		calls++
		if !quick || s.CertificateMode != "cloudflare" || s.Domain != "origin.example.net" || s.Subscription != nil {
			t.Fatalf("unexpected quick setup candidate: quick=%t mode=%s domain=%s", quick, s.CertificateMode, s.Domain)
		}
		for _, part := range []string{"Cloudflare DNS-01", "公网 TCP 29443", "证书须覆盖"} {
			if !strings.Contains(output.String(), part) {
				t.Fatalf("missing preview text %q before apply", part)
			}
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("apply calls=%d err=%v", calls, err)
	}
}

func TestExportSummaryOnlyShowsPrivateLinksOnRequest(t *testing.T) {
	s, err := model.New()
	if err != nil {
		t.Fatal(err)
	}
	s.Server, s.Domain, s.Email = "203.0.113.20", "origin.example.net", "admin@example.net"
	s.Nodes["reality"].Enabled, s.Nodes["hy2"].Enabled, s.Nodes["ws"].Enabled = false, false, false
	s.Subscription, err = model.NewSubscription()
	if err != nil {
		t.Fatal(err)
	}
	s.Subscription.Port = 8443
	if err := model.Validate(s); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printExportSummary(&out, s)
	if strings.Contains(out.String(), s.Subscription.Token) || strings.Contains(out.String(), s.Nodes["anytls"].Password) || !strings.Contains(out.String(), "subscription show") {
		t.Fatal("ordinary export disclosed credentials or did not direct the user to explicit link display")
	}
	out.Reset()
	printClientFormats(&out, s, true)
	if strings.Count(out.String(), s.Subscription.Token) != 1 || !strings.Contains(out.String(), "sing-box 完整 JSON · 1 个节点") || !strings.Contains(out.String(), "Mihomo 完整 YAML · 当前无兼容节点") || !strings.Contains(out.String(), "AnyTLS + REALITY 仅导出到 sing-box JSON") {
		t.Fatal("explicit link display did not explain available and omitted formats")
	}
}
