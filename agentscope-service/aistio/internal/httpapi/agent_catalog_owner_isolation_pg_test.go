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
	"github.com/spring-ai-alibaba/aistio/internal/product"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/postgres"
	"golang.org/x/crypto/bcrypt"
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
}
