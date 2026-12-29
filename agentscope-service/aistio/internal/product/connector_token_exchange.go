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
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	connectorAuthModeStaticHeaders       = "static_headers"
	connectorAuthModeStaticBearer        = "static_bearer"
	connectorAuthModeOAuth2TokenExchange = "oauth2_token_exchange"

	defaultRFC8693GrantType        = "urn:ietf:params:oauth:grant-type:token-exchange"
	defaultRFC8693SubjectTokenType = "urn:ietf:params:oauth:token-type:access_token"
	clientAuthMethodBasic          = "client_secret_basic"
	clientAuthMethodPost           = "client_secret_post"

	defaultTokenExchangeExpiresInSec = 300
	tokenExchangeExpirySkewSec       = 30
	maxConnectorProxyBodyBytes       = 10 << 20 // 10 MiB
)

type ConnectorTokenExchangeDefaults struct {
	TokenURL         string `json:"tokenUrl,omitempty"`
	Resource         string `json:"resource,omitempty"`
	Scope            string `json:"scope,omitempty"`
	GrantType        string `json:"grantType,omitempty"`
	SubjectTokenType string `json:"subjectTokenType,omitempty"`
	ClientAuthMethod string `json:"clientAuthMethod,omitempty"`
	ClientIDEnv      string `json:"clientIdEnv,omitempty"`
	ClientSecretEnv  string `json:"clientSecretEnv,omitempty"`
}

type ConnectorStaticBearerDefaults struct {
	MCPURL string `json:"mcpUrl,omitempty"`
}

type ConnectorAuthConfig struct {
	SupportedModes        []string                        `json:"supportedModes,omitempty"`
	DefaultMode           string                          `json:"defaultMode,omitempty"`
	TokenExchangeDefaults *ConnectorTokenExchangeDefaults `json:"tokenExchangeDefaults,omitempty"`
	StaticBearerDefaults  *ConnectorStaticBearerDefaults  `json:"staticBearerDefaults,omitempty"`
}

func (a ConnectorAuthConfig) isEmpty() bool {
	return len(a.SupportedModes) == 0 &&
		strings.TrimSpace(a.DefaultMode) == "" &&
		a.TokenExchangeDefaults == nil &&
		a.StaticBearerDefaults == nil
}

func (a ConnectorAuthConfig) toJSON() gin.H {
	if a.isEmpty() {
		return gin.H{}
	}
	out := gin.H{}
	if len(a.SupportedModes) > 0 {
		out["supportedModes"] = a.SupportedModes
	}
	if strings.TrimSpace(a.DefaultMode) != "" {
		out["defaultMode"] = a.DefaultMode
	}
	if a.TokenExchangeDefaults != nil {
		out["tokenExchangeDefaults"] = a.TokenExchangeDefaults
		clientIDEnv := strings.TrimSpace(a.TokenExchangeDefaults.ClientIDEnv)
		clientSecretEnv := strings.TrimSpace(a.TokenExchangeDefaults.ClientSecretEnv)
		out["envFallbackStatus"] = gin.H{
			"clientIdConfigured":     clientIDEnv != "" && strings.TrimSpace(os.Getenv(clientIDEnv)) != "",
			"clientSecretConfigured": clientSecretEnv != "" && strings.TrimSpace(os.Getenv(clientSecretEnv)) != "",
		}
	}
	if a.StaticBearerDefaults != nil {
		out["staticBearerDefaults"] = a.StaticBearerDefaults
	}
	return out
}

func normalizeConnectorAuthMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", connectorAuthModeStaticHeaders:
		return connectorAuthModeStaticHeaders
	case connectorAuthModeStaticBearer:
		return connectorAuthModeStaticBearer
	case connectorAuthModeOAuth2TokenExchange:
		return connectorAuthModeOAuth2TokenExchange
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func resolveConnectorAuthMode(tpl connectorTemplateRow, params map[string]string) (string, error) {
	if tpl.AuthConfig.isEmpty() {
		return connectorAuthModeStaticHeaders, nil
	}
	raw := strings.TrimSpace(params["auth_mode"])
	if raw == "" {
		raw = strings.TrimSpace(tpl.AuthConfig.DefaultMode)
	}
	mode := normalizeConnectorAuthMode(raw)
	if len(tpl.AuthConfig.SupportedModes) > 0 {
		allowed := false
		for _, m := range tpl.AuthConfig.SupportedModes {
			if normalizeConnectorAuthMode(m) == mode {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", fmt.Errorf("不支持的鉴权模式: %s", mode)
		}
	}
	return mode, nil
}

func validateTemplateAllowedScope(tpl connectorTemplateRow, scope string) error {
	if len(tpl.AllowedScopes) == 0 {
		return nil
	}
	normScope := strings.ToLower(strings.TrimSpace(scope))
	for _, allowed := range tpl.AllowedScopes {
		if strings.ToLower(strings.TrimSpace(allowed)) == normScope {
			return nil
		}
	}
	if len(tpl.AllowedScopes) == 1 && strings.EqualFold(strings.TrimSpace(tpl.AllowedScopes[0]), globalConnectorScopePersonal) {
		return fmt.Errorf("该模板仅允许创建个人连接器（scope 必须为 personal）")
	}
	return fmt.Errorf("该模板不支持范围 %s，允许范围: %s", normScope, strings.Join(tpl.AllowedScopes, ", "))
}

type resolvedTokenExchangeConfig struct {
	TokenURL         string
	ClientID         string
	ClientSecret     string
	ClientAuthMethod string
	Resource         string
	Scope            string
	SubjectToken     string
	GrantType        string
	SubjectTokenType string
}

func (c resolvedTokenExchangeConfig) hash() string {
	h := sha256.New()
	for _, part := range []string{
		c.TokenURL, c.ClientID, c.ClientSecret, c.ClientAuthMethod,
		c.Resource, c.Scope, c.SubjectToken, c.GrantType, c.SubjectTokenType,
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func resolveTokenExchangeConfig(
	tpl connectorTemplateRow,
	params map[string]string,
	secrets map[string]string,
	requireClientCreds bool,
) (resolvedTokenExchangeConfig, error) {
	defaults := tpl.AuthConfig.TokenExchangeDefaults
	pickParam := func(key, def string) string {
		if v := strings.TrimSpace(params[key]); v != "" {
			return v
		}
		return strings.TrimSpace(def)
	}
	var defTokenURL, defResource, defScope, defGrantType, defSubjectType, defClientAuth, defClientIDEnv, defClientSecretEnv string
	if defaults != nil {
		defTokenURL = defaults.TokenURL
		defResource = defaults.Resource
		defScope = defaults.Scope
		defGrantType = defaults.GrantType
		defSubjectType = defaults.SubjectTokenType
		defClientAuth = defaults.ClientAuthMethod
		defClientIDEnv = defaults.ClientIDEnv
		defClientSecretEnv = defaults.ClientSecretEnv
	}

	tokenURL := pickParam("token_url", defTokenURL)
	if err := validateConnectorURL(tokenURL); err != nil {
		return resolvedTokenExchangeConfig{}, fmt.Errorf("换票端点 token_url 不合法: %w", err)
	}

	subjectToken := strings.TrimSpace(secrets["subject_token"])
	if subjectToken == "" {
		return resolvedTokenExchangeConfig{}, fmt.Errorf("缺少个人凭证 subject_token")
	}

	clientAuth := strings.ToLower(pickParam("client_auth_method", defClientAuth))
	if clientAuth == "" {
		clientAuth = clientAuthMethodBasic
	}
	if clientAuth != clientAuthMethodBasic && clientAuth != clientAuthMethodPost {
		return resolvedTokenExchangeConfig{}, fmt.Errorf("client_auth_method 仅支持 client_secret_basic 或 client_secret_post")
	}

	clientID := strings.TrimSpace(secrets["client_id"])
	if clientID == "" {
		clientID = strings.TrimSpace(params["client_id"])
	}
	if clientID == "" && strings.TrimSpace(defClientIDEnv) != "" {
		clientID = strings.TrimSpace(os.Getenv(strings.TrimSpace(defClientIDEnv)))
	}
	clientSecret := strings.TrimSpace(secrets["client_secret"])
	if clientSecret == "" && strings.TrimSpace(defClientSecretEnv) != "" {
		clientSecret = strings.TrimSpace(os.Getenv(strings.TrimSpace(defClientSecretEnv)))
	}
	if requireClientCreds && (clientID == "" || clientSecret == "") {
		return resolvedTokenExchangeConfig{}, fmt.Errorf("OAuth2 换票缺少应用凭证（请在表单填写 client_id/client_secret 或在服务端配置默认环境变量）")
	}

	grantType := pickParam("grant_type", defGrantType)
	if grantType == "" {
		grantType = defaultRFC8693GrantType
	}
	subjectTokenType := pickParam("subject_token_type", defSubjectType)
	if subjectTokenType == "" {
		subjectTokenType = defaultRFC8693SubjectTokenType
	}

	return resolvedTokenExchangeConfig{
		TokenURL:         tokenURL,
		ClientID:         clientID,
		ClientSecret:     clientSecret,
		ClientAuthMethod: clientAuth,
		Resource:         pickParam("resource", defResource),
		Scope:            pickParam("scope", defScope),
		SubjectToken:     subjectToken,
		GrantType:        grantType,
		SubjectTokenType: subjectTokenType,
	}, nil
}

type connectorTokenCacheKey struct {
	connectorID string
	ownerUserID string
}

type cachedConnectorToken struct {
	accessToken string
	expiresAt   time.Time
	configHash  string
}

type connectorTokenCache struct {
	mu       sync.Mutex
	entries  map[connectorTokenCacheKey]*cachedConnectorToken
	keyLocks map[connectorTokenCacheKey]*sync.Mutex
	nowFn    func() time.Time
}

func newConnectorTokenCache() *connectorTokenCache {
	return &connectorTokenCache{
		entries:  make(map[connectorTokenCacheKey]*cachedConnectorToken),
		keyLocks: make(map[connectorTokenCacheKey]*sync.Mutex),
		nowFn:    time.Now,
	}
}

func (c *connectorTokenCache) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *connectorTokenCache) lockForKey(key connectorTokenCacheKey) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keyLocks == nil {
		c.keyLocks = make(map[connectorTokenCacheKey]*sync.Mutex)
	}
	lk, ok := c.keyLocks[key]
	if !ok {
		lk = &sync.Mutex{}
		c.keyLocks[key] = lk
	}
	return lk
}

func (c *connectorTokenCache) Invalidate(connectorID, ownerUserID string) {
	if c == nil {
		return
	}
	key := connectorTokenCacheKey{connectorID: connectorID, ownerUserID: ownerUserID}
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}

func (c *connectorTokenCache) GetOrExchange(
	ctx context.Context,
	connectorID string,
	ownerUserID string,
	cfg resolvedTokenExchangeConfig,
	httpClient *http.Client,
	forceRefresh bool,
) (string, error) {
	key := connectorTokenCacheKey{connectorID: connectorID, ownerUserID: ownerUserID}
	lk := c.lockForKey(key)
	lk.Lock()
	defer lk.Unlock()

	cfgHash := cfg.hash()
	now := c.now()
	if !forceRefresh {
		c.mu.Lock()
		entry := c.entries[key]
		c.mu.Unlock()
		if entry != nil && entry.configHash == cfgHash && now.Before(entry.expiresAt) {
			return entry.accessToken, nil
		}
	}

	token, ttl, err := executeRFC8693TokenExchange(ctx, cfg, httpClient)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[connectorTokenCacheKey]*cachedConnectorToken)
	}
	c.entries[key] = &cachedConnectorToken{
		accessToken: token,
		expiresAt:   c.now().Add(ttl),
		configHash:  cfgHash,
	}
	c.mu.Unlock()
	return token, nil
}

