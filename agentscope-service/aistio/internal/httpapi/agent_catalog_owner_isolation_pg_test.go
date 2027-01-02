package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	model "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/product"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/postgres"
	"golang.org/x/crypto/bcrypt"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestCatalogAgentOwnerIsolationPG(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("AISTIO_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	dbName := "catalog_owner_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quoted := pgx.Identifier{dbName}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+quoted+" WITH (FORCE)")
	})
	u.Path = "/" + dbName
	q := u.Query()
	q.Set("search_path", "public")
	u.RawQuery = q.Encode()
	productDSN := u.String()
	initConn, err := pgx.Connect(ctx, productDSN)
	if err != nil {
		t.Fatal(err)
	}
	_, err = initConn.Exec(ctx, "CREATE SCHEMA rt")
	_ = initConn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	q.Set("search_path", "rt")
	u.RawQuery = q.Encode()
	runtimeDSN := u.String()

	p, err := product.Open(ctx, product.Config{DSN: productDSN, JWTSecret: "test-jwt-secret-catalog-owner-0001", WorkspaceRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	st, err := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: runtimeDSN})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := pgxpool.New(ctx, runtimeDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"admin", "alice"} {
		if _, err := db.Exec(ctx, `INSERT INTO cp.users(user_id,username,password_hash,roles_csv,created_at) VALUES($1,$1,$2,'user',0) ON CONFLICT DO NOTHING`, id, string(hash)); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(name, labels string) string {
		id := uuid.NewString()
		if _, err := db.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, owner_type, owner_ref, status, labels)
			VALUES ($1::uuid,'default','default',$2,$3,'user','namespace:default:default','active',$4::jsonb)`, id, "k-"+id[:8], name, labels); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
		return id
	}
	adminPrivate := seed("admin private", `{"plaza.visibility":"private","plaza.owner_id":"admin"}`)
	alicePrivate := seed("alice private", `{"plaza.visibility":"private","plaza.owner_id":"alice"}`)
	publicBot := seed("public", `{"plaza.visibility":"public"}`)

	s := NewServer(ServerOptions{Store: st, Product: p, AuthToken: "test-service", DefaultTenant: "default"})
	request := func(token, method, path, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.router.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	login := func(id string) string {
		code, body := request("", "POST", "/api/auth/login", `{"username":"`+id+`","password":"test-password"}`)
		if code != 200 {
			t.Fatalf("login %s: %d %s", id, code, body)
		}
		var response struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(body), &response); err != nil || response.Token == "" {
			t.Fatal(body, err)
		}
		return response.Token
	}
	alice := login("alice")
	code, body := request(alice, http.MethodGet, "/api/v1/agents?tenant=default&namespace=default", "")
	if code != 200 {
		t.Fatalf("list: %d %s", code, body)
	}
	if strings.Contains(body, adminPrivate) || strings.Contains(body, publicBot) {
		t.Fatalf("alice list leaked hidden bots: %s", body)
	}
	if !strings.Contains(body, alicePrivate) {
		t.Fatalf("alice list missing own bot: %s", body)
	}
	for _, id := range []string{adminPrivate, publicBot} {
		code, body = request(alice, http.MethodGet, "/api/v1/agents/"+id, "")
		if code != 404 {
			t.Fatalf("alice get %s: %d %s", id, code, body)
		}
		code, body = request(alice, http.MethodGet, "/api/v1/agents/"+id+"/definition", "")
		if code != 404 {
			t.Fatalf("alice definition %s: %d %s", id, code, body)
		}
		if strings.Contains(body, "system") {
			t.Fatalf("definition leaked: %s", body)
		}
	}
	code, body = request(alice, http.MethodGet, "/api/v1/agents/"+alicePrivate, "")
	if code != 200 {
		t.Fatalf("alice own agent: %d %s", code, body)
	}
	if _, err := db.Exec(ctx, `INSERT INTO cp.agents (owner_id, agent_id, name, sys_prompt, created_at, updated_at) VALUES ('namespace:default:default',$1,'alice private','alice prompt',0,0)`, alicePrivate); err != nil {
		t.Fatal(err)
	}
	code, body = request(alice, http.MethodGet, "/api/v1/agents/"+alicePrivate+"/definition", "")
	if code != 200 || !strings.Contains(body, "alice prompt") {
		t.Fatalf("alice own definition: %d %s", code, body)
	}

	for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
		if _, err := db.Exec(ctx, `INSERT INTO cp.agents (owner_id, agent_id, name, description, sys_prompt, created_at, updated_at) VALUES ('namespace:default:default',$1,$2,'orig-desc','secret-prompt-'||$1,0,0) ON CONFLICT DO NOTHING`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	code, body = request(alice, http.MethodGet, "/api/v1/chat-agents?tenant=default&namespace=default", "")
	if code != 200 {
		t.Fatalf("chat-agents: %d %s", code, body)
	}
	if strings.Contains(body, adminPrivate) || strings.Contains(body, publicBot) || !strings.Contains(body, alicePrivate) {
		t.Fatalf("chat-agents ownership: %s", body)
	}
	code, body = request(alice, http.MethodPost, "/api/v1/chats", `{"tenant":"default","namespace":"default","agentId":"`+adminPrivate+`"}`)
	if code != 404 {
		t.Fatalf("alice create chat on admin bot: %d %s", code, body)
	}

	type call struct{ method, path, body string }
	hiddenCalls := func(id string) []call {
		return []call{
			{http.MethodGet, "/api/v1/agents/" + id + "/versions", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/versions/1", ""},
			{http.MethodPatch, "/api/v1/agents/" + id, `{"description":"hacked"}`},
			{http.MethodPatch, "/api/v1/agents/" + id + "/definition", `{"system":"hacked"}`},
			{http.MethodGet, "/api/v1/agents/" + id + "/bindings", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/overview", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/workspace-capabilities", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/instances", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/runtime-inventory", ""},
			{http.MethodGet, "/api/v1/agents/" + id + "/hosted-settings", ""},
			{http.MethodGet, "/api/v1/agent-runtime-policies/" + id + "?tenant=default&namespace=default", ""},
			{http.MethodGet, "/api/agents/" + id + "/connectors", ""},
			{http.MethodGet, "/api/plaza/bots/" + id, ""},
			{http.MethodGet, "/api/plaza/bots/" + id + "/memory", ""},
			{http.MethodGet, "/api/plaza/bots/" + id + "/library", ""},
			{http.MethodGet, "/api/plaza/models/bots/" + id, ""},
			{http.MethodGet, "/api/plaza/portal/bots/" + id + "/export", ""},
		}
	}
	for _, id := range []string{adminPrivate, publicBot} {
		for _, tc := range hiddenCalls(id) {
			code, body = request(alice, tc.method, tc.path, tc.body)
			if code != 404 {
				t.Fatalf("alice %s %s: %d %s", tc.method, tc.path, code, body)
			}
			if strings.Contains(body, "secret-prompt") {
				t.Fatalf("leaked prompt %s %s: %s", tc.method, tc.path, body)
			}
		}
		var desc string
		if err := db.QueryRow(ctx, `SELECT COALESCE(description,'') FROM rt.agents WHERE id::text=$1`, id).Scan(&desc); err != nil {
			t.Fatal(err)
		}
		if desc == "hacked" {
			t.Fatalf("hidden bot %s description mutated", id)
		}
	}

	for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
		for _, path := range []string{
			"/api/v1/agents/" + id,
			"/api/v1/agents/" + id + "/versions",
			"/api/v1/agents/" + id + "/bindings",
			"/api/v1/agents/" + id + "/instances",
		} {
			code, body = request("test-service", http.MethodGet, path, "")
			if code != 200 {
				t.Fatalf("service %s: %d %s", path, code, body)
			}
		}
	}

	ns, err := st.Access().PutNamespace(ctx, &model.Namespace{Tenant: "default", Name: "resource-check", DisplayName: "Resource check", Kind: "shared", Owner: "alice"}, 0, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE rt.agents SET namespace='resource-check', owner_ref='namespace:default:resource-check' WHERE id=ANY($1::uuid[])", []string{adminPrivate, publicBot, alicePrivate}); err != nil {
		t.Fatal(err)
	}
	resourceBase := "/api/v1/namespaces/" + ns.Name + "/resources"
	code, body = request(alice, http.MethodGet, resourceBase, "")
	if code != 200 {
		t.Fatalf("alice namespace resources: %d %s", code, body)
	}
	if !strings.Contains(body, alicePrivate) {
		t.Fatalf("alice namespace resources missing own bot: %s", body)
	}
	for _, hidden := range []string{adminPrivate, publicBot, "admin private"} {
		if strings.Contains(body, hidden) {
			t.Fatalf("alice namespace resources leaked %s: %s", hidden, body)
		}
	}
	var resourceList struct {
		Items []struct {
			Resource model.ResourceDescriptor `json:"resource"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &resourceList); err != nil {
		t.Fatal(err)
	}
	for _, item := range resourceList.Items {
		if item.Resource.Kind == "agent" && item.Resource.ID != alicePrivate {
			t.Fatalf("alice namespace resources contains another agent: %s", body)
		}
	}
	policyBody := func() string {
		current, err := st.Access().GetNamespace(ctx, "default", "resource-check")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"version": current.Version, "policy": map[string]any{"mode": "inherit"}})
		return string(raw)
	}
	// 静态服务令牌原本就不是命名空间成员；这些资源接口保持原有的 404。
	assertStaticUnchanged := func(method, path string) {
		t.Helper()
		payload := ""
		if method == http.MethodPut {
			payload = policyBody()
		}
		code, body := request("test-service", method, path, payload)
		if code != 404 || !strings.Contains(body, "resource not found in authorized scope") {
			t.Fatalf("static token %s %s changed: %d %s", method, path, code, body)
		}
	}

	// 非控制台服务身份：通过 Kubernetes TokenReview 获得 admin 组。
	kube := kubefake.NewSimpleClientset()
	kube.PrependReactor("create", "tokenreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, &authenticationv1.TokenReview{Status: authenticationv1.TokenReviewStatus{
			Authenticated: true,
			User:          authenticationv1.UserInfo{Username: "service-admin", Groups: []string{"admin"}},
		}}, nil
	})
	kube.PrependReactor("create", "subjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true}}, nil
	})
	serviceServer := NewServer(ServerOptions{Store: st, Product: p, KubeClient: kube, DefaultTenant: "default"})
	serviceRequest := func(method, path, payload string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer test-kube-service")
		w := httptest.NewRecorder()
		serviceServer.router.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	code, body = serviceRequest(http.MethodGet, resourceBase, "")
	if code != 200 || !strings.Contains(body, alicePrivate) || !strings.Contains(body, adminPrivate) || !strings.Contains(body, publicBot) {
		t.Fatalf("service namespace resources: %d %s", code, body)
	}

	before, err := st.Access().GetNamespace(ctx, "default", "resource-check")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{adminPrivate, publicBot} {
		path := resourceBase + "/agent/" + id + "/access"
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			payload := ""
			if method == http.MethodPut {
				payload = policyBody()
			}
			code, body = request(alice, method, path, payload)
			if code != 404 {
				t.Fatalf("alice %s %s: %d %s", method, path, code, body)
			}
			if strings.Contains(body, "admin private") || strings.Contains(body, "\"resource\"") {
				t.Fatalf("alice %s %s leaked resource: %s", method, path, body)
			}
		}
	}
	after, err := st.Access().GetNamespace(ctx, "default", "resource-check")
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version {
		t.Fatalf("hidden resource access changed namespace version: before=%d after=%d", before.Version, after.Version)
	}
	checkAccess := func(token, id string) {
		t.Helper()
		path := resourceBase + "/agent/" + id + "/access"
		code, body := request(token, http.MethodGet, path, "")
		if code != 200 || !strings.Contains(body, id) {
			t.Fatalf("GET %s: %d %s", path, code, body)
		}
		code, body = request(token, http.MethodPut, path, policyBody())
		if code != 200 {
			t.Fatalf("PUT %s: %d %s", path, code, body)
		}
	}
	checkAccess(alice, alicePrivate)
	assertStaticUnchanged(http.MethodGet, resourceBase)
	for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
		path := resourceBase + "/agent/" + id + "/access"
		assertStaticUnchanged(http.MethodGet, path)
		assertStaticUnchanged(http.MethodPut, path)
		code, body := serviceRequest(http.MethodGet, path, "")
		if code != 200 || !strings.Contains(body, id) {
			t.Fatalf("service GET %s: %d %s", path, code, body)
		}
		code, body = serviceRequest(http.MethodPut, path, policyBody())
		if code != 200 {
			t.Fatalf("service PUT %s: %d %s", path, code, body)
		}
	}

	// 未挂载 product 的服务端保持原有行为。
	unmounted := NewServer(ServerOptions{Store: st, KubeClient: kube, DefaultTenant: "default"})
	r := httptest.NewRequest(http.MethodGet, resourceBase, nil)
	r.Header.Set("Authorization", "Bearer test-kube-service")
	w := httptest.NewRecorder()
	unmounted.router.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), adminPrivate) || !strings.Contains(w.Body.String(), publicBot) {
		t.Fatalf("unmounted product namespace resources: %d %s", w.Code, w.Body.String())
	}

	// 回到 default 命名空间，验证目录 Agent 与 managed-agent 两类资源。
	if _, err := db.Exec(ctx, "UPDATE rt.agents SET namespace='default', owner_ref='namespace:default:default' WHERE id=ANY($1::uuid[])", []string{adminPrivate, publicBot, alicePrivate}); err != nil {
		t.Fatal(err)
	}
	defaultNS, err := st.Access().GetNamespace(ctx, "default", "default")
	if err != nil {
		t.Fatal(err)
	}
	// default 是全局命名空间，普通用户默认不能管理资源权限。
	// 为三个 Bot 授予 alice 管理权限，验证隐藏 Bot 仍由归属守卫拦截。
	if defaultNS.Resources == nil {
		defaultNS.Resources = map[string]model.ResourcePolicy{}
	}
	for _, kind := range []string{"agent", "managed-agent"} {
		for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
			defaultNS.Resources[kind+":"+id] = model.ResourcePolicy{Mode: "inherit", Users: map[string][]string{"alice": {"manage"}}}
		}
	}
	if _, err := st.Access().PutNamespace(ctx, defaultNS, defaultNS.Version, "alice"); err != nil {
		t.Fatal(err)
	}
	defaultPolicy := func() string {
		current, err := st.Access().GetNamespace(ctx, "default", "default")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"version": current.Version, "policy": map[string]any{"mode": "inherit"}})
		return string(raw)
	}
	assertManagedHidden := func() {
		t.Helper()
		code, body := request(alice, http.MethodGet, "/api/v1/namespaces/default/resources", "")
		if code != 200 {
			t.Fatalf("alice default resources: %d %s", code, body)
		}
		var list struct {
			Items []struct {
				Resource model.ResourceDescriptor `json:"resource"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(body), &list); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, item := range list.Items {
			seen[item.Resource.Key()] = true
		}
		for _, kind := range []string{"agent", "managed-agent"} {
			if !seen[kind+":"+alicePrivate] {
				t.Errorf("alice default resources missing own %s: %s", kind, body)
			}
			for _, id := range []string{adminPrivate, publicBot} {
				if seen[kind+":"+id] || strings.Contains(body, id) {
					t.Errorf("alice default resources leaked %s %s: %s", kind, id, body)
				}
			}
		}
	}
	assertManagedHidden()

	beforeDefault, err := st.Access().GetNamespace(ctx, "default", "default")
	if err != nil {
		t.Fatal(err)
	}
	beforeDefaultJSON, _ := json.Marshal(beforeDefault)
	for _, kind := range []string{"agent", "managed-agent"} {
		for _, id := range []string{adminPrivate, publicBot} {
			path := "/api/v1/namespaces/default/resources/" + kind + "/" + id + "/access"
			for _, method := range []string{http.MethodGet, http.MethodPut} {
				payload := ""
				if method == http.MethodPut {
					payload = defaultPolicy()
				}
				code, body := request(alice, method, path, payload)
				if code != 404 || !strings.Contains(body, `{"error":"not found"}`) {
					t.Errorf("alice %s %s: %d %s", method, path, code, body)
				}
				if strings.Contains(body, id) {
					t.Errorf("alice %s %s leaked data: %s", method, path, body)
				}
			}
		}
	}
	afterDefault, err := st.Access().GetNamespace(ctx, "default", "default")
	if err != nil {
		t.Fatal(err)
	}
	afterDefaultJSON, _ := json.Marshal(afterDefault)
	if string(beforeDefaultJSON) != string(afterDefaultJSON) {
		t.Errorf("hidden default resource access mutated namespace")
	}

	ownManaged := "/api/v1/namespaces/default/resources/managed-agent/" + alicePrivate + "/access"
	if code, body := request(alice, http.MethodGet, ownManaged, ""); code != 200 || !strings.Contains(body, alicePrivate) {
		t.Errorf("alice own managed-agent GET: %d %s", code, body)
	}
	if code, body := request(alice, http.MethodPut, ownManaged, defaultPolicy()); code != 200 {
		t.Errorf("alice own managed-agent PUT: %d %s", code, body)
	}

	code, body = serviceRequest(http.MethodGet, "/api/v1/namespaces/default/resources", "")
	if code != 200 {
		t.Fatalf("service default resources: %d %s", code, body)
	}
	for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
		for _, kind := range []string{"agent", "managed-agent"} {
			path := "/api/v1/namespaces/default/resources/" + kind + "/" + id + "/access"
			c, b := serviceRequest(http.MethodGet, path, "")
			if c != 200 || !strings.Contains(b, id) || !strings.Contains(b, "\""+kind+"\"") {
				t.Errorf("service GET %s: %d %s", path, c, b)
			}
		}
	}
	var serviceList struct {
		Items []struct {
			Resource model.ResourceDescriptor `json:"resource"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &serviceList); err != nil {
		t.Fatal(err)
	}
	serviceSeen := map[string]bool{}
	for _, item := range serviceList.Items {
		serviceSeen[item.Resource.Key()] = true
	}
	for _, id := range []string{adminPrivate, publicBot, alicePrivate} {
		for _, kind := range []string{"agent", "managed-agent"} {
			if !serviceSeen[kind+":"+id] {
				t.Errorf("service default resources missing %s %s", kind, id)
			}
			path := "/api/v1/namespaces/default/resources/" + kind + "/" + id + "/access"
			c, b := serviceRequest(http.MethodPut, path, defaultPolicy())
			if c != 200 {
				t.Errorf("service PUT %s: %d %s", path, c, b)
			}
		}
	}
}
