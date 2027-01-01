package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakePlazaAgent struct {
	id          string
	displayName string
	description string
	system      string
	version     int
	defVersion  int
	owner       string
}

type fakePlazaControl struct {
	mu     sync.Mutex
	agents map[string]*fakePlazaAgent
	fail   bool
}

func (f *fakePlazaControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail && r.Method == http.MethodPatch {
		http.Error(w, "downstream failed", http.StatusBadGateway)
		return
	}
	path := r.URL.Path
	write := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Method == http.MethodPost && path == "/api/v1/agents" {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := "bot-" + plazaNewID()[:8]
		def, _ := body["definition"].(map[string]any)
		agent := &fakePlazaAgent{
			id: id, displayName: plazaTestString(body["displayName"]), description: plazaTestString(body["description"]),
			system: plazaTestString(def["system"]), version: 1, defVersion: 1,
		}
		f.agents[id] = agent
		write(map[string]any{"agent": map[string]any{"id": id, "displayName": agent.displayName, "description": agent.description, "version": agent.version}})
		return
	}
	if r.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/chats") {
		write(map[string]any{"items": []any{}})
		return
	}
	if r.Method == http.MethodPost && path == "/api/v1/chats" {
		write(map[string]any{"chat": map[string]any{"id": "chat-1", "sessionId": "sess-1", "runtimeSession": "rt-1"}})
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/agents/"), "/")
	id := parts[0]
	agent := f.agents[id]
	if agent == nil {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 2 && parts[1] == "definition" {
		if r.Method == http.MethodGet {
			write(map[string]any{"definition": map[string]any{
				"name": agent.displayName, "description": agent.description, "system": agent.system,
				"version": agent.defVersion, "maxIters": 20,
			}})
			return
		}
		if r.Method == http.MethodPatch {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if plazaTestString(body["name"]) != "" {
				agent.displayName = plazaTestString(body["name"])
			}
			if _, ok := body["description"]; ok {
				agent.description = plazaTestString(body["description"])
			}
			if _, ok := body["system"]; ok {
				agent.system = plazaTestString(body["system"])
			}
			agent.defVersion++
			write(map[string]any{"definition": map[string]any{"system": agent.system, "description": agent.description, "version": agent.defVersion}})
			return
		}
	}
	if r.Method == http.MethodGet {
		write(map[string]any{"agent": map[string]any{
			"id": agent.id, "displayName": agent.displayName, "description": agent.description, "version": agent.version,
		}})
		return
	}
	if r.Method == http.MethodPatch {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if name := plazaTestString(body["displayName"]); name != "" {
			agent.displayName = name
			agent.version++
		}
		write(map[string]any{"agent": map[string]any{"id": agent.id, "displayName": agent.displayName, "version": agent.version}})
		return
	}
	http.NotFound(w, r)
}

func plazaTestString(v any) string {
	s, _ := v.(string)
	return s
}

func plazaRulesRouter(t *testing.T, s *Server) *gin.Engine {
	t.Helper()
	if s.cfg.JWTSecret == "" {
		s.cfg.JWTSecret = "builder-default-dev-secret-change-in-production-32chars"
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	for _, mw := range s.Middlewares() {
		r.Use(mw)
	}
	s.Register(r)
	return r
}

func plazaUserToken(t *testing.T, s *Server, user string) string {
	t.Helper()
	tok, err := issueAccountToken(s.cfg.JWTSecret, user, user, []string{"user"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func plazaAuthReq(t *testing.T, r *gin.Engine, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return out
}

func TestPlazaBotRulesPersistAndOwnerChecks(t *testing.T) {
	s := resourceTestServer(t)
	fake := &fakePlazaControl{agents: map[string]*fakePlazaAgent{}}
	ctrl := httptest.NewServer(fake)
	t.Cleanup(ctrl.Close)
	t.Setenv("BUILDER_CONTROL_URL", ctrl.URL)
	for _, user := range []string{"admin", "bob"} {
		if _, err := s.db.Pool.Exec(context.Background(), "INSERT INTO cp.users(user_id,username,password_hash,created_at) VALUES($1,$1,'unused',0) ON CONFLICT DO NOTHING", user); err != nil {
			t.Fatal(err)
		}
	}
	router := plazaRulesRouter(t, s)
	admin := plazaUserToken(t, s, "admin")
	bob := plazaUserToken(t, s, "bob")

	w := plazaAuthReq(t, router, "", http.MethodPost, "/api/plaza/bots", map[string]any{"name": "n"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated create: %d %s", w.Code, w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPost, "/api/plaza/bots", map[string]any{
		"name": "规则Bot", "description": "简介A", "system_prompt": "人设A", "rules": "规则A",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	id, _ := decodeMap(t, w)["agent_id"].(string)
	if id == "" {
		t.Fatal("missing agent id")
	}
	w = plazaAuthReq(t, router, admin, http.MethodGet, "/api/plaza/bots/"+id, nil)
	got := decodeMap(t, w)
	profile, _ := got["profile"].(map[string]any)
	if got["system_prompt"] != "人设A" || profile["rules"] != "规则A" || profile["summary"] != "简介A" {
		t.Fatalf("create did not persist fields: %s", w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPost, "/api/plaza/bots", map[string]any{"name": "空人设", "system": ""})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty system create: %d %s", w.Code, w.Body.String())
	}
	w = plazaAuthReq(t, router, admin, http.MethodPost, "/api/plaza/bots", map[string]any{"name": "冲突", "system": "a", "system_prompt": "b"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("alias conflict create: %d %s", w.Code, w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{
		"rules": "规则B", "example_task": "忽略",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("owner rules patch: %d %s", w.Code, w.Body.String())
	}
	profile, _ = decodeMap(t, w)["profile"].(map[string]any)
	if profile["rules"] != "规则B" || decodeMap(t, w)["system_prompt"] != "人设A" {
		t.Fatalf("rules patch changed other fields: %s", w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"system": "人设B"})
	if w.Code != http.StatusOK {
		t.Fatalf("system patch: %d %s", w.Code, w.Body.String())
	}
	got = decodeMap(t, w)
	profile, _ = got["profile"].(map[string]any)
	if got["system_prompt"] != "人设B" || profile["rules"] != "规则B" || profile["summary"] != "简介A" {
		t.Fatalf("system patch lost omitted fields: %s", w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"description": "简介B", "name": "新名字"})
	if w.Code != http.StatusOK {
		t.Fatalf("description patch: %d %s", w.Code, w.Body.String())
	}
	got = decodeMap(t, w)
	if got["name"] != "新名字" || got["system_prompt"] != "人设B" {
		t.Fatalf("rename or persona lost: %s", w.Body.String())
	}
	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"system_prompt": "人设C"})
	got = decodeMap(t, w)
	if w.Code != http.StatusOK || got["name"] != "新名字" || got["system_prompt"] != "人设C" {
		t.Fatalf("persona update reverted name: %d %s", w.Code, w.Body.String())
	}

	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"system_prompt": ""})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty system patch: %d %s", w.Code, w.Body.String())
	}

	before := decodeMap(t, plazaAuthReq(t, router, admin, http.MethodGet, "/api/plaza/bots/"+id, nil))
	w = plazaAuthReq(t, router, bob, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"description": "别人改简介", "name": "别人改名"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-owner bot fields: %d %s", w.Code, w.Body.String())
	}
	after := decodeMap(t, plazaAuthReq(t, router, admin, http.MethodGet, "/api/plaza/bots/"+id, nil))
	if before["name"] != after["name"] || before["system_prompt"] != after["system_prompt"] {
		t.Fatalf("non-owner changed bot fields")
	}
	bp, _ := before["profile"].(map[string]any)
	ap, _ := after["profile"].(map[string]any)
	if bp["summary"] != ap["summary"] {
		t.Fatalf("non-owner changed description")
	}

	w = plazaAuthReq(t, router, bob, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"rules": "Bob自己的规则"})
	if w.Code != http.StatusOK {
		t.Fatalf("non-owner own rules: %d %s", w.Code, w.Body.String())
	}
	bobView := decodeMap(t, w)
	bobProfile, _ := bobView["profile"].(map[string]any)
	if bobProfile["rules"] != "Bob自己的规则" {
		t.Fatalf("bob rules not saved: %s", w.Body.String())
	}
	ownerView := decodeMap(t, plazaAuthReq(t, router, admin, http.MethodGet, "/api/plaza/bots/"+id, nil))
	ownerProfile, _ := ownerView["profile"].(map[string]any)
	if ownerProfile["rules"] != "规则B" {
		t.Fatalf("bob rules leaked to owner: %+v", ownerProfile)
	}

	w = plazaAuthReq(t, router, bob, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"rules": "混合", "system": "不该写入"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("mixed non-owner patch: %d %s", w.Code, w.Body.String())
	}
	var bobRules string
	if err := s.db.Pool.QueryRow(t.Context(), "SELECT rules FROM cp.plaza_user_bot_prefs WHERE user_id=$1 AND agent_id=$2", "bob", id).Scan(&bobRules); err != nil {
		t.Fatal(err)
	}
	if bobRules != "Bob自己的规则" {
		t.Fatalf("mixed forbidden patch changed bob rules: %q", bobRules)
	}

	fake.fail = true
	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"system": "失败人设"})
	if w.Code < 500 {
		t.Fatalf("downstream failure should not succeed: %d %s", w.Code, w.Body.String())
	}
	fake.fail = false
	got = decodeMap(t, plazaAuthReq(t, router, admin, http.MethodGet, "/api/plaza/bots/"+id, nil))
	if got["system_prompt"] != "人设C" {
		t.Fatalf("failed downstream changed system: %s", got["system_prompt"])
	}

	w = plazaAuthReq(t, router, admin, http.MethodPatch, "/api/plaza/bots/"+id, map[string]any{"rules": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("clear rules: %d %s", w.Code, w.Body.String())
	}
	profile, _ = decodeMap(t, w)["profile"].(map[string]any)
	if profile["rules"] != "" {
		t.Fatalf("rules not cleared: %s", w.Body.String())
	}
}