func computeTokenCacheTTL(expiresInSec int64) time.Duration {
	if expiresInSec <= 0 {
		expiresInSec = defaultTokenExchangeExpiresInSec
	}
	if expiresInSec > 315360000 {
		expiresInSec = 315360000
	}
	effective := expiresInSec - tokenExchangeExpirySkewSec
	if effective < 1 {
		effective = expiresInSec / 2
		if effective < 1 {
			effective = 1
		}
	}
	return time.Duration(effective) * time.Second
}

func executeRFC8693TokenExchange(
	ctx context.Context,
	cfg resolvedTokenExchangeConfig,
	httpClient *http.Client,
) (string, time.Duration, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	form := url.Values{}
	form.Set("grant_type", cfg.GrantType)
	form.Set("subject_token_type", cfg.SubjectTokenType)
	form.Set("subject_token", cfg.SubjectToken)
	if cfg.Resource != "" {
		form.Set("resource", cfg.Resource)
	}
	if cfg.Scope != "" {
		form.Set("scope", cfg.Scope)
	}
	if cfg.ClientAuthMethod == clientAuthMethodPost {
		form.Set("client_id", cfg.ClientID)
		form.Set("client_secret", cfg.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("构造 OAuth2 换票请求失败")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if cfg.ClientAuthMethod == clientAuthMethodBasic {
		req.SetBasicAuth(cfg.ClientID, cfg.ClientSecret)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", 0, fmt.Errorf("OAuth2 换票请求超时")
		}
		return "", 0, fmt.Errorf("OAuth2 换票端点连接失败")
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("读取 OAuth2 换票响应失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if json.Unmarshal(bodyBytes, &errPayload) == nil && strings.TrimSpace(errPayload.Error) != "" {
			code := strings.TrimSpace(errPayload.Error)
			if len(code) > 64 {
				code = code[:64]
			}
			return "", 0, fmt.Errorf("OAuth2 换票被拒绝（HTTP %d, error=%s）", resp.StatusCode, code)
		}
		return "", 0, fmt.Errorf("OAuth2 换票失败（HTTP %d）", resp.StatusCode)
	}

	var parsed struct {
		AccessToken      string `json:"access_token"`
		AccessTokenCamel string `json:"accessToken"`
		ExpiresIn        int64  `json:"expires_in"`
		ExpiresInCamel   int64  `json:"expiresIn"`
		TokenType        string `json:"token_type"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return "", 0, fmt.Errorf("OAuth2 换票响应 JSON 解析失败")
	}
	accessToken := strings.TrimSpace(parsed.AccessToken)
	if accessToken == "" {
		accessToken = strings.TrimSpace(parsed.AccessTokenCamel)
	}
	if accessToken == "" {
		return "", 0, fmt.Errorf("OAuth2 换票响应缺少 access_token")
	}
	if parsed.TokenType != "" && !strings.EqualFold(strings.TrimSpace(parsed.TokenType), "Bearer") {
		return "", 0, fmt.Errorf("OAuth2 换票返回了不支持的 token_type")
	}
	expiresIn := parsed.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = parsed.ExpiresInCamel
	}
	return accessToken, computeTokenCacheTTL(expiresIn), nil
}

type connectorProxyEntry struct {
	handle      string
	connectorID string
	ownerUserID string
	serverName  string
	upstreamURL string
	queryParams map[string]string
	template    connectorTemplateRow
	params      map[string]string
	secrets     map[string]string
	configHash  string
}

type connectorProxyRegistry struct {
	mu       sync.RWMutex
	byHandle map[string]*connectorProxyEntry
	byKey    map[string]string // connectorID|ownerUserID|configHash -> handle
}

func newConnectorProxyRegistry() *connectorProxyRegistry {
	return &connectorProxyRegistry{
		byHandle: make(map[string]*connectorProxyEntry),
		byKey:    make(map[string]string),
	}
}

func generateOpaqueProxyHandle() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		h := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		return hex.EncodeToString(h[:])
	}
	return hex.EncodeToString(b[:])
}

func (r *connectorProxyRegistry) Register(entry connectorProxyEntry) string {
	composite := entry.connectorID + "|" + entry.ownerUserID + "|" + entry.configHash
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byHandle == nil {
		r.byHandle = make(map[string]*connectorProxyEntry)
	}
	if r.byKey == nil {
		r.byKey = make(map[string]string)
	}
	if existingHandle, ok := r.byKey[composite]; ok {
		if existing, exists := r.byHandle[existingHandle]; exists {
			existing.upstreamURL = entry.upstreamURL
			existing.queryParams = entry.queryParams
			existing.template = entry.template
			existing.params = entry.params
			existing.secrets = entry.secrets
			return existingHandle
		}
	}
	prefix := entry.connectorID + "|" + entry.ownerUserID + "|"
	for k, h := range r.byKey {
		if strings.HasPrefix(k, prefix) {
			delete(r.byHandle, h)
			delete(r.byKey, k)
		}
	}
	handle := generateOpaqueProxyHandle()
	copied := entry
	copied.handle = handle
	r.byHandle[handle] = &copied
	r.byKey[composite] = handle
	return handle
}

func (r *connectorProxyRegistry) Lookup(handle string) (*connectorProxyEntry, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.byHandle[handle]
	if !ok || entry == nil {
		return nil, false
	}
	copied := *entry
	return &copied, true
}

func (r *connectorProxyRegistry) Invalidate(connectorID, ownerUserID string) {
	if r == nil {
		return
	}
	prefix := connectorID + "|" + ownerUserID + "|"
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, h := range r.byKey {
		if strings.HasPrefix(k, prefix) {
			delete(r.byHandle, h)
			delete(r.byKey, k)
		}
	}
}

func (s *Server) tokenCache() *connectorTokenCache {
	s.connectorExchangeMu.Lock()
	defer s.connectorExchangeMu.Unlock()
	if s.connectorTokenCache == nil {
		s.connectorTokenCache = newConnectorTokenCache()
	}
	return s.connectorTokenCache
}

func (s *Server) proxyRegistry() *connectorProxyRegistry {
	s.connectorExchangeMu.Lock()
	defer s.connectorExchangeMu.Unlock()
	if s.connectorProxyReg == nil {
		s.connectorProxyReg = newConnectorProxyRegistry()
	}
	return s.connectorProxyReg
}

func (s *Server) invalidateConnectorExchangeState(connectorID, ownerUserID string) {
	s.tokenCache().Invalidate(connectorID, ownerUserID)
	s.proxyRegistry().Invalidate(connectorID, ownerUserID)
}

func (s *Server) internalBaseURL() string {
	if v := strings.TrimSpace(s.cfg.InternalBaseURL); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("AISTIO_INTERNAL_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:8080"
}

func (s *Server) buildConnectorTokenExchangeHTTPClient() *http.Client {
	if s.connectorTokenClient != nil {
		return s.connectorTokenClient
	}
	if s.connectorProbeClient != nil {
		return s.connectorProbeClient
	}
	return s.buildConnectorProbeClient(s.connectorProbeAllowLoopback)
}

func (s *Server) buildConnectorProxyHTTPClient() *http.Client {
	if s.connectorProxyClient != nil {
		return s.connectorProxyClient
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
	// No total Client.Timeout so long-lived SSE GET streams are not prematurely aborted.
	return &http.Client{Transport: tr}
}

func (s *Server) internalConnectorProxy(c *gin.Context) {
	handle := strings.TrimSpace(c.Param("handle"))
	if handle == "" {
		writeErr(c, http.StatusNotFound, "connector proxy handle not found")
		return
	}
	method := c.Request.Method
	if method != http.MethodPost && method != http.MethodGet && method != http.MethodDelete {
		writeErr(c, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	entry, ok := s.proxyRegistry().Lookup(handle)
	if !ok {
		writeErr(c, http.StatusNotFound, "connector proxy handle not found")
		return
	}

	exchangeCfg, err := resolveTokenExchangeConfig(entry.template, entry.params, entry.secrets, true)
	if err != nil {
		writeErr(c, http.StatusBadGateway, err.Error())
		return
	}

	var bodyBytes []byte
	if c.Request.Body != nil {
		bodyBytes, err = io.ReadAll(io.LimitReader(c.Request.Body, maxConnectorProxyBodyBytes+1))
		if err != nil {
			writeErr(c, http.StatusBadRequest, "failed to read request body")
			return
		}
		if len(bodyBytes) > maxConnectorProxyBodyBytes {
			writeErr(c, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
	}

	upstreamURL, err := url.Parse(entry.upstreamURL)
	if err != nil {
		writeErr(c, http.StatusBadGateway, "invalid upstream connector URL")
		return
	}
	q := upstreamURL.Query()
	for k, v := range entry.queryParams {
		q.Set(k, v)
	}
	if c.Request.URL.RawQuery != "" {
		incomingQ, _ := url.ParseQuery(c.Request.URL.RawQuery)
		for k, vals := range incomingQ {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
	}
	upstreamURL.RawQuery = q.Encode()

	tokenClient := s.buildConnectorTokenExchangeHTTPClient()
	proxyClient := s.buildConnectorProxyHTTPClient()

	var resp *http.Response
	for attempt := 0; attempt < 2; attempt++ {
		forceRefresh := attempt > 0
		accessToken, tokErr := s.tokenCache().GetOrExchange(
			c.Request.Context(),
			entry.connectorID,
			entry.ownerUserID,
			exchangeCfg,
			tokenClient,
			forceRefresh,
		)
		if tokErr != nil {
			writeErr(c, http.StatusBadGateway, tokErr.Error())
			return
		}

		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		upReq, reqErr := http.NewRequestWithContext(c.Request.Context(), method, upstreamURL.String(), bodyReader)
		if reqErr != nil {
			writeErr(c, http.StatusBadGateway, "failed to build upstream request")
			return
		}
		for _, hdr := range []string{
			"Accept",
			"Content-Type",
			"Mcp-Session-Id",
			"MCP-Protocol-Version",
			"Last-Event-ID",
			"Cache-Control",
		} {
			if vals := c.Request.Header.Values(hdr); len(vals) > 0 {
				for _, v := range vals {
					upReq.Header.Add(hdr, v)
				}
			}
		}
		upReq.Header.Set("Authorization", "Bearer "+accessToken)

		upResp, doErr := proxyClient.Do(upReq)
		if doErr != nil {
			if errors.Is(doErr, context.Canceled) {
				return
			}
			writeErr(c, http.StatusBadGateway, "upstream MCP request failed")
			return
		}
		if upResp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_, _ = io.Copy(io.Discard, io.LimitReader(upResp.Body, 64<<10))
			_ = upResp.Body.Close()
			s.tokenCache().Invalidate(entry.connectorID, entry.ownerUserID)
			continue
		}
		resp = upResp
		break
	}

	if resp == nil {
		writeErr(c, http.StatusBadGateway, "upstream MCP request failed")
		return
	}
	defer resp.Body.Close()

	hopByHop := map[string]bool{
		"connection":          true,
		"keep-alive":          true,
		"proxy-authenticate":  true,
		"proxy-authorization": true,
		"te":                  true,
		"trailer":             true,
		"transfer-encoding":   true,
		"upgrade":             true,
		"authorization":       true,
		"set-cookie":          true,
	}
	for k, vals := range resp.Header {
		if hopByHop[strings.ToLower(k)] {
			continue
		}
		for _, v := range vals {
			c.Writer.Header().Add(k, v)
		}
	}
	c.Writer.WriteHeader(resp.StatusCode)

	isSSE := strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream")
	if isSSE {
		flusher, canFlush := c.Writer.(http.Flusher)
		buf := make([]byte, 4096)
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				if _, wErr := c.Writer.Write(buf[:n]); wErr != nil {
					return
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if readErr != nil {
				return
			}
		}
	}
	_, _ = io.Copy(c.Writer, resp.Body)
}
