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
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const connectorSubmissionsMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.connector_submissions (
    submission_id     TEXT PRIMARY KEY,
    template_id       TEXT NOT NULL,
    action            TEXT NOT NULL,
    manifest_json     TEXT NOT NULL,
    status            TEXT NOT NULL,
    submitted_by      TEXT NOT NULL,
    submitted_by_name TEXT NOT NULL DEFAULT '',
    reviewer_id       TEXT NOT NULL DEFAULT '',
    review_note       TEXT NOT NULL DEFAULT '',
    created_at        BIGINT NOT NULL,
    updated_at        BIGINT NOT NULL,
    reviewed_at       BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_connector_submissions_status_updated
    ON cp.connector_submissions (status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_connector_submissions_submitter
    ON cp.connector_submissions (submitted_by, updated_at DESC);
`

var (
	hardcodedSecretTokenRe = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{8,}|ghp_[a-z0-9]{10,}|gho_[a-z0-9]{10,}|github_pat_[a-z0-9_]{10,}|xox[baprs]-[a-z0-9-]{10,}|akia[0-9a-z]{12,}|aiza[0-9a-z_-]{16,})`)
	bearerSchemeRe         = regexp.MustCompile(`(?i)^s*(bearer|basic|token)s+(.+)$`)
)

type connectorSubmissionRow struct {
	SubmissionID    string
	TemplateID      string
	Action          string
	Manifest        connectorTemplateReq
	Status          string
	SubmittedBy     string
	SubmittedByName string
	ReviewerID      string
	ReviewNote      string
	CreatedAt       int64
	UpdatedAt       int64
	ReviewedAt      int64
}

func (r connectorSubmissionRow) toJSON() gin.H {
	headers := maskConnectorHeadersTemplate(r.Manifest.HeadersTemplate)
	query := maskConnectorHeadersTemplate(r.Manifest.QueryParamsTemplate)
	schema := r.Manifest.ParamsSchema
	if schema == nil {
		schema = []ConnectorParamSchema{}
	}
	return gin.H{
		"submissionId":    r.SubmissionID,
		"templateId":      r.TemplateID,
		"action":          r.Action,
		"status":          r.Status,
		"submittedBy":     r.SubmittedBy,
		"submittedByName": r.SubmittedByName,
		"reviewerId":      r.ReviewerID,
		"reviewNote":      r.ReviewNote,
		"createdAt":       r.CreatedAt,
		"updatedAt":       r.UpdatedAt,
		"reviewedAt":      r.ReviewedAt,
		"manifest": gin.H{
			"templateId":          r.Manifest.TemplateID,
			"name":                r.Manifest.Name,
			"description":         r.Manifest.Description,
			"icon":                r.Manifest.Icon,
			"category":            r.Manifest.Category,
			"transport":           r.Manifest.Transport,
			"urlTemplate":         r.Manifest.URLTemplate,
			"headersTemplate":     headers,
			"queryParamsTemplate": query,
			"paramsSchema":        schema,
		},
	}
}

type connectorSubmissionCreateReq struct {
	Status              string                 `json:"status"`
	Manifest            *connectorTemplateReq  `json:"manifest"`
	ManifestJSON        string                 `json:"manifestJson"`
	TemplateID          string                 `json:"templateId"`
	Name                string                 `json:"name"`
	Description         string                 `json:"description"`
	Icon                string                 `json:"icon"`
	Category            string                 `json:"category"`
	Transport           string                 `json:"transport"`
	URLTemplate         string                 `json:"urlTemplate"`
	HeadersTemplate     map[string]string      `json:"headersTemplate"`
	QueryParamsTemplate map[string]string      `json:"queryParamsTemplate"`
	ParamsSchema        []ConnectorParamSchema `json:"paramsSchema"`
}

type connectorSubmissionReviewReq struct {
	ReviewNote string `json:"reviewNote"`
}

func (s *Server) registerConnectorSubmissions(r gin.IRouter) {
	r.POST("/api/connectors/submissions", s.createConnectorSubmission)
	r.GET("/api/connectors/submissions/mine", s.listMyConnectorSubmissions)
	r.PUT("/api/connectors/submissions/:id", s.updateConnectorSubmission)
	r.GET("/api/connectors/submissions", s.listConnectorSubmissions)
	r.POST("/api/connectors/submissions/:id/approve", s.approveConnectorSubmission)
	r.POST("/api/connectors/submissions/:id/reject", s.rejectConnectorSubmission)
}

