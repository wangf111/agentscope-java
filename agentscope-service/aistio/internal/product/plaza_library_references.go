// Copyright 2024-2026 the original author or authors.
package product

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	libraryMetaKVNS   = "bot_library_meta"
	referencesKVNS    = "bot_references"
	maxReferenceBytes = 5 << 20 // 5 MiB
)

type libraryMetaDTO struct {
	Stars   []string `json:"stars"`
	Removed []string `json:"removed"`
}

type referenceLinkDTO struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

type referenceDocDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type referencesDTO struct {
	Documents []referenceDocDTO  `json:"documents"`
	Links     []referenceLinkDTO `json:"links"`
}

func (s *Server) registerLibraryReferencesRoutes(p *gin.RouterGroup) {
	p.GET("/bots/:agentId/library", s.plazaGetLibraryMeta)
	p.PUT("/bots/:agentId/library/star", s.plazaPutLibraryStar)
	p.PUT("/bots/:agentId/library/remove", s.plazaPutLibraryRemove)
	p.GET("/bots/:agentId/references", s.plazaListReferences)
	p.POST("/bots/:agentId/references/links", s.plazaAddReferenceLink)
	p.DELETE("/bots/:agentId/references/links/:linkId", s.plazaDeleteReferenceLink)
	p.POST("/bots/:agentId/references/files", s.plazaUploadReferenceFile)
	p.DELETE("/bots/:agentId/references/files", s.plazaDeleteReferenceFile)
}

func libraryMetaKey(userID, agentID string) string {
	return strings.TrimSpace(userID) + "|" + strings.TrimSpace(agentID)
}

func emptyLibraryMeta() libraryMetaDTO {
	return libraryMetaDTO{Stars: []string{}, Removed: []string{}}
}

func emptyReferences() referencesDTO {
	return referencesDTO{Documents: []referenceDocDTO{}, Links: []referenceLinkDTO{}}
}

func (s *Server) loadLibraryMeta(ctx context.Context, userID, agentID string) libraryMetaDTO {
	raw := s.plazaKVGet(ctx, libraryMetaKVNS, libraryMetaKey(userID, agentID))
	out := emptyLibraryMeta()
	if v, ok := raw["stars"].([]any); ok {
		for _, item := range v {
			if p := strings.TrimSpace(fmt.Sprint(item)); p != "" && p != "<nil>" {
				out.Stars = append(out.Stars, p)
			}
		}
	}
	if v, ok := raw["removed"].([]any); ok {
		for _, item := range v {
			if p := strings.TrimSpace(fmt.Sprint(item)); p != "" && p != "<nil>" {
				out.Removed = append(out.Removed, p)
			}
		}
	}
	return out
}

func (s *Server) saveLibraryMeta(ctx context.Context, userID, agentID string, meta libraryMetaDTO) error {
	if meta.Stars == nil {
		meta.Stars = []string{}
	}
	if meta.Removed == nil {
		meta.Removed = []string{}
	}
	return s.plazaKVPut(ctx, libraryMetaKVNS, libraryMetaKey(userID, agentID), meta)
}

func (s *Server) loadReferences(ctx context.Context, userID, agentID string) referencesDTO {
	raw := s.plazaKVGet(ctx, referencesKVNS, libraryMetaKey(userID, agentID))
	out := emptyReferences()
	if docs, ok := raw["documents"].([]any); ok {
		for _, item := range docs {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			doc := referenceDocDTO{
				ID:   strings.TrimSpace(fmt.Sprint(m["id"])),
				Name: strings.TrimSpace(fmt.Sprint(m["name"])),
				Path: strings.TrimSpace(fmt.Sprint(m["path"])),
			}
			if n, ok := m["size"].(float64); ok {
				doc.Size = int64(n)
			}
			if doc.ID == "" || doc.Path == "" || doc.ID == "<nil>" || doc.Path == "<nil>" {
				continue
			}
			out.Documents = append(out.Documents, doc)
		}
	}
	if links, ok := raw["links"].([]any); ok {
		for _, item := range links {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			link := referenceLinkDTO{
				ID:    strings.TrimSpace(fmt.Sprint(m["id"])),
				Title: strings.TrimSpace(fmt.Sprint(m["title"])),
				URL:   strings.TrimSpace(fmt.Sprint(m["url"])),
			}
			if link.ID == "" || link.URL == "" || link.ID == "<nil>" || link.URL == "<nil>" {
				continue
			}
			out.Links = append(out.Links, link)
		}
	}
	return out
}


