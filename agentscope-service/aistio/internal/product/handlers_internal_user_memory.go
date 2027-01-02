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
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type internalUserMemoryProfileDTO struct {
	RoleTitle        string `json:"roleTitle"`
	ReplyStyle       string `json:"replyStyle"`
	ReplyStyleCustom string `json:"replyStyleCustom"`
	CustomRules      string `json:"customRules"`
}

type internalHotMemoryFactDTO struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Fact     string `json:"fact"`
}

type internalCommunicationPrefDTO struct {
	Rules       string   `json:"rules"`
	Preferences []string `json:"preferences"`
}

type internalUserMemoryContextResponse struct {
	SessionID         string                       `json:"sessionId"`
	ResolvedUserID    string                       `json:"resolvedUserId"`
	AgentID           string                       `json:"agentId"`
	GlobalEnabled     bool                         `json:"globalEnabled"`
	BotMemoryEnabled  bool                         `json:"botMemoryEnabled"`
	Profile           internalUserMemoryProfileDTO `json:"profile"`
	HotFacts          []internalHotMemoryFactDTO   `json:"hotFacts"`
	CommunicationPref internalCommunicationPrefDTO `json:"communicationPref"`
	HasColdMemory     bool                         `json:"hasColdMemory"`
	ReferencesHint    string                       `json:"referencesHint"`
}

type internalColdMemoryHitDTO struct {
	Source  string `json:"source"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content"`
	Score   int    `json:"score"`
}

type internalUserMemorySearchResponse struct {
	SessionID      string                     `json:"sessionId"`
	ResolvedUserID string                     `json:"resolvedUserId"`
	AgentID        string                     `json:"agentId"`
	GlobalEnabled  bool                       `json:"globalEnabled"`
	Query          string                     `json:"query"`
	TotalMatched   int                        `json:"totalMatched"`
	Truncated      bool                       `json:"truncated"`
	Items          []internalColdMemoryHitDTO `json:"items"`
}

