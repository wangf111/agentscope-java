package product

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	ssoMu      sync.Mutex
	ssoStates  = map[string]time.Time{}
	ssoTickets = map[string]map[string]any{}
)

func plazaSSOConfigured() bool {
	return strings.TrimSpace(os.Getenv("OAUTH2_UMS_CLIENT_ID")) != "" && strings.TrimSpace(os.Getenv("OAUTH2_UMS_CLIENT_SECRET")) != ""
}

func requirePlazaSSOPublicBase() (string, error) {
	raw := strings.TrimSpace(os.Getenv("BOT_PUBLIC_BASE"))
	if raw == "" {
		return "", fmt.Errorf("BOT_PUBLIC_BASE must be set explicitly to an http(s) URL when SSO is enabled")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("BOT_PUBLIC_BASE must be a valid http(s) URL")
	}
	return strings.TrimRight(raw, "/"), nil
}

func plazaRand() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) plazaPublicSSOStart(c *gin.Context) {
	if !plazaSSOConfigured() {
		plazaFail(c, 500, "未配置公司统一登录")
		return
	}
	state := plazaRand()
	ssoMu.Lock()
	ssoStates[state] = time.Now().Add(10 * time.Minute)
	ssoMu.Unlock()
	publicBase, err := requirePlazaSSOPublicBase()
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	authURI := envOr("OAUTH2_UMS_AUTHORIZATION_URI", "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/authorize")
	redirectURI := envOr("OAUTH2_UMS_REDIRECT_URI", publicBase+"/api/plaza/auth/sso/callback")
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", os.Getenv("OAUTH2_UMS_CLIENT_ID"))
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	c.Redirect(http.StatusFound, authURI+"?"+q.Encode())
}

func (s *Server) plazaPublicSSOCallback(c *gin.Context) {
	publicBase, err := requirePlazaSSOPublicBase()
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	home := publicBase + "/"
	code := c.Query("code")
	state := c.Query("state")
	ssoMu.Lock()
	exp, ok := ssoStates[state]
	delete(ssoStates, state)
	ssoMu.Unlock()
	if code == "" || !ok || time.Now().After(exp) {
		c.Redirect(http.StatusFound, home+"?sso_error="+url.QueryEscape("统一登录状态无效，请重试"))
		return
	}
	tokenURI := envOr("OAUTH2_UMS_TOKEN_URI", "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/accessToken")
	redirectURI := envOr("OAUTH2_UMS_REDIRECT_URI", publicBase+"/api/plaza/auth/sso/callback")
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", os.Getenv("OAUTH2_UMS_CLIENT_ID"))
	form.Set("client_secret", os.Getenv("OAUTH2_UMS_CLIENT_SECRET"))
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	resp, err := http.PostForm(tokenURI, form)
	if err != nil {
		c.Redirect(http.StatusFound, home+"?sso_error="+url.QueryEscape("统一登录失败"))
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	vals, _ := url.ParseQuery(string(raw))
	access := vals.Get("access_token")
	if access == "" {
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		access = fmtString(parsed["access_token"])
	}
	profileURI := envOr("OAUTH2_UMS_USER_INFO_URI", "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/profile")
	preq, _ := http.NewRequest(http.MethodGet, profileURI+"?access_token="+url.QueryEscape(access), nil)
	presp, err := http.DefaultClient.Do(preq)
	if err != nil {
		c.Redirect(http.StatusFound, home+"?sso_error="+url.QueryEscape("统一登录失败"))
		return
	}
	defer presp.Body.Close()
	var profile map[string]any
	_ = json.NewDecoder(presp.Body).Decode(&profile)
	username := firstNonEmpty(fmtString(profile["id"]), fmtString(profile["userName"]), "sso-user")
	userID, token, roles, err := s.plazaEnsureSSOUser(c, username)
	if err != nil {
		c.Redirect(http.StatusFound, home+"?sso_error="+url.QueryEscape(err.Error()))
		return
	}
	ticket := plazaRand()
	ssoMu.Lock()
	ssoTickets[ticket] = map[string]any{"token": token, "userId": userID, "username": username, "roles": roles, "exp": time.Now().Add(5 * time.Minute)}
	ssoMu.Unlock()
	c.Redirect(http.StatusFound, home+"?sso_ticket="+url.QueryEscape(ticket))
}

func (s *Server) plazaEnsureSSOUser(c *gin.Context, username string) (string, string, []string, error) {
	var userID, rolesCSV string
	err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT user_id, roles_csv FROM users WHERE LOWER(username)=LOWER($1)`, username).Scan(&userID, &rolesCSV)
	if err != nil {
		userID = username
		pass := plazaRand() + "Aa1"
		hash, herr := hashPassword(pass)
		if herr != nil {
			return "", "", nil, herr
		}
		_, err = s.db.Pool.Exec(c.Request.Context(),
			`INSERT INTO users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,'user',$4)`,
			userID, username, hash, time.Now().UnixMilli())
		if err != nil {
			return "", "", nil, err
		}
		rolesCSV = "user"
	}
	roles := splitRoles(rolesCSV)
	token, err := issueAccountToken(s.cfg.JWTSecret, userID, username, roles, 1)
	if err != nil {
		return "", "", nil, err
	}
	return userID, token, roles, nil
}

func (s *Server) plazaPublicSSOComplete(c *gin.Context) {
	var body struct {
		Ticket string `json:"ticket"`
	}
	_ = c.ShouldBindJSON(&body)
	ssoMu.Lock()
	payload := ssoTickets[body.Ticket]
	delete(ssoTickets, body.Ticket)
	ssoMu.Unlock()
	if payload == nil {
		plazaFail(c, 401, "统一登录已失效，请重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id": payload["userId"], "username": payload["username"], "display_name": payload["username"],
		"roles": payload["roles"], "token": payload["token"],
	})
}

func fmtString(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(strings.Trim(strings.ReplaceAll(toString(v), "\"", ""), " "))
}

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}