func (s *Server) saveReferences(ctx context.Context, userID, agentID string, refs referencesDTO) error {
	if refs.Documents == nil {
		refs.Documents = []referenceDocDTO{}
	}
	if refs.Links == nil {
		refs.Links = []referenceLinkDTO{}
	}
	return s.plazaKVPut(ctx, referencesKVNS, libraryMetaKey(userID, agentID), refs)
}

func (s *Server) plazaGetLibraryMeta(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	c.JSON(http.StatusOK, s.loadLibraryMeta(c.Request.Context(), userID, agentID))
}

func (s *Server) plazaPutLibraryStar(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	var body struct {
		Path    string `json:"path"`
		Starred *bool  `json:"starred"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Path) == "" || body.Starred == nil {
		plazaFail(c, 400, "缺少 path 或 starred")
		return
	}
	rel := normalizeLibraryPath(body.Path)
	if rel == "" {
		plazaFail(c, 400, "非法路径")
		return
	}
	meta := s.loadLibraryMeta(c.Request.Context(), userID, agentID)
	meta.Stars = setStringFlag(meta.Stars, rel, *body.Starred)
	if err := s.saveLibraryMeta(c.Request.Context(), userID, agentID, meta); err != nil {
		plazaFail(c, 500, "保存失败")
		return
	}
	c.JSON(http.StatusOK, meta)
}

func (s *Server) plazaPutLibraryRemove(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	var body struct {
		Path    string `json:"path"`
		Removed *bool  `json:"removed"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Path) == "" {
		plazaFail(c, 400, "缺少 path")
		return
	}
	rel := normalizeLibraryPath(body.Path)
	if rel == "" {
		plazaFail(c, 400, "非法路径")
		return
	}
	removed := true
	if body.Removed != nil {
		removed = *body.Removed
	}
	meta := s.loadLibraryMeta(c.Request.Context(), userID, agentID)
	meta.Removed = setStringFlag(meta.Removed, rel, removed)
	if err := s.saveLibraryMeta(c.Request.Context(), userID, agentID, meta); err != nil {
		plazaFail(c, 500, "保存失败")
		return
	}
	c.JSON(http.StatusOK, meta)
}

func (s *Server) plazaListReferences(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	c.JSON(http.StatusOK, s.loadReferences(c.Request.Context(), userID, agentID))
}

