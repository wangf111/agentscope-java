package product

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func openIsolatedLibraryServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("AISTIO_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("AISTIO_TEST_POSTGRES_DSN must be a PostgreSQL URL")
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	dbName := "lib_refs_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quotedDB := pgx.Identifier{dbName}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quotedDB); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+quotedDB+" WITH (FORCE)"); err != nil {
			t.Errorf("drop isolated test database: %v", err)
		}
	})

	u.Path = "/" + dbName
	q := u.Query()
	q.Set("search_path", "public")
	u.RawQuery = q.Encode()
	productDSN := u.String()

	initConn, err := pgx.Connect(ctx, productDSN)
	if err != nil {
		t.Fatalf("connect isolated test database: %v", err)
	}
	_, err = initConn.Exec(ctx, "CREATE SCHEMA rt")
	_ = initConn.Close(ctx)
	if err != nil {
		t.Fatalf("create rt schema: %v", err)
	}

	q.Set("search_path", "rt")
	u.RawQuery = q.Encode()
	runtimeDSN := u.String()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: runtimeDSN})
	if err != nil {
		t.Fatalf("migrate runtime store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := Open(ctx, Config{
		DSN:           productDSN,
		JWTSecret:     "test-jwt-secret-library-references-0001",
		WorkspaceRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open product server: %v", err)
	}
	t.Cleanup(srv.Close)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(srv.jwtMiddleware())
	srv.Register(r)
	return srv, r
}

func TestLibraryMetaAndReferencesPG(t *testing.T) {
	srv, r := openIsolatedLibraryServer(t)
	ctx := context.Background()
	for _, uid := range []string{"user-lib-1", "user-lib-2"} {
		if _, err := srv.db.Pool.Exec(ctx, "INSERT INTO cp.users(user_id,username,password_hash,created_at) VALUES($1,$1,'unused',0) ON CONFLICT DO NOTHING", uid); err != nil {
			t.Fatalf("seed user %s: %v", uid, err)
		}
	}
	token, err := issueAccountToken(srv.cfg.JWTSecret, "user-lib-1", "demo", []string{"user"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	agentID := uuid.NewString()
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, owner_type, owner_ref, status, labels)
		VALUES ($1::uuid,'default','default',$2,'lib bot','user','namespace:default:default','active',$3::jsonb)`, agentID, "k-"+agentID[:8], `{"plaza.visibility":"private","plaza.owner_id":"user-lib-1"}`); err != nil {
		t.Fatalf("seed library bot: %v", err)
	}

	putJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w := putJSON(http.MethodPut, "/api/plaza/bots/"+agentID+"/library/star", map[string]any{"path": "outbox/a.md", "starred": true})
	if w.Code != 200 {
		t.Fatalf("star status %d body %s", w.Code, w.Body.String())
	}
	w = putJSON(http.MethodPut, "/api/plaza/bots/"+agentID+"/library/remove", map[string]any{"path": "inbox/b.txt", "removed": true})
	if w.Code != 200 {
		t.Fatalf("remove status %d body %s", w.Code, w.Body.String())
	}
	w = putJSON(http.MethodGet, "/api/plaza/bots/"+agentID+"/library", nil)
	if w.Code != 200 {
		t.Fatalf("get library %d", w.Code)
	}
	var meta libraryMetaDTO
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if !containsString(meta.Stars, "outbox/a.md") || !containsString(meta.Removed, "inbox/b.txt") {
		t.Fatalf("unexpected meta %#v", meta)
	}

	w = putJSON(http.MethodPost, "/api/plaza/bots/"+agentID+"/references/links", map[string]any{"title": "SOP", "url": "https://example.com/sop"})
	if w.Code != 201 {
		t.Fatalf("add link %d %s", w.Code, w.Body.String())
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "guide.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("# guide"))
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/plaza/bots/"+agentID+"/references/files", &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatalf("upload %d %s", w.Code, w.Body.String())
	}
	var doc referenceDocDTO
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.Path, "references/") {
		t.Fatalf("path %s", doc.Path)
	}
	full := filepath.Join(srv.userBotReferencesDir(agentID, "user-lib-1"), filepath.Base(doc.Path))
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("missing on-disk file: %v", err)
	}

	hint := srv.buildReferencesHint(context.Background(), "user-lib-1", agentID)
	if !strings.Contains(hint, "references/") || !strings.Contains(hint, "https://example.com/sop") {
		t.Fatalf("hint=%q", hint)
	}

	other, err := issueAccountToken(srv.cfg.JWTSecret, "user-lib-2", "demo", []string{"user"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/plaza/bots/"+agentID+"/references", nil)
	req.Header.Set("Authorization", "Bearer "+other)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("other user get %d body %s", w.Code, w.Body.String())
	}
}