// resolveSessionHumanUserID maps a managed session (whose cp.sessions.owner_id may be a
// namespace owner like "namespace:default:default") to the actual human user_id stored in
// rt.chat_conversations.creator_ref. Falls back to sess.OwnerID when it is already a direct
// user id (not a namespace owner).
func (s *Server) resolveSessionHumanUserID(ctx context.Context, sess sessionRow) string {
	var creator string
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT creator_ref FROM rt.chat_conversations WHERE runtime_session_id = $1 ORDER BY created_at DESC LIMIT 1`,
		sess.SessionID,
	).Scan(&creator); err == nil && strings.TrimSpace(creator) != "" {
		return strings.TrimSpace(creator)
	}

	if sess.ExternalKey != nil {
		ext := strings.TrimSpace(*sess.ExternalKey)
		if strings.HasPrefix(ext, "chat|") {
			parts := strings.Split(ext, "|")
			if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
				if err := s.db.Pool.QueryRow(ctx,
					`SELECT creator_ref FROM rt.chat_conversations WHERE id::text = $1 LIMIT 1`,
					strings.TrimSpace(parts[1]),
				).Scan(&creator); err == nil && strings.TrimSpace(creator) != "" {
					return strings.TrimSpace(creator)
				}
			}
		}
	}

	owner := strings.TrimSpace(sess.OwnerID)
	if owner != "" && !strings.HasPrefix(owner, "namespace:") {
		return owner
	}
	return ""
}

func parsePreferenceItemsFromRaw(raw []byte) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	var out []string
	if trimmed[0] == '[' {
		var arr []string
		if err := json.Unmarshal(raw, &arr); err == nil {
			for _, item := range arr {
				if v := strings.TrimSpace(item); v != "" {
					out = append(out, v)
				}
			}
		}
		return out
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil && obj != nil {
		if rawItems, ok := obj["items"].([]any); ok {
			for _, it := range rawItems {
				if s, ok := it.(string); ok {
					if v := strings.TrimSpace(s); v != "" {
						out = append(out, v)
					}
				}
			}
		}
	}
	return out
}

func (s *Server) loadUserBotCommunicationPref(ctx context.Context, userID, agentID string) (internalCommunicationPrefDTO, bool) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(agentID) == "" {
		return internalCommunicationPrefDTO{}, true
	}
	var rules string
	var prefsRaw []byte
	err := s.db.Pool.QueryRow(ctx,
		`SELECT COALESCE(rules, ''), COALESCE(preferences_json, '{}'::jsonb)
		 FROM cp.plaza_user_bot_prefs
		 WHERE user_id = $1 AND agent_id = $2`,
		userID, agentID,
	).Scan(&rules, &prefsRaw)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return internalCommunicationPrefDTO{}, true
	}
	return internalCommunicationPrefDTO{
		Rules:       strings.TrimSpace(rules),
		Preferences: parsePreferenceItemsFromRaw(prefsRaw),
	}, parseMemoryEnabledFromPrefs(prefsRaw)
}

func (s *Server) internalGetSessionUserMemoryContext(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	if sessionID == "" {
		writeErr(c, http.StatusBadRequest, "session id required")
		return
	}
	sess, err := s.loadSession(c.Request.Context(), sessionID)
	if err != nil {
		writeErr(c, http.StatusNotFound, "session not found")
		return
	}
	agentID := strings.TrimSpace(c.Query("agentId"))
	if agentID == "" {
		agentID = sess.AgentID
	}
	userID := s.resolveSessionHumanUserID(c.Request.Context(), sess)
	if userID == "" {
		c.JSON(http.StatusOK, internalUserMemoryContextResponse{
			SessionID:     sessionID,
			AgentID:       agentID,
			GlobalEnabled: false,
			HotFacts:      []internalHotMemoryFactDTO{},
		})
		return
	}

	profile, err := s.loadUserMemoryProfile(c.Request.Context(), userID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !profile.GlobalEnabled {
		c.JSON(http.StatusOK, internalUserMemoryContextResponse{
			SessionID:       sessionID,
			ResolvedUserID:  userID,
			AgentID:         agentID,
			GlobalEnabled:   false,
			HotFacts:        []internalHotMemoryFactDTO{},
			ReferencesHint:  s.buildReferencesHint(c.Request.Context(), userID, agentID),
		})
		return
	}

	commPref, botMemEnabled := s.loadUserBotCommunicationPref(c.Request.Context(), userID, agentID)

	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, category, fact
		 FROM cp.user_memory_facts
		 WHERE user_id = $1 AND category IN ('profile', 'behavior')
		 ORDER BY CASE category WHEN 'profile' THEN 0 ELSE 1 END, updated_at DESC
		 LIMIT 100`,
		userID,
	)
	hotFacts := []internalHotMemoryFactDTO{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var f internalHotMemoryFactDTO
			if scanErr := rows.Scan(&f.ID, &f.Category, &f.Fact); scanErr == nil {
				f.Fact = strings.TrimSpace(f.Fact)
				if f.Fact != "" {
					hotFacts = append(hotFacts, f)
				}
			}
		}
	}

	hasCold := s.hasAnyColdMemory(c.Request.Context(), userID, agentID, botMemEnabled)

	c.JSON(http.StatusOK, internalUserMemoryContextResponse{
		SessionID:        sessionID,
		ResolvedUserID:   userID,
		AgentID:          agentID,
		GlobalEnabled:    true,
		BotMemoryEnabled: botMemEnabled,
		Profile: internalUserMemoryProfileDTO{
			RoleTitle:        strings.TrimSpace(profile.RoleTitle),
			ReplyStyle:       strings.TrimSpace(profile.ReplyStyle),
			ReplyStyleCustom: strings.TrimSpace(profile.ReplyStyleCustom),
			CustomRules:      strings.TrimSpace(profile.CustomRules),
		},
		HotFacts:          hotFacts,
		CommunicationPref: commPref,
		HasColdMemory:     hasCold,
		ReferencesHint:    s.buildReferencesHint(c.Request.Context(), userID, agentID),
	})
}