func (s *Server) plazaAddReferenceLink(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	var body struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		plazaFail(c, 400, "请求无效")
		return
	}
	linkURL := strings.TrimSpace(body.URL)
	if !isSafeReferenceURL(linkURL) {
		plazaFail(c, 400, "请输入以 http:// 或 https:// 开头的链接")
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = linkURL
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	item := referenceLinkDTO{ID: "reflink_" + plazaNewID()[:12], Title: title, URL: linkURL}
	refs := s.loadReferences(c.Request.Context(), userID, agentID)
	refs.Links = append(refs.Links, item)
	if err := s.saveReferences(c.Request.Context(), userID, agentID, refs); err != nil {
		plazaFail(c, 500, "保存失败")
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Server) plazaDeleteReferenceLink(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	linkID := strings.TrimSpace(c.Param("linkId"))
	if userID == "" || agentID == "" || linkID == "" {
		plazaFail(c, 400, "参数不完整")
		return
	}
	refs := s.loadReferences(c.Request.Context(), userID, agentID)
	next := make([]referenceLinkDTO, 0, len(refs.Links))
	for _, item := range refs.Links {
		if item.ID != linkID {
			next = append(next, item)
		}
	}
	refs.Links = next
	if err := s.saveReferences(c.Request.Context(), userID, agentID, refs); err != nil {
		plazaFail(c, 500, "保存失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaUploadReferenceFile(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		plazaFail(c, 401, "未登录")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxReferenceBytes+1024)
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		plazaFail(c, 400, "请选择要上传的参考文档")
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxReferenceBytes {
		plazaFail(c, 400, "文件大小需在 1 字节到 5MB 之间")
		return
	}
	name := plazaSafeUploadName(header.Filename)
	ext := strings.ToLower(filepath.Ext(name))
	allowed := map[string]bool{".md": true, ".txt": true, ".json": true, ".csv": true, ".yaml": true, ".yml": true, ".pdf": true}
	if !allowed[ext] {
		plazaFail(c, 400, "仅支持 .md/.txt/.json/.csv/.yaml/.yml/.pdf")
		return
	}
	dir := s.userBotReferencesDir(agentID, userID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		plazaFail(c, 500, "无法创建参考资料目录")
		return
	}
	target, err := uniqueReferenceTarget(dir, name)
	if err != nil {
		plazaFail(c, 500, "无法保存参考文档")
		return
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		plazaFail(c, 500, "无法保存参考文档")
		return
	}
	written, copyErr := io.Copy(out, io.LimitReader(file, maxReferenceBytes+1))
	_ = out.Close()
	if copyErr != nil || written > maxReferenceBytes {
		_ = os.Remove(target)
		plazaFail(c, 400, "读取上传文件失败")
		return
	}
	relPath := path.Join("references", filepath.Base(target))
	item := referenceDocDTO{
		ID:   "refdoc_" + plazaNewID()[:12],
		Name: filepath.Base(target),
		Path: relPath,
		Size: written,
	}
	refs := s.loadReferences(c.Request.Context(), userID, agentID)
	refs.Documents = append(refs.Documents, item)
	if err := s.saveReferences(c.Request.Context(), userID, agentID, refs); err != nil {
		_ = os.Remove(target)
		plazaFail(c, 500, "保存失败")
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Server) plazaDeleteReferenceFile(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	rel := normalizeLibraryPath(c.Query("path"))
	if userID == "" || agentID == "" || rel == "" {
		plazaFail(c, 400, "缺少 path")
		return
	}
	if !strings.HasPrefix(rel, "references/") {
		plazaFail(c, 400, "只能删除参考资料目录中的文件")
		return
	}
	refs := s.loadReferences(c.Request.Context(), userID, agentID)
	next := make([]referenceDocDTO, 0, len(refs.Documents))
	var removedName string
	for i := range refs.Documents {
		if refs.Documents[i].Path == rel {
			removedName = filepath.Base(refs.Documents[i].Path)
			continue
		}
		next = append(next, refs.Documents[i])
	}
	refs.Documents = next
	if err := s.saveReferences(c.Request.Context(), userID, agentID, refs); err != nil {
		plazaFail(c, 500, "保存失败")
		return
	}
	if removedName != "" {
		_ = os.Remove(filepath.Join(s.userBotReferencesDir(agentID, userID), removedName))
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) userBotReferencesDir(agentID, userID string) string {
	root := strings.TrimSpace(s.cfg.WorkspaceRoot)
	if root == "" {
		root = "./data/workspaces"
	}
	return filepath.Join(root, "user-bot-memory", javaStableKey(agentID), javaStableKey(userID), "references")
}

// javaStableKey mirrors SharedWorkspacePaths.stableKey / UUID.nameUUIDFromBytes.
func javaStableKey(raw string) string {
	sum := md5.Sum([]byte(raw))
	sum[6] = (sum[6] & 0x0f) | 0x30
	sum[8] = (sum[8] & 0x3f) | 0x80
	u, err := uuid.FromBytes(sum[:])
	if err != nil {
		return fmt.Sprintf("%x", sum[:])
	}
	return u.String()
}

func uniqueReferenceTarget(dir, filename string) (string, error) {
	base := filepath.Base(filename)
	candidate := filepath.Join(dir, base)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate, nil
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 1000; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("too many collisions")
}

func normalizeLibraryPath(raw string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if cleaned == "" || strings.Contains(cleaned, "..") {
		return ""
	}
	cleaned = path.Clean("/" + cleaned)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." {
		return ""
	}
	return cleaned
}

func setStringFlag(items []string, value string, on bool) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(items)+1)
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		if !on && item == value {
			continue
		}
		out = append(out, item)
	}
	if on {
		if _, ok := seen[value]; !ok {
			out = append(out, value)
		} else if !containsString(out, value) {
			out = append(out, value)
		}
	}
	return out
}

func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func isSafeReferenceURL(raw string) bool {
	u := strings.TrimSpace(raw)
	low := strings.ToLower(u)
	if !(strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://")) {
		return false
	}
	if strings.ContainsAny(u, " \n\r\t") {
		return false
	}
	return true
}

func (s *Server) buildReferencesHint(ctx context.Context, userID, agentID string) string {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(agentID) == "" {
		return ""
	}
	refs := s.loadReferences(ctx, userID, agentID)
	if len(refs.Documents) == 0 && len(refs.Links) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 当前用户为本 Bot 挂载的参考资料\n")
	if len(refs.Documents) > 0 {
		b.WriteString("- 参考文档（请用文件工具读取）：\n")
		for _, doc := range refs.Documents {
			b.WriteString("  - ")
			b.WriteString(doc.Path)
			b.WriteByte('\n')
		}
	}
	if len(refs.Links) > 0 {
		b.WriteString("- 参考链接：\n")
		for _, link := range refs.Links {
			title := link.Title
			if title == "" {
				title = link.URL
			}
			b.WriteString("  - ")
			b.WriteString(title)
			b.WriteString(" → ")
			b.WriteString(link.URL)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}
