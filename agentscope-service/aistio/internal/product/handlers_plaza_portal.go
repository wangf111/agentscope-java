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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const plazaPortalMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.plaza_bot_submissions (
    submission_id        TEXT PRIMARY KEY,
    source_agent_id      TEXT NOT NULL DEFAULT '',
    submitter_id         TEXT NOT NULL,
    submitter_name       TEXT NOT NULL DEFAULT '',
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    category             TEXT NOT NULL DEFAULT '通用',
    version              TEXT NOT NULL DEFAULT '1.0.0',
    package_json         JSONB NOT NULL,
    status               TEXT NOT NULL DEFAULT 'pending',
    reviewer_id          TEXT NOT NULL DEFAULT '',
    review_reason        TEXT NOT NULL DEFAULT '',
    published_listing_id TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_submissions_status_updated ON cp.plaza_bot_submissions (status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_submissions_submitter_updated ON cp.plaza_bot_submissions (submitter_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS cp.plaza_bot_listings (
    listing_id      TEXT PRIMARY KEY,
    public_agent_id TEXT NOT NULL DEFAULT '',
    publisher_id    TEXT NOT NULL,
    publisher_name  TEXT NOT NULL DEFAULT '',
    reviewer_id     TEXT NOT NULL DEFAULT '',
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT '通用',
    version         TEXT NOT NULL DEFAULT '1.0.0',
    package_json    JSONB NOT NULL,
    download_count  INTEGER NOT NULL DEFAULT 0,
    install_count   INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'published',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_listings_status_updated ON cp.plaza_bot_listings (status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_listings_category_status ON cp.plaza_bot_listings (category, status);
`

func (s *Server) registerPlazaPortal(p *gin.RouterGroup) {
	p.GET("/bot-submissions", s.plazaPortalListSubmissions)
	p.POST("/bot-submissions", s.plazaPortalCreateSubmission)
	p.POST("/bot-submissions/:id/review", s.plazaPortalReviewSubmission)

	p.GET("/bot-listings", s.plazaPortalListListings)
	p.POST("/bot-listings", s.plazaPortalCreateListing)
	p.GET("/bot-listings/:id", s.plazaPortalGetListing)
	p.POST("/bot-listings/:id/counter", s.plazaPortalIncrementListingCounter)
	p.PATCH("/bot-listings/:id", s.plazaPortalPatchListing)
}

type plazaBotSubmission struct {
	SubmissionID       string          `json:"submission_id"`
	SourceAgentID      string          `json:"source_agent_id"`
	SubmitterID        string          `json:"submitter_id"`
	SubmitterName      string          `json:"submitter_name"`
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	Category           string          `json:"category"`
	Version            string          `json:"version"`
	PackageJSON        json.RawMessage `json:"package_json"`
	Status             string          `json:"status"`
	ReviewerID         string          `json:"reviewer_id"`
	ReviewReason       string          `json:"review_reason"`
	PublishedListingID string          `json:"published_listing_id"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

type plazaBotListing struct {
	ListingID     string          `json:"listing_id"`
	PublicAgentID string          `json:"public_agent_id"`
	PublisherID   string          `json:"publisher_id"`
	PublisherName string          `json:"publisher_name"`
	ReviewerID    string          `json:"reviewer_id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Category      string          `json:"category"`
	Version       string          `json:"version"`
	PackageJSON   json.RawMessage `json:"package_json"`
	DownloadCount int             `json:"download_count"`
	InstallCount  int             `json:"install_count"`
	Status        string          `json:"status"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

var portalSafeMetaKeys = map[string]bool{
	"stripped_secret_keys":       true,
	"required_credential_fields": true,
	"excluded_private_data":      true,
	"stripped_secrets_count":     true,
}

var portalSecretKeySubstrings = []string{
	"secret",
	"password",
	"passwd",
	"token",
	"api_key",
	"apikey",
	"access_key",
	"accesskey",
	"private_key",
	"authorization",
	"cookie",
	"credential",
	"bearer",
}

var portalPrivateDataKeys = map[string]bool{
	"memory":          true,
	"chat_history":    true,
	"messages":        true,
	"sessions":        true,
	"conversations":   true,
	"workspace_files": true,
}

func validatePortalPackageJSON(raw json.RawMessage) error {
	if len(raw) == 0 {
		return errors.New("package_json is required")
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("package_json must be a JSON object: %w", err)
	}
	schemaVer, _ := obj["schema_version"].(string)
	if strings.TrimSpace(schemaVer) != "agentscope-bot/v1" {
		return errors.New("package_json.schema_version must be agentscope-bot/v1")
	}
	meta, ok := obj["metadata"].(map[string]any)
	if !ok {
		return errors.New("package_json.metadata is required")
	}
	metaName, _ := meta["name"].(string)
	if strings.TrimSpace(metaName) == "" {
		return errors.New("package_json.metadata.name is required")
	}
	if err := scanPortalValueForSecrets(obj, ""); err != nil {
		return err
	}
	return scanPortalStringSecrets(obj, "")
}

func validatePortalPackageMap(pkg map[string]any) error {
	raw, err := json.Marshal(pkg)
	if err != nil {
		return err
	}
	return validatePortalPackageJSON(raw)
}

// scanPortalStringSecrets 复用模板密钥扫描的字符串值检测（containsSecretValue，
// 与 ValidateTemplateNoSecrets 相同），拒绝 system_prompt、communication_rules 等任意字符串值里的明文密钥。
func scanPortalStringSecrets(v any, path string) error {
	switch node := v.(type) {
	case string:
		if containsSecretValue(node) {
			return fmt.Errorf("package_json 字段 %s 包含疑似密钥或个人凭证，模板禁止保存敏感凭证", path)
		}
	case map[string]any:
		for k, val := range node {
			child := k
			if path != "" {
				child = path + "." + k
			}
			if err := scanPortalStringSecrets(val, child); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range node {
			if err := scanPortalStringSecrets(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func scanPortalValueForSecrets(v any, path string) error {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			lk := strings.ToLower(strings.TrimSpace(k))
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if portalSafeMetaKeys[lk] {
				continue
			}
			if portalPrivateDataKeys[lk] && hasNonEmptyValue(val) {
				return fmt.Errorf("package_json contains forbidden private data field: %s", childPath)
			}
			if lk == "headers" || lk == "env" {
				if hasNonEmptyValue(val) {
					return fmt.Errorf("package_json contains unstripped sensitive container field: %s", childPath)
				}
			}
			for _, sub := range portalSecretKeySubstrings {
				if strings.Contains(lk, sub) && hasNonEmptyValue(val) {
					return fmt.Errorf("package_json contains suspected plaintext secret field: %s", childPath)
				}
			}
			if err := scanPortalValueForSecrets(val, childPath); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range node {
			childPath := fmt.Sprintf("%s[%d]", path, i)
			if err := scanPortalValueForSecrets(item, childPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasNonEmptyValue(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func scanSubmissionRow(row pgx.Row) (plazaBotSubmission, error) {
	var item plazaBotSubmission
	err := row.Scan(
		&item.SubmissionID,
		&item.SourceAgentID,
		&item.SubmitterID,
		&item.SubmitterName,
		&item.Name,
		&item.Description,
		&item.Category,
		&item.Version,
		&item.PackageJSON,
		&item.Status,
		&item.ReviewerID,
		&item.ReviewReason,
		&item.PublishedListingID,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	return item, err
}

func scanListingRow(row pgx.Row) (plazaBotListing, error) {
	var item plazaBotListing
	err := row.Scan(
		&item.ListingID,
		&item.PublicAgentID,
		&item.PublisherID,
		&item.PublisherName,
		&item.ReviewerID,
		&item.Name,
		&item.Description,
		&item.Category,
		&item.Version,
		&item.PackageJSON,
		&item.DownloadCount,
		&item.InstallCount,
		&item.Status,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	return item, err
}

func (s *Server) plazaPortalListSubmissions(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	submitterID := strings.TrimSpace(c.Query("submitterId"))
	restrictToOwn := c.FullPath() == "/api/plaza/bot-submissions" && !s.plazaPortalUnrestrictedListingRead(c)

	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT submission_id, source_agent_id, submitter_id, submitter_name,
		       name, description, category, version, package_json,
		       status, reviewer_id, review_reason, published_listing_id,
		       created_at, updated_at
		FROM cp.plaza_bot_submissions
		WHERE ($1 = '' OR status = $1)
		  AND ($2 = '' OR submitter_id = $2)
		  AND (NOT $3 OR ($4::text <> '' AND submitter_id = $4::text))
		ORDER BY updated_at DESC, submission_id DESC
		LIMIT 200`, status, submitterID, restrictToOwn, currentUserID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	items := make([]plazaBotSubmission, 0)
	for rows.Next() {
		item, err := scanSubmissionRow(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaPortalCreateSubmission(c *gin.Context) {
	var body struct {
		SubmissionID  string          `json:"submission_id"`
		SourceAgentID string          `json:"source_agent_id"`
		SubmitterID   string          `json:"submitter_id"`
		SubmitterName string          `json:"submitter_name"`
		Name          string          `json:"name"`
		Description   string          `json:"description"`
		Category      string          `json:"category"`
		Version       string          `json:"version"`
		PackageJSON   json.RawMessage `json:"package_json"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	body.SubmitterID = strings.TrimSpace(body.SubmitterID)
	body.Name = strings.TrimSpace(body.Name)
	if body.SubmitterID == "" || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "submitter_id and name are required"})
		return
	}
	if err := validatePortalPackageJSON(body.PackageJSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	subID := strings.TrimSpace(body.SubmissionID)
	if subID == "" {
		subID = "bsub-" + plazaNewID()[:12]
	}
	category := strings.TrimSpace(body.Category)
	if category == "" {
		category = "通用"
	}
	version := strings.TrimSpace(body.Version)
	if version == "" {
		version = "1.0.0"
	}

	row := s.db.Pool.QueryRow(c.Request.Context(), `
		INSERT INTO cp.plaza_bot_submissions (
			submission_id, source_agent_id, submitter_id, submitter_name,
			name, description, category, version, package_json, status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, 'pending')
		RETURNING submission_id, source_agent_id, submitter_id, submitter_name,
		          name, description, category, version, package_json,
		          status, reviewer_id, review_reason, published_listing_id,
		          created_at, updated_at`,
		subID,
		strings.TrimSpace(body.SourceAgentID),
		body.SubmitterID,
		strings.TrimSpace(body.SubmitterName),
		body.Name,
		strings.TrimSpace(body.Description),
		category,
		version,
		string(body.PackageJSON),
	)
	item, err := scanSubmissionRow(row)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Server) plazaPortalReviewSubmission(c *gin.Context) {
	subID := strings.TrimSpace(c.Param("id"))
	var body struct {
		Decision      string `json:"decision"`
		Reason        string `json:"reason"`
		ReviewerID    string `json:"reviewer_id"`
		PublicAgentID string `json:"public_agent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	reason := strings.TrimSpace(body.Reason)
	reviewerID := strings.TrimSpace(body.ReviewerID)
	publicAgentID := strings.TrimSpace(body.PublicAgentID)

	if decision != "approve" && decision != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "decision must be approve or reject"})
		return
	}
	if decision == "reject" && reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reason is required when rejecting"})
		return
	}

	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	sub, err := scanSubmissionRow(tx.QueryRow(ctx, `
		SELECT submission_id, source_agent_id, submitter_id, submitter_name,
		       name, description, category, version, package_json,
		       status, reviewer_id, review_reason, published_listing_id,
		       created_at, updated_at
		FROM cp.plaza_bot_submissions
		WHERE submission_id = $1
		FOR UPDATE`, subID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "submission not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if sub.Status != "pending" {
		c.JSON(http.StatusConflict, gin.H{"error": "submission already reviewed", "status": sub.Status})
		return
	}

	var listing *plazaBotListing
	publishedListingID := ""
	nextStatus := "rejected"
	if decision == "approve" {
		if err := validatePortalPackageJSON(sub.PackageJSON); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		nextStatus = "approved"
		publishedListingID = "blst-" + plazaNewID()[:12]
		created, err := scanListingRow(tx.QueryRow(ctx, `
			INSERT INTO cp.plaza_bot_listings (
				listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
				name, description, category, version, package_json, status
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, 'published')
			RETURNING listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
			          name, description, category, version, package_json,
			          download_count, install_count, status, created_at, updated_at`,
			publishedListingID,
			publicAgentID,
			sub.SubmitterID,
			sub.SubmitterName,
			reviewerID,
			sub.Name,
			sub.Description,
			sub.Category,
			sub.Version,
			string(sub.PackageJSON),
		))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		listing = &created
	}

	updatedSub, err := scanSubmissionRow(tx.QueryRow(ctx, `
		UPDATE cp.plaza_bot_submissions
		SET status = $2,
		    reviewer_id = $3,
		    review_reason = $4,
		    published_listing_id = $5,
		    updated_at = NOW()
		WHERE submission_id = $1
		RETURNING submission_id, source_agent_id, submitter_id, submitter_name,
		          name, description, category, version, package_json,
		          status, reviewer_id, review_reason, published_listing_id,
		          created_at, updated_at`,
		subID, nextStatus, reviewerID, reason, publishedListingID,
	))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{"submission": updatedSub}
	if listing != nil {
		resp["listing"] = listing
	}
	c.JSON(http.StatusOK, resp)
}

// 内部服务通过内部令牌访问的存储接口保留原有行为；用户态路由不享有此权限。
func (s *Server) plazaPortalUnrestrictedListingRead(c *gin.Context) bool {
	internal := strings.HasPrefix(c.FullPath(), "/api/internal/plaza/") &&
		s.cfg.InternalToken != "" &&
		c.GetHeader("X-Builder-Internal-Token") == s.cfg.InternalToken
	return s.plazaPortalAdmin(c) || internal
}

func (s *Server) plazaPortalCanReadListing(c *gin.Context, status, publisher string) bool {
	if status == "published" || s.plazaPortalUnrestrictedListingRead(c) {
		return true
	}
	uid := strings.TrimSpace(currentUserID(c))
	return uid != "" && strings.TrimSpace(publisher) == uid
}

func (s *Server) plazaPortalListListings(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	category := strings.TrimSpace(c.Query("category"))
	includeArchived := strings.EqualFold(strings.TrimSpace(c.Query("includeArchived")), "true")

	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
		       name, description, category, version, package_json,
		       download_count, install_count, status, created_at, updated_at
		FROM cp.plaza_bot_listings
		WHERE (status = 'published'
		       OR ($1 AND ($4 OR (status = 'archived' AND $5::text <> '' AND btrim(publisher_id) = $5::text))))
		  AND ($2 = '' OR category = $2)
		  AND ($3 = '' OR name ILIKE '%' || $3 || '%' OR description ILIKE '%' || $3 || '%')
		ORDER BY updated_at DESC, listing_id DESC
		LIMIT 200`, includeArchived, category, q, s.plazaPortalUnrestrictedListingRead(c), strings.TrimSpace(currentUserID(c)))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	items := make([]plazaBotListing, 0)
	for rows.Next() {
		item, err := scanListingRow(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaPortalCreateListing(c *gin.Context) {
	var body struct {
		ListingID     string          `json:"listing_id"`
		PublicAgentID string          `json:"public_agent_id"`
		PublisherID   string          `json:"publisher_id"`
		PublisherName string          `json:"publisher_name"`
		ReviewerID    string          `json:"reviewer_id"`
		Name          string          `json:"name"`
		Description   string          `json:"description"`
		Category      string          `json:"category"`
		Version       string          `json:"version"`
		PackageJSON   json.RawMessage `json:"package_json"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	body.PublisherID = strings.TrimSpace(body.PublisherID)
	body.Name = strings.TrimSpace(body.Name)
	if body.PublisherID == "" || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "publisher_id and name are required"})
		return
	}
	if err := validatePortalPackageJSON(body.PackageJSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	listingID := strings.TrimSpace(body.ListingID)
	if listingID == "" {
		listingID = "blst-" + plazaNewID()[:12]
	}
	category := strings.TrimSpace(body.Category)
	if category == "" {
		category = "通用"
	}
	version := strings.TrimSpace(body.Version)
	if version == "" {
		version = "1.0.0"
	}

	item, err := scanListingRow(s.db.Pool.QueryRow(c.Request.Context(), `
		INSERT INTO cp.plaza_bot_listings (
			listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
			name, description, category, version, package_json, status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, 'published')
		RETURNING listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
		          name, description, category, version, package_json,
		          download_count, install_count, status, created_at, updated_at`,
		listingID,
		strings.TrimSpace(body.PublicAgentID),
		body.PublisherID,
		strings.TrimSpace(body.PublisherName),
		strings.TrimSpace(body.ReviewerID),
		body.Name,
		strings.TrimSpace(body.Description),
		category,
		version,
		string(body.PackageJSON),
	))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Server) plazaPortalGetListing(c *gin.Context) {
	listingID := strings.TrimSpace(c.Param("id"))
	item, err := scanListingRow(s.db.Pool.QueryRow(c.Request.Context(), `
		SELECT listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
		       name, description, category, version, package_json,
		       download_count, install_count, status, created_at, updated_at
		FROM cp.plaza_bot_listings
		WHERE listing_id = $1`, listingID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "listing not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.plazaPortalCanReadListing(c, item.Status, item.PublisherID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "listing not found"})
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Server) plazaPortalIncrementListingCounter(c *gin.Context) {
	listingID := strings.TrimSpace(c.Param("id"))
	var body struct {
		Kind string `json:"kind"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	var query string
	switch kind {
	case "download":
		query = `
			UPDATE cp.plaza_bot_listings
			SET download_count = download_count + 1, updated_at = NOW()
			WHERE listing_id = $1 AND (status = 'published' OR $2 OR ($3::text <> '' AND btrim(publisher_id) = $3::text))
			RETURNING listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
			          name, description, category, version, package_json,
			          download_count, install_count, status, created_at, updated_at`
	case "install":
		query = `
			UPDATE cp.plaza_bot_listings
			SET install_count = install_count + 1, updated_at = NOW()
			WHERE listing_id = $1 AND (status = 'published' OR $2 OR ($3::text <> '' AND btrim(publisher_id) = $3::text))
			RETURNING listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
			          name, description, category, version, package_json,
			          download_count, install_count, status, created_at, updated_at`
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind must be download or install"})
		return
	}
	item, err := scanListingRow(s.db.Pool.QueryRow(c.Request.Context(), query, listingID, s.plazaPortalUnrestrictedListingRead(c), strings.TrimSpace(currentUserID(c))))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "listing not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Server) plazaPortalPatchListing(c *gin.Context) {
	listingID := strings.TrimSpace(c.Param("id"))
	var body struct {
		Status        *string          `json:"status"`
		Name          *string          `json:"name"`
		Description   *string          `json:"description"`
		Category      *string          `json:"category"`
		Version       *string          `json:"version"`
		PublicAgentID *string          `json:"public_agent_id"`
		PackageJSON   *json.RawMessage `json:"package_json"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Status != nil {
		st := strings.TrimSpace(*body.Status)
		if st != "published" && st != "archived" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "status must be published or archived"})
			return
		}
	}
	if body.PackageJSON != nil {
		if err := validatePortalPackageJSON(*body.PackageJSON); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	var pkgStr *string
	if body.PackageJSON != nil {
		sVal := string(*body.PackageJSON)
		pkgStr = &sVal
	}

	item, err := scanListingRow(s.db.Pool.QueryRow(c.Request.Context(), `
		UPDATE cp.plaza_bot_listings
		SET status = COALESCE($2, status),
		    name = COALESCE($3, name),
		    description = COALESCE($4, description),
		    category = COALESCE($5, category),
		    version = COALESCE($6, version),
		    public_agent_id = COALESCE($7, public_agent_id),
		    package_json = COALESCE($8::jsonb, package_json),
		    updated_at = NOW()
		WHERE listing_id = $1
		  AND ($9 OR status = 'published' OR ($10::text <> '' AND btrim(publisher_id) = $10::text))
		RETURNING listing_id, public_agent_id, publisher_id, publisher_name, reviewer_id,
		          name, description, category, version, package_json,
		          download_count, install_count, status, created_at, updated_at`,
		listingID, body.Status, body.Name, body.Description, body.Category, body.Version, body.PublicAgentID, pkgStr,
		c.FullPath() != "/api/plaza/bot-listings/:id" || s.plazaPortalUnrestrictedListingRead(c),
		strings.TrimSpace(currentUserID(c)),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "listing not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, item)
}