func (s *Server) hasAnyColdMemory(ctx context.Context, userID, agentID string, botMemEnabled bool) bool {
	var exists bool
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM cp.user_memory_facts WHERE user_id = $1 AND category = 'project')
		     OR EXISTS(SELECT 1 FROM cp.user_project_contexts WHERE user_id = $1 AND enabled = TRUE)`,
		userID,
	).Scan(&exists); err == nil && exists {
		return true
	}
	if botMemEnabled && strings.TrimSpace(agentID) != "" {
		if storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID)); err == nil && storeID != "" {
			if items, err := s.listStoreMemoryItems(ctx, storeID); err == nil && len(items) > 0 {
				return true
			}
		}
	}
	if strings.TrimSpace(agentID) != "" {
		if storeID, err := s.findMemoryStore(ctx, publicKnowledgeOwnerID, publicKnowledgeStoreName(agentID)); err == nil && storeID != "" {
			if items, err := s.listStoreMemoryItems(ctx, storeID); err == nil && len(items) > 0 {
				return true
			}
		}
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT EXISTS(
				SELECT 1 FROM cp.bot_knowledge_bindings b
				JOIN cp.shared_knowledge_bases k ON k.id = b.kb_id
				WHERE b.agent_id = $1 AND k.status <> 'disabled'
			)`,
			agentID,
		).Scan(&exists); err == nil && exists {
			return true
		}
	}
	return false
}

func (s *Server) internalSearchSessionUserMemory(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	if sessionID == "" {
		writeErr(c, http.StatusBadRequest, "session id required")
		return
	}
	sess, err := s.loadSession(c.Request.Context(), sessionID)
	if err != nil {
		writeErr(c, http.StatusNotFound, "session not found")
		return
	}
	agentID := strings.TrimSpace(c.Query("agentId"))
	if agentID == "" {
		agentID = sess.AgentID
	}
	query := strings.TrimSpace(c.Query("q"))
	limit := 8
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n > 0 {
			limit = n
		}
	}
	if limit > 20 {
		limit = 20
	}
	maxChars := 3000
	if raw := strings.TrimSpace(c.Query("maxChars")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n >= 200 {
			maxChars = n
		}
	}
	if maxChars > 6000 {
		maxChars = 6000
	}

	userID := s.resolveSessionHumanUserID(c.Request.Context(), sess)
	if userID == "" {
		c.JSON(http.StatusOK, internalUserMemorySearchResponse{
			SessionID:     sessionID,
			AgentID:       agentID,
			GlobalEnabled: false,
			Query:         query,
			Items:         []internalColdMemoryHitDTO{},
		})
		return
	}

	profile, err := s.loadUserMemoryProfile(c.Request.Context(), userID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !profile.GlobalEnabled {
		c.JSON(http.StatusOK, internalUserMemorySearchResponse{
			SessionID:      sessionID,
			ResolvedUserID: userID,
			AgentID:        agentID,
			GlobalEnabled:  false,
			Query:          query,
			Items:          []internalColdMemoryHitDTO{},
		})
		return
	}

	_, botMemEnabled := s.loadUserBotCommunicationPref(c.Request.Context(), userID, agentID)
	candidates := s.collectColdMemoryCandidates(c.Request.Context(), userID, agentID, botMemEnabled)
	hits, totalMatched, truncated := rankAndTrimColdMemoryHits(candidates, query, limit, maxChars)

	c.JSON(http.StatusOK, internalUserMemorySearchResponse{
		SessionID:      sessionID,
		ResolvedUserID: userID,
		AgentID:        agentID,
		GlobalEnabled:  true,
		Query:          query,
		TotalMatched:   totalMatched,
		Truncated:      truncated,
		Items:          hits,
	})
}

