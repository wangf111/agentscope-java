// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

type ipLookupFunc func(host string) ([]net.IP, error)

func isValidModelProtocol(protocol string) bool {
	return protocol == "openai" || protocol == "dashscope"
}

func isLoopbackAllowedForHost(host string) bool {
	allowEnv := strings.TrimSpace(strings.ToLower(os.Getenv("MODEL_CONFIG_ALLOW_LOOPBACK")))
	if allowEnv == "1" || allowEnv == "true" || allowEnv == "yes" {
		return true
	}
	allowedHosts := strings.TrimSpace(os.Getenv("MODEL_CONFIG_ALLOWED_HOSTS"))
	if allowedHosts == "" {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(host))
	for _, item := range strings.Split(allowedHosts, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == h && h != "" {
			return true
		}
	}
	return false
}

func validateResolvedModelIP(ip net.IP, allowLoopback bool) error {
	if ip == nil {
		return fmt.Errorf("无效的目标 IP 地址")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}

	// Permanently blocked: unspecified (0.0.0.0, ::), 0.0.0.0/8, link-local (169.254.0.0/16, fe80::/10), multicast.
	if ip.IsUnspecified() {
		return fmt.Errorf("禁止访问未指定地址（0.0.0.0 / ::）")
	}
	if len(ip) == net.IPv4len && ip[0] == 0 {
		return fmt.Errorf("禁止访问 0.0.0.0/8 保留网段")
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("禁止访问链路本地及云元数据地址（169.254.0.0/16 / fe80::/10）")
	}
	if ip.IsMulticast() {
		return fmt.Errorf("禁止访问组播地址")
	}

	// Loopback: denied by default unless explicitly permitted by env var for local tests.
	if ip.IsLoopback() {
		if !allowLoopback {
			return fmt.Errorf("禁止访问本地回环地址（127.0.0.0/8 / ::1）")
		}
		return nil
	}

	// RFC1918 private networks (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16) and public IPs are allowed.
	return nil
}

// validateModelBaseURL validates the model protocol and base_url against SSRF rules.
// It is called both at write time (create/update) and at resolve time before issuing model calls.
func validateModelBaseURL(protocol, rawBaseURL string) (string, error) {
	return validateModelBaseURLWithLookup(protocol, rawBaseURL, net.LookupIP)
}

func validateModelBaseURLWithLookup(protocol, rawBaseURL string, lookup ipLookupFunc) (string, error) {
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if !isValidModelProtocol(proto) {
		return "", fmt.Errorf("不支持的协议 %q，仅允许 openai 或 dashscope", protocol)
	}

	cleaned := strings.TrimSpace(rawBaseURL)
	if cleaned == "" {
		if proto == "dashscope" {
			return "", nil
		}
		return "", fmt.Errorf("openai 协议必须提供 Base URL")
	}

	u, err := url.Parse(cleaned)
	if err != nil {
		return "", fmt.Errorf("Base URL 格式不合法: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("Base URL 仅允许 http 或 https 协议")
	}
	if u.User != nil {
		return "", fmt.Errorf("Base URL 不允许包含用户名或密码信息")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("Base URL 必须包含有效主机名")
	}

	allowLoopback := isLoopbackAllowedForHost(host)
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		if !allowLoopback {
			return "", fmt.Errorf("禁止访问本地回环地址（localhost）")
		}
		return cleaned, nil
	}

	if ip := net.ParseIP(host); ip != nil {
		if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
			return "", err
		}
		return cleaned, nil
	}

	if lookup == nil {
		lookup = net.LookupIP
	}
	ips, err := lookup(host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("无法解析 Base URL 主机 %q 的 IP 地址", host)
	}
	for _, ip := range ips {
		if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
			return "", err
		}
	}
	return cleaned, nil
}