func extractSubmissionManifest(req connectorSubmissionCreateReq) (connectorTemplateReq, error) {
	var m connectorTemplateReq
	switch {
	case strings.TrimSpace(req.ManifestJSON) != "":
		if err := json.Unmarshal([]byte(req.ManifestJSON), &m); err != nil {
			return m, fmt.Errorf("invalid manifestJson: %w", err)
		}
	case req.Manifest != nil:
		m = *req.Manifest
	default:
		m = connectorTemplateReq{
			TemplateID:          req.TemplateID,
			Name:                req.Name,
			Description:         req.Description,
			Icon:                req.Icon,
			Category:            req.Category,
			Transport:           req.Transport,
			URLTemplate:         req.URLTemplate,
			HeadersTemplate:     req.HeadersTemplate,
			QueryParamsTemplate: req.QueryParamsTemplate,
			ParamsSchema:        req.ParamsSchema,
		}
	}
	if err := validateConnectorTemplateReq(&m, true); err != nil {
		return m, err
	}
	if err := validateNoHardcodedSecrets(m); err != nil {
		return m, err
	}
	return m, nil
}

func isSensitiveFieldName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, kw := range []string{"authorization", "api-key", "apikey", "api_key", "token", "secret", "password", "passwd", "credential"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func checkValueForHardcodedSecret(fieldName, raw string, sensitiveField bool) error {
	val := strings.TrimSpace(raw)
	if val == "" {
		return nil
	}
	stripped := connectorPlaceholderRe.ReplaceAllString(val, "")
	if hardcodedSecretTokenRe.MatchString(stripped) {
		return fmt.Errorf("field %q contains a suspected hardcoded secret; please use a {{paramKey}} placeholder and mark the param as secret", fieldName)
	}
	if m := bearerSchemeRe.FindStringSubmatch(val); len(m) == 3 {
		rest := strings.TrimSpace(m[2])
		if rest != "" && !connectorPlaceholderRe.MatchString(rest) {
			return fmt.Errorf("field %q must not hardcode auth credentials; use a {{paramKey}} placeholder instead", fieldName)
		}
	}
	if sensitiveField && !connectorPlaceholderRe.MatchString(val) && len(strings.TrimSpace(stripped)) >= 8 {
		return fmt.Errorf("sensitive field %q must use a {{paramKey}} placeholder instead of a literal secret", fieldName)
	}
	return nil
}

func validateNoHardcodedSecrets(m connectorTemplateReq) error {
	if err := checkValueForHardcodedSecret("urlTemplate", m.URLTemplate, false); err != nil {
		return err
	}
	for k, v := range m.HeadersTemplate {
		if err := checkValueForHardcodedSecret("headersTemplate."+k, v, isSensitiveFieldName(k)); err != nil {
			return err
		}
	}
	for k, v := range m.QueryParamsTemplate {
		if err := checkValueForHardcodedSecret("queryParamsTemplate."+k, v, isSensitiveFieldName(k)); err != nil {
			return err
		}
	}
	return nil
}

func normalizeSubmissionStatus(raw string) (string, error) {
	st := strings.ToLower(strings.TrimSpace(raw))
	if st == "" {
		return "pending", nil
	}
	if st != "draft" && st != "pending" {
		return "", fmt.Errorf("status must be draft or pending")
	}
	return st, nil
}

func (s *Server) resolveSubmissionAction(ctx context.Context, c *gin.Context, templateID string) (string, int, string) {
	existing, err := s.loadConnectorTemplate(ctx, templateID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return "create", 0, ""
		}
		return "", http.StatusInternalServerError, err.Error()
	}
	isAdmin := hasRole(currentRoles(c), "admin")
	if existing.Builtin && !isAdmin {
		return "", http.StatusForbidden, "官方预置连接器模板仅管理员可编辑或下架"
	}
	if !isAdmin && strings.TrimSpace(existing.CreatedBy) != strings.TrimSpace(currentUserID(c)) {
		return "", http.StatusForbidden, "仅原提交者或管理员可对已上架连接器发起更新审批"
	}
	return "update", 0, ""
}

func scanConnectorSubmission(scanner interface{ Scan(...any) error }) (connectorSubmissionRow, error) {
	var r connectorSubmissionRow
	var manifestJSON string
	err := scanner.Scan(
		&r.SubmissionID, &r.TemplateID, &r.Action, &manifestJSON, &r.Status,
		&r.SubmittedBy, &r.SubmittedByName, &r.ReviewerID, &r.ReviewNote,
		&r.CreatedAt, &r.UpdatedAt, &r.ReviewedAt,
	)
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(manifestJSON), &r.Manifest)
	if r.Manifest.HeadersTemplate == nil {
		r.Manifest.HeadersTemplate = map[string]string{}
	}
	if r.Manifest.QueryParamsTemplate == nil {
		r.Manifest.QueryParamsTemplate = map[string]string{}
	}
	if r.Manifest.ParamsSchema == nil {
		r.Manifest.ParamsSchema = []ConnectorParamSchema{}
	}
	return r, nil
}

