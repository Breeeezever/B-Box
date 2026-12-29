package client

import "vpskit/internal/model"

// Coverage describes the same compatibility decisions used by Render.
type Coverage struct {
	SingBox, Mihomo, URI     int
	HasAnyTLS, HasPrivateHY2 bool
}

func ClientCoverage(s *model.State) (c Coverage) {
	for _, kind := range model.Kinds {
		if n := s.Nodes[kind]; n == nil || !n.Enabled {
			continue
		}
		c.SingBox++
		mihomo, uri := portableFormats(kind, s.HY2CA != "")
		if mihomo {
			c.Mihomo++
		}
		if uri {
			c.URI++
		}
		c.HasAnyTLS = c.HasAnyTLS || kind == "anytls"
		c.HasPrivateHY2 = c.HasPrivateHY2 || kind == "hy2" && s.HY2CA != ""
	}
	return c
}

func portableFormats(kind string, privateHY2 bool) (mihomo, uri bool) {
	switch kind {
	case "reality", "ws":
		return true, true
	case "hy2":
		// A URI cannot portably convey the private CA and verified name.
		return true, !privateHY2
	default:
		return false, false
	}
}

func SubscriptionURLs(s *model.State) map[string]string {
	base := model.SubscriptionBaseURL(s)
	if base == "" {
		return nil
	}
	return map[string]string{
		"sing-box": base + "sing-box.json",
		"Mihomo":   base + "mihomo.yaml",
		"Base64":   base + "base64",
		"URI":      base + "links.txt",
	}
}