func (s *Server) collectColdMemoryCandidates(ctx context.Context, userID, agentID string, botMemEnabled bool) []internalColdMemoryHitDTO {
	var out []internalColdMemoryHitDTO

	// 1. Project facts
	if rows, err := s.db.Pool.Query(ctx,
		`SELECT id, fact FROM cp.user_memory_facts
		 WHERE user_id = $1 AND category = 'project'
		 ORDER BY updated_at DESC LIMIT 200`,
		userID,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, fact string
			if rows.Scan(&id, &fact) == nil && strings.TrimSpace(fact) != "" {
				out = append(out, internalColdMemoryHitDTO{
					Source:  "project_fact",
					ID:      id,
					Title:   "项目背景",
					Content: strings.TrimSpace(fact),
				})
			}
		}
	}

	// 2. Legacy project contexts
	if projects, err := s.loadUserProjects(ctx, userID); err == nil {
		for _, p := range projects {
			if !p.Enabled || strings.TrimSpace(p.Summary) == "" {
				continue
			}
			out = append(out, internalColdMemoryHitDTO{
				Source:  "project_context",
				ID:      p.ID,
				Title:   strings.TrimSpace(p.Name),
				Content: strings.TrimSpace(p.Summary),
			})
		}
	}

	// 3. User x Bot private memory
	if botMemEnabled && strings.TrimSpace(agentID) != "" {
		if storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID)); err == nil && storeID != "" {
			if items, err := s.listStoreMemoryItems(ctx, storeID); err == nil {
				for _, it := range items {
					if strings.TrimSpace(it.Content) == "" {
						continue
					}
					out = append(out, internalColdMemoryHitDTO{
						Source:  "bot_private",
						ID:      it.MemoryID,
						Title:   it.Path,
						Content: strings.TrimSpace(it.Content),
					})
				}
			}
		}
	}

	// 4. Bot public knowledge
	if strings.TrimSpace(agentID) != "" {
		if storeID, err := s.findMemoryStore(ctx, publicKnowledgeOwnerID, publicKnowledgeStoreName(agentID)); err == nil && storeID != "" {
			if items, err := s.listStoreMemoryItems(ctx, storeID); err == nil {
				for _, it := range items {
					if strings.TrimSpace(it.Content) == "" {
						continue
					}
					out = append(out, internalColdMemoryHitDTO{
						Source:  "bot_public",
						ID:      it.MemoryID,
						Title:   it.Path,
						Content: strings.TrimSpace(it.Content),
					})
				}
			}
		}
	}

	// 5. Shared knowledge bases bound to this bot
	if strings.TrimSpace(agentID) != "" {
		if rows, err := s.db.Pool.Query(ctx,
			`SELECT d.id, k.name, COALESCE(k.description, ''), d.original_name, d.storage_key
			 FROM cp.bot_knowledge_bindings b
			 JOIN cp.shared_knowledge_bases k ON k.id = b.kb_id
			 JOIN cp.shared_knowledge_documents d ON d.kb_id = k.id
			 WHERE b.agent_id = $1 AND k.status <> 'disabled'
			 ORDER BY d.created_at DESC LIMIT 100`,
			agentID,
		); err == nil {
			defer rows.Close()
			for rows.Next() {
				var docID, kbName, kbDesc, origName, storageKey string
				if rows.Scan(&docID, &kbName, &kbDesc, &origName, &storageKey) == nil {
					content := s.readSharedKBDocumentContent(ctx, storageKey)
					if content == "" {
						content = strings.TrimSpace(kbDesc)
					}
					if content == "" {
						content = origName
					}
					out = append(out, internalColdMemoryHitDTO{
						Source:  "shared_kb",
						ID:      docID,
						Title:   strings.TrimSpace(kbName) + " / " + strings.TrimSpace(origName),
						Content: content,
					})
				}
			}
		}
	}

	return out
}

// sharedKBRoots returns candidate directories for uploaded shared-knowledge documents in
// strict priority order (deduplicated):
//  1. <BOT_DATA_DIR>/shared-knowledge      (canonical write path used by adapter/shared-kb-store.mjs)
//  2. <WorkspaceRoot>/shared-knowledge
//  3. <BOT_DATA_DIR>/shared-kb             (legacy fallback)
//  4. <WorkspaceRoot>/shared-kb            (legacy fallback)
func (s *Server) sharedKBRoots() []string {
	var raw []string
	envDir := strings.TrimSpace(os.Getenv("BOT_DATA_DIR"))
	wsDir := ""
	if s != nil {
		wsDir = strings.TrimSpace(s.cfg.WorkspaceRoot)
	}
	if envDir != "" {
		raw = append(raw, filepath.Join(envDir, "shared-knowledge"))
	}
	if wsDir != "" {
		raw = append(raw, filepath.Join(wsDir, "shared-knowledge"))
	}
	if envDir != "" {
		raw = append(raw, filepath.Join(envDir, "shared-kb"))
	}
	if wsDir != "" {
		raw = append(raw, filepath.Join(wsDir, "shared-kb"))
	}
	seen := make(map[string]struct{}, len(raw))
	roots := make([]string, 0, len(raw))
	for _, r := range raw {
		clean := filepath.Clean(r)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		roots = append(roots, clean)
	}
	return roots
}

const maxSharedKBSearchContentRunes = 64000

func trimSharedKBSearchContent(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > maxSharedKBSearchContentRunes {
		return string(runes[:maxSharedKBSearchContentRunes])
	}
	return text
}