func (s *Server) loadConnectorSubmission(ctx context.Context, submissionID string) (connectorSubmissionRow, error) {
	row := s.db.Pool.QueryRow(ctx,
		`SELECT submission_id, template_id, action, manifest_json, status,
		        submitted_by, submitted_by_name, reviewer_id, review_note,
		        created_at, updated_at, reviewed_at
		 FROM cp.connector_submissions WHERE submission_id=$1`,
		submissionID,
	)
	return scanConnectorSubmission(row)
}

func (s *Server) createConnectorSubmission(c *gin.Context) {
	var req connectorSubmissionCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	manifest, err := extractSubmissionManifest(req)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	status, err := normalizeSubmissionStatus(req.Status)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	action, errStatus, errMsg := s.resolveSubmissionAction(c.Request.Context(), c, manifest.TemplateID)
	if errStatus != 0 {
		writeErr(c, errStatus, errMsg)
		return
	}

	manifestBytes, _ := json.Marshal(manifest)
	subID := shortID("csub_")
	now := nowMillis()
	submitterID := currentUserID(c)
	submitterName := currentUsername(c)
	if submitterName == "" {
		submitterName = submitterID
	}

	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.connector_submissions (
			submission_id, template_id, action, manifest_json, status,
			submitted_by, submitted_by_name, reviewer_id, review_note,
			created_at, updated_at, reviewed_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'','',$8,$8,0)`,
		subID, manifest.TemplateID, action, string(manifestBytes), status,
		submitterID, submitterName, now,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	created, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, created.toJSON())
}

func (s *Server) listMyConnectorSubmissions(c *gin.Context) {
	userID := currentUserID(c)
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT submission_id, template_id, action, manifest_json, status,
		        submitted_by, submitted_by_name, reviewer_id, review_note,
		        created_at, updated_at, reviewed_at
		 FROM cp.connector_submissions
		 WHERE submitted_by=$1
		 ORDER BY updated_at DESC, submission_id DESC`,
		userID,
	)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		sub, err := scanConnectorSubmission(rows)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, sub.toJSON())
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) updateConnectorSubmission(c *gin.Context) {
	subID := strings.TrimSpace(c.Param("id"))
	existing, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector submission not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	isAdmin := hasRole(currentRoles(c), "admin")
	if !isAdmin && existing.SubmittedBy != currentUserID(c) {
		writeErr(c, http.StatusForbidden, "仅提交本人或管理员可编辑该草稿/驳回记录")
		return
	}
	if existing.Status != "draft" && existing.Status != "rejected" {
		writeErr(c, http.StatusBadRequest, "仅 draft 或 rejected 状态的提交允许编辑")
		return
	}
	var req connectorSubmissionCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	manifest, err := extractSubmissionManifest(req)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	status, err := normalizeSubmissionStatus(req.Status)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	action, errStatus, errMsg := s.resolveSubmissionAction(c.Request.Context(), c, manifest.TemplateID)
	if errStatus != 0 {
		writeErr(c, errStatus, errMsg)
		return
	}
	manifestBytes, _ := json.Marshal(manifest)
	now := nowMillis()
	reviewNote := existing.ReviewNote
	reviewerID := existing.ReviewerID
	reviewedAt := existing.ReviewedAt
	if status == "pending" {
		reviewNote = ""
		reviewerID = ""
		reviewedAt = 0
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.connector_submissions
		 SET template_id=$1, action=$2, manifest_json=$3, status=$4,
		     reviewer_id=$5, review_note=$6, reviewed_at=$7, updated_at=$8
		 WHERE submission_id=$9`,
		manifest.TemplateID, action, string(manifestBytes), status,
		reviewerID, reviewNote, reviewedAt, now, subID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, updated.toJSON())
}

func (s *Server) listConnectorSubmissions(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	statusFilter := strings.ToLower(strings.TrimSpace(c.Query("status")))
	if statusFilter == "" {
		statusFilter = "pending"
	}
	var (
		rows pgx.Rows
		err  error
	)
	baseSQL := `SELECT submission_id, template_id, action, manifest_json, status,
	                   submitted_by, submitted_by_name, reviewer_id, review_note,
	                   created_at, updated_at, reviewed_at
	            FROM cp.connector_submissions`
	if statusFilter == "all" {
		rows, err = s.db.Pool.Query(c.Request.Context(), baseSQL+` ORDER BY updated_at DESC, submission_id DESC`)
	} else {
		rows, err = s.db.Pool.Query(c.Request.Context(), baseSQL+` WHERE status=$1 ORDER BY updated_at DESC, submission_id DESC`, statusFilter)
	}
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		sub, err := scanConnectorSubmission(rows)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, sub.toJSON())
	}
	var pendingCount int
	_ = s.db.Pool.QueryRow(c.Request.Context(), `SELECT COUNT(*) FROM cp.connector_submissions WHERE status='pending'`).Scan(&pendingCount)
	c.JSON(http.StatusOK, gin.H{"items": items, "pendingCount": pendingCount})
}

func (s *Server) approveConnectorSubmission(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	subID := strings.TrimSpace(c.Param("id"))
	var req connectorSubmissionReviewReq
	_ = c.ShouldBindJSON(&req)

	tx, err := s.db.Pool.Begin(c.Request.Context())
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback(c.Request.Context()) }()

	row := tx.QueryRow(c.Request.Context(),
		`SELECT submission_id, template_id, action, manifest_json, status,
		        submitted_by, submitted_by_name, reviewer_id, review_note,
		        created_at, updated_at, reviewed_at
		 FROM cp.connector_submissions WHERE submission_id=$1 FOR UPDATE`,
		subID,
	)
	sub, err := scanConnectorSubmission(row)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector submission not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if sub.Status != "pending" {
		writeErr(c, http.StatusBadRequest, "仅 pending 状态的提交可执行审批通过")
		return
	}
	m := sub.Manifest
	if err := validateConnectorTemplateReq(&m, true); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateNoHardcodedSecrets(m); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}

	now := nowMillis()
	headersJSON, encErr := s.marshalConnectorTemplateSecrets(m.HeadersTemplate, false)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	queryJSON, encErr := s.marshalConnectorTemplateSecrets(m.QueryParamsTemplate, true)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	schemaJSON, _ := json.Marshal(m.ParamsSchema)

	var exists bool
	if err := tx.QueryRow(c.Request.Context(),
		`SELECT EXISTS(SELECT 1 FROM cp.connector_templates WHERE template_id=$1)`,
		m.TemplateID,
	).Scan(&exists); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}

	if exists {
		if _, err := tx.Exec(c.Request.Context(),
			`UPDATE cp.connector_templates
			 SET name=$1, description=$2, icon=$3, category=$4, transport=$5, url_template=$6,
			     headers_template_json=$7, query_params_template_json=$8, params_schema_json=$9,
			     published=true, updated_at=$10
			 WHERE template_id=$11`,
			m.Name, m.Description, m.Icon, m.Category, m.Transport, m.URLTemplate,
			string(headersJSON), string(queryJSON), string(schemaJSON),
			now, m.TemplateID,
		); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		if _, err := tx.Exec(c.Request.Context(),
			`INSERT INTO cp.connector_templates (
				template_id, name, description, icon, category, transport, url_template,
				headers_template_json, query_params_template_json, params_schema_json,
				builtin, published, created_by, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,false,true,$11,$12,$12)`,
			m.TemplateID, m.Name, m.Description, m.Icon, m.Category, m.Transport, m.URLTemplate,
			string(headersJSON), string(queryJSON), string(schemaJSON),
			sub.SubmittedBy, now,
		); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
	}

	reviewerID := currentUserID(c)
	note := strings.TrimSpace(req.ReviewNote)
	if _, err := tx.Exec(c.Request.Context(),
		`UPDATE cp.connector_submissions
		 SET status='approved', reviewer_id=$1, review_note=$2, reviewed_at=$3, updated_at=$3
		 WHERE submission_id=$4`,
		reviewerID, note, now, subID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}

	if err := tx.Commit(c.Request.Context()); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}

	updatedSub, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	tpl, err := s.loadConnectorTemplate(c.Request.Context(), m.TemplateID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, reviewerID), "connector.submission.approve", "connector_submission", subID, "success", "api", map[string]any{"submissionId": subID, "templateId": m.TemplateID, "name": m.Name})
	c.JSON(http.StatusOK, gin.H{
		"submission": updatedSub.toJSON(),
		"template":   tpl.toJSON(),
	})
}

func (s *Server) rejectConnectorSubmission(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	subID := strings.TrimSpace(c.Param("id"))
	var req connectorSubmissionReviewReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	note := strings.TrimSpace(req.ReviewNote)
	if note == "" {
		writeErr(c, http.StatusBadRequest, "驳回时必须填写 reviewNote 原因")
		return
	}
	existing, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector submission not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if existing.Status != "pending" {
		writeErr(c, http.StatusBadRequest, "仅 pending 状态的提交可执行驳回")
		return
	}
	now := nowMillis()
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.connector_submissions
		 SET status='rejected', reviewer_id=$1, review_note=$2, reviewed_at=$3, updated_at=$3
		 WHERE submission_id=$4`,
		currentUserID(c), note, now, subID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.loadConnectorSubmission(c.Request.Context(), subID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.submission.reject", "connector_submission", subID, "success", "api", map[string]any{"submissionId": subID, "note": note})
	c.JSON(http.StatusOK, updated.toJSON())
}
