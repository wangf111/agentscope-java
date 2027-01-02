package product

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestBotTemplateCenterClonePG(t *testing.T) {
	srv, r := openIsolatedLibraryServer(t)
	ctx := context.Background()
	var mu sync.Mutex
	systems := map[string]string{}

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/agents":
			rows, err := srv.db.Pool.Query(req.Context(), "SELECT id::text, display_name, COALESCE(description,''), status FROM rt.agents")
			if err != nil {
				w.WriteHeader(500)
				return
			}
			defer rows.Close()
			items := []map[string]any{}
			for rows.Next() {
				var id, name, desc, status string
				if rows.Scan(&id, &name, &desc, &status) == nil {
					items = append(items, map[string]any{"id": id, "displayName": name, "description": desc, "status": status})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case req.Method == http.MethodPost && req.URL.Path == "/api/v1/agents":
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			id := uuid.NewString()
			labels, _ := json.Marshal(body["labels"])
			_, err := srv.db.Pool.Exec(req.Context(), "INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, owner_type, owner_ref, status, labels) VALUES ($1::uuid, 'default', 'default', $2, $3, $4, 'user', 'namespace:default:default', 'active', $5::jsonb)",
				id, "bot-"+id[:8], fmtSprint(body["displayName"]), fmtSprint(body["description"]), string(labels))
			if err != nil {
				w.WriteHeader(500)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			systems[id] = plazaMapString(plazaMap(body["definition"])["system"])
			_ = json.NewEncoder(w).Encode(map[string]any{"agent": map[string]any{"id": id}})
		case req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/api/v1/agents/"):
			id := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/api/v1/agents/"), "/definition")
			var name, desc string
			if err := srv.db.Pool.QueryRow(req.Context(), "SELECT display_name, COALESCE(description,'') FROM rt.agents WHERE id::text=$1", id).Scan(&name, &desc); err != nil {
				w.WriteHeader(404)
				return
			}
			if strings.HasSuffix(req.URL.Path, "/definition") {
				_ = json.NewEncoder(w).Encode(map[string]any{"definition": map[string]any{"name": name, "system": systems[id]}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"agent": map[string]any{"id": id, "displayName": name, "description": desc}})
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/chats":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case req.Method == http.MethodPost && req.URL.Path == "/api/v1/chats":
			id := uuid.NewString()
			_ = json.NewEncoder(w).Encode(map[string]any{"chat": map[string]any{"id": id, "sessionId": "sess-" + id[:8], "runtimeSessionId": "rt-" + id[:8]}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(control.Close)
	t.Setenv("BUILDER_CONTROL_URL", control.URL)

	for _, uid := range []string{"author", "colleague", "boss"} {
		oneSentenceSeedUser(t, srv, uid)
	}
	if _, err := srv.db.Pool.Exec(ctx, "UPDATE users SET roles_csv='admin' WHERE user_id='boss'"); err != nil {
		t.Fatal(err)
	}
	seed := func(name, labels, system string) string {
		id := uuid.NewString()
		if _, err := srv.db.Pool.Exec(ctx, "INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, owner_type, owner_ref, status, labels) VALUES ($1::uuid,'default','default',$2,$3,'整理每周进展','user','namespace:default:default','active',$4::jsonb)", id, "k-"+id[:8], name, labels); err != nil {
			t.Fatalf("seed: %v", err)
		}
		mu.Lock()
		systems[id] = system
		mu.Unlock()
		return id
	}
	authorBot := seed("周报助手", "{"+"\"plaza.visibility\":\"private\",\"plaza.owner_id\":\"author\"}", "你是周报助手，负责整理每周工作进展。")
	colleagueBot := seed("同事助手", "{"+"\"plaza.visibility\":\"private\",\"plaza.owner_id\":\"colleague\"}", "你是同事助手。")
	unowned := seed("无主助手", "{}", "无主")

	mustExec := func(sql string, args ...any) {
		if _, err := srv.db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("exec %s: %v", sql, err)
		}
	}
	mustExec("INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, rules, updated_at) VALUES ('author',$1,'先给结论，再列三条要点。',NOW())", authorBot)
	if err := srv.saveReferences(ctx, "author", authorBot, referencesDTO{
		Links:     []referenceLinkDTO{{ID: "reflink_a", Title: "周报规范", URL: "https://example.com/weekly-guide"}},
		Documents: []referenceDocDTO{{ID: "doc_a", Name: "私人文档.txt", Path: "private/doc.txt"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.plazaKVPut(ctx, "bot_avatar", authorBot, gin.H{"avatar_url": "preset:blue-3"}); err != nil {
		t.Fatal(err)
	}
	mustExec("INSERT INTO cp.bot_connector_bindings(binding_id, owner_id, agent_id, template_id, server_name, enabled, params_json, secrets_ciphertext, created_at, updated_at) VALUES ($1,'author',$2,'dingtalk-bot','钉钉机器人',TRUE,'{}', $3, 0, 0)",
		"bind-"+uuid.NewString()[:8], authorBot, []byte("cipher-should-not-leak"))

	call := func(user string, roles []string, method, path string, body any) (int, map[string]any) {
		token, err := issueAccountToken(srv.cfg.JWTSecret, user, user, roles, 0)
		if err != nil {
			t.Fatal(err)
		}
		var req *http.Request
		if body != nil {
			raw, _ := json.Marshal(body)
			req = httptest.NewRequest(method, path, strings.NewReader(string(raw)))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	member := []string{"user"}

	// 1. 普通员工直接把自己的 Bot 保存为模板
	code, pub := call("author", member, http.MethodPost, "/api/plaza/portal/listings/direct", map[string]any{
		"agent_id": authorBot, "publisher_id": "boss", "publisher_name": "伪造作者",
	})
	if code != http.StatusCreated {
		t.Fatalf("direct publish: %d %#v", code, pub)
	}
	listingID := fmtSprint(pub["listing_id"])
	if fmtSprint(pub["publisher_id"]) != "author" {
		t.Fatalf("publisher must be forced to caller, got %#v", pub["publisher_id"])
	}
	pkg := plazaMap(pub["package_json"])
	cfg := plazaMap(pkg["config"])
	if plazaMapString(pkg["schema_version"]) != "agentscope-bot/v1" {
		t.Fatalf("schema_version: %#v", pkg["schema_version"])
	}
	if plazaMapString(cfg["system_prompt"]) != "你是周报助手，负责整理每周工作进展。" {
		t.Fatalf("system_prompt: %#v", cfg["system_prompt"])
	}
	if plazaMapString(cfg["communication_rules"]) != "先给结论，再列三条要点。" {
		t.Fatalf("rules: %#v", cfg["communication_rules"])
	}
	links := plazaPortalMapList(cfg["reference_links"])
	if len(links) != 1 || plazaMapString(links[0]["url"]) != "https://example.com/weekly-guide" {
		t.Fatalf("reference links: %#v", cfg["reference_links"])
	}
	if plazaMapString(cfg["avatar"]) != "preset:blue-3" {
		t.Fatalf("avatar: %#v", cfg["avatar"])
	}
	conns := plazaPortalMapList(cfg["required_connectors"])
	if len(conns) != 1 || plazaMapString(conns[0]["name"]) != "钉钉机器人" {
		t.Fatalf("connector hints: %#v", cfg["required_connectors"])
	}
	rawPkg, _ := json.Marshal(pkg)
	for _, forbidden := range []string{"私人文档", "private/doc.txt", "cipher-should-not-leak"} {
		if strings.Contains(string(rawPkg), forbidden) {
			t.Fatalf("package leaked %q: %s", forbidden, rawPkg)
		}
	}

	// 2. 人设中含明文密钥时拒绝发布
	secretBot := seed("密钥助手", "{"+"\"plaza.visibility\":\"private\",\"plaza.owner_id\":\"author\"}", "调用接口时使用 api_key=sk-abcdef1234567890")
	code, out := call("author", member, http.MethodPost, "/api/plaza/portal/listings/direct", map[string]any{"agent_id": secretBot})
	if code != http.StatusBadRequest {
		t.Fatalf("secret persona should be rejected, got %d %#v", code, out)
	}

	// 3. 他人 Bot / 无主 Bot 不能导出、提交或发布
	for _, target := range []string{authorBot, unowned} {
		for _, tc := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, "/api/plaza/portal/bots/" + target + "/export", nil},
			{http.MethodPost, "/api/plaza/portal/preview-export", map[string]any{"agent_id": target}},
			{http.MethodPost, "/api/plaza/portal/listings/direct", map[string]any{"agent_id": target}},
			{http.MethodPost, "/api/plaza/portal/submissions", map[string]any{"agent_id": target}},
			{http.MethodPost, "/api/plaza/portal/submissions", map[string]any{"source_agent_id": target, "package_json": sampleSanitizedPortalPackage("伪造包")}},
		} {
			code, out := call("colleague", member, tc.method, tc.path, tc.body)
			if code != http.StatusNotFound {
				t.Fatalf("colleague %s %s on %s: %d %#v", tc.method, tc.path, target, code, out)
			}
		}
	}

	// 4. 非作者非管理员不能下架；作者可以下架
	code, out = call("colleague", member, http.MethodPatch, "/api/plaza/portal/listings/"+listingID, map[string]any{"status": "archived"})
	if code != http.StatusForbidden {
		t.Fatalf("non-author archive should be 403, got %d %#v", code, out)
	}
	code, out = call("colleague", member, http.MethodPost, "/api/plaza/portal/listings", map[string]any{"publisher_id": "colleague", "name": "x", "package_json": sampleSanitizedPortalPackage("x")})
	if code != http.StatusForbidden {
		t.Fatalf("member POST listings should be 403, got %d %#v", code, out)
	}

	// 5. 同事浏览模板并一键复制
	code, list := call("colleague", member, http.MethodGet, "/api/plaza/portal/listings", nil)
	if code != 200 || !strings.Contains(toJSON(list), listingID) {
		t.Fatalf("colleague list: %d %#v", code, list)
	}
	code, cloned := call("colleague", member, http.MethodPost, "/api/plaza/portal/import", map[string]any{"listing_id": listingID})
	if code != http.StatusCreated {
		t.Fatalf("clone: %d %#v", code, cloned)
	}
	newID := fmtSprint(cloned["agent_id"])
	if newID == "" || newID == authorBot || fmtSprint(cloned["session_id"]) == "" {
		t.Fatalf("clone result: %#v", cloned)
	}
	var labelsRaw []byte
	if err := srv.db.Pool.QueryRow(ctx, "SELECT labels FROM rt.agents WHERE id::text=$1", newID).Scan(&labelsRaw); err != nil {
		t.Fatal(err)
	}
	labels := map[string]any{}
	_ = json.Unmarshal(labelsRaw, &labels)
	if plazaMapString(labels["plaza.owner_id"]) != "colleague" || plazaMapString(labels["plaza.visibility"]) != "private" {
		t.Fatalf("clone labels: %s", labelsRaw)
	}
	meta := srv.plazaKVGet(ctx, "private_bot_meta", newID)
	if plazaMapString(meta["owner_id"]) != "colleague" || plazaMapString(meta["visibility"]) != "private" {
		t.Fatalf("clone private_bot_meta: %#v", meta)
	}
	mu.Lock()
	gotSystem := systems[newID]
	mu.Unlock()
	if gotSystem != "你是周报助手，负责整理每周工作进展。" {
		t.Fatalf("clone system prompt: %q", gotSystem)
	}
	var rules string
	_ = srv.db.Pool.QueryRow(ctx, "SELECT rules FROM cp.plaza_user_bot_prefs WHERE user_id='colleague' AND agent_id=$1", newID).Scan(&rules)
	if rules != "先给结论，再列三条要点。" {
		t.Fatalf("clone rules: %q", rules)
	}
	clonedRefs := srv.loadReferences(ctx, "colleague", newID)
	if len(clonedRefs.Links) != 1 || clonedRefs.Links[0].URL != "https://example.com/weekly-guide" || len(clonedRefs.Documents) != 0 {
		t.Fatalf("clone references: %#v", clonedRefs)
	}
	if got := plazaMapString(srv.plazaKVGet(ctx, "bot_avatar", newID)["avatar_url"]); got != "preset:blue-3" {
		t.Fatalf("clone avatar: %q", got)
	}

	homeHas := func(user, id string) bool {
		code, home := call(user, member, http.MethodGet, "/api/plaza/home", nil)
		if code != 200 {
			t.Fatalf("%s home %d", user, code)
		}
		return strings.Contains(toJSON(home["bots"]), "\""+id+"\"")
	}
	if !homeHas("colleague", newID) {
		t.Fatalf("colleague should see cloned bot")
	}
	if homeHas("author", newID) {
		t.Fatalf("author must not see colleague clone")
	}
	if code, _ := call("colleague", member, http.MethodGet, "/api/plaza/bots/"+newID, nil); code != 200 {
		t.Fatalf("colleague detail clone: %d", code)
	}
	if code, _ := call("author", member, http.MethodGet, "/api/plaza/bots/"+newID, nil); code != 404 {
		t.Fatalf("author detail clone should be 404, got %d", code)
	}
	_ = colleagueBot

	// 6. 作者下架后不能再复制；不存在的模板 404
	code, out = call("author", member, http.MethodPatch, "/api/plaza/portal/listings/"+listingID, map[string]any{"status": "archived"})
	if code != 200 {
		t.Fatalf("author unpublish: %d %#v", code, out)
	}
	code, out = call("colleague", member, http.MethodPost, "/api/plaza/portal/import", map[string]any{"listing_id": listingID})
	if code != http.StatusNotFound {
		t.Fatalf("import archived should be 404, got %d %#v", code, out)
	}
	code, out = call("colleague", member, http.MethodPost, "/api/plaza/portal/import", map[string]any{"listing_id": "blst-missing"})
	if code != http.StatusNotFound {
		t.Fatalf("import missing should be 404, got %d %#v", code, out)
	}

	// 下架后，只有作者和管理员可以读取、导出或列出该模板
	hasListing := func(list map[string]any, id string) bool {
		items, _ := list["items"].([]any)
		for _, item := range items {
			if plazaMapString(plazaMap(item)["listing_id"]) == id {
				return true
			}
		}
		return false
	}
	archivedReaders := []struct {
		user    string
		roles   []string
		allowed bool
	}{
		{"colleague", member, false},
		{"author", member, true},
		{"boss", []string{"admin"}, true},
	}
	for _, reader := range archivedReaders {
		for _, path := range []string{
			"/api/plaza/portal/listings/" + listingID,
			"/api/plaza/portal/listings/" + listingID + "/export",
			"/api/plaza/bot-listings/" + listingID,
		} {
			code, got := call(reader.user, reader.roles, http.MethodGet, path, nil)
			if reader.allowed {
				if code != http.StatusOK || fmtSprint(got["listing_id"]) != listingID || got["package_json"] == nil {
					t.Fatalf("%s archived GET %s should return package: %d %#v", reader.user, path, code, got)
				}
			} else if code != http.StatusNotFound || got["package_json"] != nil {
				t.Fatalf("%s archived GET %s should be 404 without package: %d %#v", reader.user, path, code, got)
			}
		}
		for _, path := range []string{
			"/api/plaza/portal/listings?includeArchived=true",
			"/api/plaza/bot-listings?includeArchived=true",
			"/api/plaza/listings?includeArchived=true",
		} {
			code, archivedList := call(reader.user, reader.roles, http.MethodGet, path, nil)
			if code != http.StatusOK || hasListing(archivedList, listingID) != reader.allowed {
				t.Fatalf("%s %s allowed=%v: %d %#v", reader.user, path, reader.allowed, code, archivedList)
			}
		}
		code, defaultList := call(reader.user, reader.roles, http.MethodGet, "/api/plaza/portal/listings", nil)
		if code != http.StatusOK || hasListing(defaultList, listingID) {
			t.Fatalf("%s default list should exclude archived: %d %#v", reader.user, code, defaultList)
		}
		code, counter := call(reader.user, reader.roles, http.MethodPost, "/api/plaza/bot-listings/"+listingID+"/counter", map[string]any{"kind": "download"})
		if reader.allowed {
			if code != http.StatusOK {
				t.Fatalf("%s archived counter: %d %#v", reader.user, code, counter)
			}
		} else if code != http.StatusNotFound || counter["package_json"] != nil {
			t.Fatalf("%s archived counter should be 404: %d %#v", reader.user, code, counter)
		}
	}

	code, deniedPatch := call("colleague", member, http.MethodPatch, "/api/plaza/bot-listings/"+listingID, map[string]any{})
	if code != http.StatusForbidden || deniedPatch["package_json"] != nil {
		t.Fatalf("colleague archived legacy patch should be 403: %d %#v", code, deniedPatch)
	}

	code, colleaguePub := call("colleague", member, http.MethodPost, "/api/plaza/portal/listings/direct", map[string]any{"agent_id": colleagueBot})
	if code != http.StatusCreated {
		t.Fatalf("colleague publish: %d %#v", code, colleaguePub)
	}
	colleagueListing := fmtSprint(colleaguePub["listing_id"])
	code, visiblePublished := call("author", member, http.MethodGet, "/api/plaza/portal/listings?includeArchived=true", nil)
	if code != http.StatusOK || !hasListing(visiblePublished, listingID) || !hasListing(visiblePublished, colleagueListing) {
		t.Fatalf("author list should include own archived and others published: %d %#v", code, visiblePublished)
	}
	for _, suffix := range []string{"", "/export"} {
		code, got := call("author", member, http.MethodGet, "/api/plaza/portal/listings/"+colleagueListing+suffix, nil)
		if code != http.StatusOK {
			t.Fatalf("published listing %s should remain readable: %d %#v", suffix, code, got)
		}
	}
	code, ownArchived := call("colleague", member, http.MethodPatch, "/api/plaza/portal/listings/"+colleagueListing, map[string]any{"status": "archived"})
	if code != http.StatusOK {
		t.Fatalf("colleague archive own listing: %d %#v", code, ownArchived)
	}
	code, ownList := call("colleague", member, http.MethodGet, "/api/plaza/portal/listings?includeArchived=true", nil)
	if code != http.StatusOK || !hasListing(ownList, colleagueListing) || hasListing(ownList, listingID) {
		t.Fatalf("colleague list should contain only own archived listing: %d %#v", code, ownList)
	}

	submissionID := "sub-" + uuid.NewString()[:8]
	mustExec("INSERT INTO cp.plaza_bot_submissions(submission_id, source_agent_id, submitter_id, name, package_json, status, published_listing_id) SELECT $1,$2,publisher_id,name,package_json,'approved',listing_id FROM cp.plaza_bot_listings WHERE listing_id=$3", submissionID, authorBot, listingID)
	for _, reader := range archivedReaders {
		code, subs := call(reader.user, reader.roles, http.MethodGet, "/api/plaza/bot-submissions?submitterId=author", nil)
		if code != http.StatusOK || strings.Contains(toJSON(subs), submissionID) != reader.allowed {
			t.Fatalf("%s legacy submissions allowed=%v: %d %#v", reader.user, reader.allowed, code, subs)
		}
	}

	// 旧版用户态写接口必须与门户接口执行相同权限检查
	oneSentenceSeedUser(t, srv, "bob")
	bobBot := seed("bob 助手", `{"plaza.visibility":"private","plaza.owner_id":"bob"}`, "测试助手。")
	admin := []string{"admin"}
	expect := func(want int, user string, roles []string, method, path string, body any) map[string]any {
		t.Helper()
		gotCode, got := call(user, roles, method, path, body)
		if gotCode != want {
			t.Fatalf("%s %s %s: want %d, got %d %#v", user, method, path, want, gotCode, got)
		}
		return got
	}

	// 1. 提交与审核
	bobSubmission := expect(http.StatusCreated, "bob", member, http.MethodPost, "/api/plaza/bot-submissions", map[string]any{
		"submitter_id": "author", "submitter_name": "伪造作者", "name": "bob 提交",
		"agent_id": bobBot, "package_json": sampleSanitizedPortalPackage("bob 提交"),
	})
	legacySubID := fmtSprint(bobSubmission["submission_id"])
	if fmtSprint(bobSubmission["submitter_id"]) != "bob" || fmtSprint(bobSubmission["source_agent_id"]) != bobBot {
		t.Fatalf("legacy submission identity/source: %#v", bobSubmission)
	}
	uploaded := expect(http.StatusCreated, "bob", member, http.MethodPost, "/api/plaza/bot-submissions", map[string]any{
		"submitter_id": "author", "name": "bob 上传",
		"package_json": sampleSanitizedPortalPackage("bob 上传"),
	})
	if fmtSprint(uploaded["submitter_id"]) != "bob" {
		t.Fatalf("uploaded submission must use caller: %#v", uploaded)
	}
	expect(http.StatusBadRequest, "bob", member, http.MethodPost, "/api/plaza/bot-submissions", map[string]any{
		"submitter_id": "bob", "SUBMITTER_ID": "author", "name": "重复字段",
		"package_json": sampleSanitizedPortalPackage("重复字段"),
	})
	caseVariant := expect(http.StatusCreated, "bob", member, http.MethodPost, "/api/plaza/bot-submissions", map[string]any{
		"SUBMITTER_ID": "author", "name": "大小写变体",
		"package_json": sampleSanitizedPortalPackage("大小写变体"),
	})
	if fmtSprint(caseVariant["submitter_id"]) != "bob" {
		t.Fatalf("case variant submission must use caller: %#v", caseVariant)
	}
	for _, field := range []string{"agent_id", "source_agent_id"} {
		for _, hidden := range []string{authorBot, unowned} {
			expect(http.StatusNotFound, "bob", member, http.MethodPost, "/api/plaza/bot-submissions", map[string]any{
				"submitter_id": "author", field: hidden, "name": "越权提交",
				"package_json": sampleSanitizedPortalPackage("越权提交"),
			})
		}
	}
	reviewPath := "/api/plaza/bot-submissions/" + legacySubID + "/review"
	expect(http.StatusForbidden, "bob", member, http.MethodPost, reviewPath, map[string]any{"decision": "approve"})
	var subStatus string
	if err := srv.db.Pool.QueryRow(ctx, "SELECT status FROM cp.plaza_bot_submissions WHERE submission_id=$1", legacySubID).Scan(&subStatus); err != nil {
		t.Fatal(err)
	}
	if subStatus != "pending" {
		t.Fatalf("forbidden review changed submission: %s", subStatus)
	}
	reviewed := expect(http.StatusOK, "boss", admin, http.MethodPost, reviewPath, map[string]any{"decision": "approve", "reviewer_id": "boss"})
	if fmtSprint(plazaMap(reviewed["listing"])["publisher_id"]) != "bob" {
		t.Fatalf("admin review should publish bob submission: %#v", reviewed)
	}
	expect(http.StatusForbidden, "bob", member, http.MethodPost, "/api/plaza/listings/"+listingID+"/review", map[string]any{})
	expect(http.StatusOK, "boss", admin, http.MethodPost, "/api/plaza/listings/"+listingID+"/review", map[string]any{})

	// 2. 直接创建模板
	authorLegacy := expect(http.StatusCreated, "author", member, http.MethodPost, "/api/plaza/portal/listings/direct", map[string]any{"agent_id": authorBot})
	legacyListing := fmtSprint(authorLegacy["listing_id"])
	bossBot := seed("管理员助手", `{"plaza.visibility":"private","plaza.owner_id":"boss"}`, "测试助手。")
	for _, path := range []string{"/api/plaza/bot-listings", "/api/plaza/listings", "/api/plaza/portal/listings"} {
		payload := map[string]any{
			"publisher_id": "author", "publisher_name": "伪造作者", "name": "管理员模板",
			"package_json": sampleSanitizedPortalPackage("管理员模板"),
		}
		expect(http.StatusForbidden, "bob", member, http.MethodPost, path, payload)
		created := expect(http.StatusCreated, "boss", admin, http.MethodPost, path, payload)
		if fmtSprint(created["publisher_id"]) != "boss" {
			t.Fatalf("%s must force publisher to caller: %#v", path, created)
		}
		for _, field := range []string{"agent_id", "source_agent_id"} {
			expect(http.StatusNotFound, "boss", admin, http.MethodPost, path, map[string]any{
				field: authorBot, "publisher_id": "author", "name": "越权模板",
				"package_json": sampleSanitizedPortalPackage("越权模板"),
			})
		}
		fromSource := expect(http.StatusCreated, "boss", admin, http.MethodPost, path, map[string]any{
			"agent_id": bossBot, "publisher_id": "author",
		})
		if fmtSprint(fromSource["publisher_id"]) != "boss" {
			t.Fatalf("%s source listing publisher: %#v", path, fromSource)
		}
	}

	// 3. 已发布和已下架模板的编辑
	for _, status := range []string{"published", "archived"} {
		mustExec("UPDATE cp.plaza_bot_listings SET status=$2 WHERE listing_id=$1", legacyListing, status)
		for _, prefix := range []string{"/api/plaza/bot-listings/", "/api/plaza/listings/"} {
			path := prefix + legacyListing
			expect(http.StatusForbidden, "bob", member, http.MethodPatch, path, map[string]any{"name": "越权改名", "status": "archived"})
			var gotName, gotStatus string
			if err := srv.db.Pool.QueryRow(ctx, "SELECT name, status FROM cp.plaza_bot_listings WHERE listing_id=$1", legacyListing).Scan(&gotName, &gotStatus); err != nil {
				t.Fatal(err)
			}
			if gotName == "越权改名" || gotStatus != status {
				t.Fatalf("forbidden patch changed listing: %s %s", gotName, gotStatus)
			}
			own := expect(http.StatusOK, "author", member, http.MethodPatch, path, map[string]any{"name": "作者改名"})
			if fmtSprint(own["name"]) != "作者改名" || fmtSprint(own["status"]) != status {
				t.Fatalf("author patch: %#v", own)
			}
			byAdmin := expect(http.StatusOK, "boss", admin, http.MethodPatch, path, map[string]any{"description": "管理员修改"})
			if fmtSprint(byAdmin["description"]) != "管理员修改" || fmtSprint(byAdmin["status"]) != status {
				t.Fatalf("admin patch: %#v", byAdmin)
			}
		}
	}

	// 其他共用旧路由
	expect(http.StatusForbidden, "bob", member, http.MethodPut, "/api/plaza/memory/author/"+authorBot+"/toggle", map[string]any{"enabled": false})
	expect(http.StatusOK, "author", member, http.MethodPut, "/api/plaza/memory/author/"+authorBot+"/toggle", map[string]any{"enabled": true})
	expect(http.StatusNotFound, "bob", member, http.MethodPost, "/api/plaza/evolution/"+authorBot+"/proposals", map[string]any{
		"kind": "system_prompt", "title": "越权提案", "proposed_content": "新内容", "submitter_id": "author",
	})
	expect(http.StatusNotFound, "bob", member, http.MethodPost, "/api/plaza/evolution/"+authorBot+"/rollback", map[string]any{
		"target_version": 1, "reviewer_id": "author",
	})
	group := expect(http.StatusOK, "author", member, http.MethodPost, "/api/plaza/groups", map[string]any{"name": "作者群"})
	groupPath := "/api/plaza/groups/" + fmtSprint(group["id"])
	expect(http.StatusForbidden, "bob", member, http.MethodPatch, groupPath, map[string]any{"name": "越权群名"})
	expect(http.StatusForbidden, "bob", member, http.MethodPost, groupPath+"/stop", map[string]any{})
	expect(http.StatusForbidden, "bob", member, http.MethodPost, groupPath+"/members", map[string]any{"member_bot_ids": []string{}})
	expect(http.StatusForbidden, "bob", member, http.MethodPost, groupPath+"/messages", map[string]any{"content": "越权消息"})
	expect(http.StatusOK, "author", member, http.MethodPatch, groupPath, map[string]any{"name": "作者新群名"})
	expect(http.StatusOK, "author", member, http.MethodPost, groupPath+"/messages", map[string]any{"content": "作者消息"})

	// 内部服务路由继续信任内部调用方提供的发布者
	expect(http.StatusNotFound, "bob", member, http.MethodPost, "/api/plaza/schedules", map[string]any{
		"agent_id": authorBot, "cron_expression": "0 9 * * *", "prompt": "越权定时任务",
	})
	expect(http.StatusForbidden, "bob", member, http.MethodGet, "/api/plaza/admin/enterprise-roles", nil)
	expect(http.StatusForbidden, "bob", member, http.MethodPut, "/api/plaza/admin/enterprise-roles/bob", map[string]any{"roles": []string{"admin"}})
	expect(http.StatusOK, "boss", admin, http.MethodGet, "/api/plaza/admin/enterprise-roles", nil)
	expect(http.StatusOK, "boss", admin, http.MethodPut, "/api/plaza/admin/enterprise-roles/bob", map[string]any{"roles": []string{"member"}, "granted_by": "author"})
	verifyLegacyInternalRoutes(t, srv)

	// 7. 审核接口仅管理员/审核员
	code, out = call("colleague", member, http.MethodPost, "/api/plaza/portal/submissions/none/review", map[string]any{"decision": "approve"})
	if code != http.StatusForbidden {
		t.Fatalf("member review should be 403, got %d %#v", code, out)
	}
	code, out = call("boss", []string{"admin"}, http.MethodPatch, "/api/plaza/portal/listings/"+listingID, map[string]any{"status": "published"})
	if code != 200 {
		t.Fatalf("admin republish: %d %#v", code, out)
	}
}

func verifyLegacyInternalRoutes(t *testing.T, srv *Server) {
	t.Helper()
	old := srv.cfg.InternalToken
	srv.cfg.InternalToken = "test-internal-token-legacy-routes-0001"
	defer func() { srv.cfg.InternalToken = old }()
	internal := gin.New()
	for _, mw := range srv.Middlewares() {
		internal.Use(mw)
	}
	srv.Register(internal)
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Builder-Internal-Token", srv.cfg.InternalToken)
		w := httptest.NewRecorder()
		internal.ServeHTTP(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != want {
			t.Fatalf("internal %s %s: want %d, got %d %s", method, path, want, w.Code, w.Body.String())
		}
		return out
	}
	listing := call(http.MethodPost, "/api/internal/plaza/bot-listings", map[string]any{
		"publisher_id": "author", "name": "内部模板", "package_json": sampleSanitizedPortalPackage("内部模板"),
	}, http.StatusCreated)
	if fmtSprint(listing["publisher_id"]) != "author" {
		t.Fatalf("internal listing publisher changed: %#v", listing)
	}
	call(http.MethodPatch, "/api/internal/plaza/bot-listings/"+fmtSprint(listing["listing_id"]), map[string]any{"status": "archived"}, http.StatusOK)
	sub := call(http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"submitter_id": "author", "name": "内部提交", "package_json": sampleSanitizedPortalPackage("内部提交"),
	}, http.StatusCreated)
	if fmtSprint(sub["submitter_id"]) != "author" {
		t.Fatalf("internal submission identity changed: %#v", sub)
	}
	call(http.MethodPost, "/api/internal/plaza/bot-submissions/"+fmtSprint(sub["submission_id"])+"/review", map[string]any{"decision": "approve", "reviewer_id": "boss"}, http.StatusOK)
}