// readSharedKBDocumentContent loads shared-knowledge document body text in
// strict priority order:
//  1. PostgreSQL cp.plaza_kv (ns='shared_kb_doc_content', key=storageKey) — works
//     across containers even when control has no BOT_DATA_DIR / shared host mount.
//  2. Local disk fallback: sharedKBRoots() (shared-knowledge/ -> legacy shared-kb/).
func (s *Server) readSharedKBDocumentContent(ctx context.Context, storageKey string) string {
	key := strings.TrimSpace(storageKey)
	if key == "" || strings.Contains(key, "..") || strings.Contains(key, "/") || strings.Contains(key, "\\") {
		return ""
	}
	if s != nil {
		if s.sharedKBContentLookup != nil {
			if text, ok := s.sharedKBContentLookup(ctx, key); ok {
				if cleaned := trimSharedKBSearchContent(text); cleaned != "" {
					return cleaned
				}
			}
		} else if s.db != nil && s.db.Pool != nil {
			var content string
			err := s.db.Pool.QueryRow(ctx,
				`SELECT COALESCE(value_json->>'content', '') FROM cp.plaza_kv WHERE ns = $1 AND key = $2`,
				sharedKBDocContentKVNS, key,
			).Scan(&content)
			if err == nil {
				if cleaned := trimSharedKBSearchContent(content); cleaned != "" {
					return cleaned
				}
			}
		}
	}
	for _, root := range s.sharedKBRoots() {
		target := filepath.Join(root, key)
		data, err := os.ReadFile(target)
		if err == nil && len(data) > 0 {
			if cleaned := trimSharedKBSearchContent(string(data)); cleaned != "" {
				return cleaned
			}
		}
	}
	return ""
}

func tokenizeColdMemoryQuery(q string) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	parts := strings.FieldsFunc(q, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，.。;；:：、/\\|()（）[]【】?!？！", r)
	})
	seen := map[string]struct{}{}
	out := make([]string, 0, len(parts)+1)
	if len(parts) > 1 {
		seen[q] = struct{}{}
		out = append(out, q)
	}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len([]rune(p)) == 0 {
			continue
		}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	return out
}

func rankAndTrimColdMemoryHits(
	candidates []internalColdMemoryHitDTO,
	query string,
	limit int,
	maxChars int,
) ([]internalColdMemoryHitDTO, int, bool) {
	tokens := tokenizeColdMemoryQuery(query)
	type scored struct {
		hit internalColdMemoryHitDTO
		idx int
	}
	matched := make([]scored, 0, len(candidates))
	for i, c := range candidates {
		score := 1
		if len(tokens) > 0 {
			score = 0
			haystack := strings.ToLower(c.Title + "\n" + c.Content)
			for _, tk := range tokens {
				if strings.Contains(haystack, tk) {
					score += 2
					if strings.Contains(strings.ToLower(c.Title), tk) {
						score += 1
					}
				}
			}
			if score == 0 {
				continue
			}
		}
		c.Score = score
		matched = append(matched, scored{hit: c, idx: i})
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].hit.Score != matched[j].hit.Score {
			return matched[i].hit.Score > matched[j].hit.Score
		}
		return matched[i].idx < matched[j].idx
	})

	totalMatched := len(matched)
	out := make([]internalColdMemoryHitDTO, 0, min(limit, totalMatched))
	usedChars := 0
	truncated := false
	const perItemMaxRunes = 600

	for _, m := range matched {
		if len(out) >= limit {
			truncated = true
			break
		}
		contentRunes := []rune(m.hit.Content)
		if len(contentRunes) > perItemMaxRunes {
			m.hit.Content = string(contentRunes[:perItemMaxRunes]) + "..."
			truncated = true
		}
		itemChars := len([]rune(m.hit.Title)) + len([]rune(m.hit.Content)) + 32
		if usedChars+itemChars > maxChars {
			remaining := maxChars - usedChars - len([]rune(m.hit.Title)) - 40
			if len(out) == 0 && remaining > 40 {
				r := []rune(m.hit.Content)
				if len(r) > remaining {
					m.hit.Content = string(r[:remaining]) + "..."
				}
				out = append(out, m.hit)
			}
			truncated = true
			break
		}
		usedChars += itemChars
		out = append(out, m.hit)
	}
	return out, totalMatched, truncated
}
