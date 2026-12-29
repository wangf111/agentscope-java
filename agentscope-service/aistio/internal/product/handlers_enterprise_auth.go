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
	"errors"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

var enterpriseAuthMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.enterprise_user_profiles (
    user_id           TEXT PRIMARY KEY,
    provider          TEXT NOT NULL DEFAULT 'bgi_iam',
    external_sub      TEXT NOT NULL DEFAULT '',
    employee_no       TEXT NOT NULL DEFAULT '',
    display_name      TEXT NOT NULL DEFAULT '',
    email             TEXT NOT NULL DEFAULT '',
    department        TEXT NOT NULL DEFAULT '',
    dingtalk_union_id TEXT NOT NULL DEFAULT '',
    dingtalk_staff_id TEXT NOT NULL DEFAULT '',
    first_login_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_login_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_enterprise_user_profiles_provider_sub
    ON cp.enterprise_user_profiles (provider, external_sub)
    WHERE external_sub <> '';
CREATE INDEX IF NOT EXISTS idx_enterprise_user_profiles_employee_no
    ON cp.enterprise_user_profiles (employee_no)
    WHERE employee_no <> '';

CREATE TABLE IF NOT EXISTS cp.enterprise_user_roles (
    user_id    TEXT NOT NULL,
    role       TEXT NOT NULL,
    granted_by TEXT NOT NULL DEFAULT '',
    granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, role)
);
CREATE INDEX IF NOT EXISTS idx_enterprise_user_roles_role
    ON cp.enterprise_user_roles (role);

CREATE TABLE IF NOT EXISTS cp.enterprise_sso_credentials (
    user_id           TEXT PRIMARY KEY,
    secret_ciphertext TEXT NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`

var enterpriseRoleOrder = []string{"member", "bot_admin", "reviewer", "admin"}

func isValidEnterpriseRole(role string) bool {
	switch role {
	case "member", "bot_admin", "reviewer", "admin":
		return true
	default:
		return false
	}
}

func normalizeEnterpriseRoles(roles []string, isPlatformAdmin bool) ([]string, bool) {
	seen := map[string]bool{"member": true}
	for _, raw := range roles {
		r := strings.TrimSpace(raw)
		if r == "" {
			continue
		}
		if !isValidEnterpriseRole(r) {
			return nil, false
		}
		seen[r] = true
	}
	if isPlatformAdmin {
		seen["admin"] = true
	}
	out := make([]string, 0, len(seen))
	for _, r := range enterpriseRoleOrder {
		if seen[r] {
			out = append(out, r)
		}
	}
	return out, true
}

func (s *Server) registerEnterpriseAuth(p *gin.RouterGroup) {
	e := p.Group("/enterprise")
	{
		e.POST("/profiles/upsert", s.enterpriseUpsertProfile)
		e.GET("/users", s.enterpriseListUsers)
		e.GET("/users/:userId", s.enterpriseGetUser)
		e.PUT("/users/:userId/roles", s.enterprisePutUserRoles)
		e.GET("/sso-credentials/:userId", s.enterpriseGetSsoCredential)
		e.PUT("/sso-credentials/:userId", s.enterprisePutSsoCredential)
	}
}

type enterpriseProfileDTO struct {
	UserID          string     `json:"user_id"`
	Provider        string     `json:"provider"`
	ExternalSub     string     `json:"external_sub"`
	EmployeeNo      string     `json:"employee_no"`
	DisplayName     string     `json:"display_name"`
	Email           string     `json:"email"`
	Department      string     `json:"department"`
	DingtalkUnionID string     `json:"dingtalk_union_id"`
	DingtalkStaffID string     `json:"dingtalk_staff_id"`
	FirstLoginAt    *time.Time `json:"first_login_at,omitempty"`
	LastLoginAt     *time.Time `json:"last_login_at,omitempty"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

type enterpriseUserDTO struct {
	UserID          string                `json:"user_id"`
	Username        string                `json:"username"`
	DisplayName     string                `json:"display_name"`
	EmployeeNo      string                `json:"employee_no"`
	Email           string                `json:"email"`
	Department      string                `json:"department"`
	DingtalkUnionID string                `json:"dingtalk_union_id"`
	DingtalkStaffID string                `json:"dingtalk_staff_id"`
	Provider        string                `json:"provider"`
	ExternalSub     string                `json:"external_sub"`
	EnterpriseRoles []string              `json:"enterprise_roles"`
	IsPlatformAdmin bool                  `json:"is_platform_admin"`
	Profile         *enterpriseProfileDTO `json:"profile,omitempty"`
}

type pgQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func queryPlatformUserInfo(ctx context.Context, q pgQuerier, userID string) (username string, isPlatformAdmin bool, disabled bool, exists bool, err error) {
	var rolesCSV string
	err = q.QueryRow(ctx,
		`SELECT username, roles_csv, disabled FROM cp.users WHERE user_id = $1`, userID,
	).Scan(&username, &rolesCSV, &disabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, false, false, nil
		}
		return "", false, false, false, err
	}
	if !disabled {
		for _, r := range splitRoles(rolesCSV) {
			if r == "admin" {
				isPlatformAdmin = true
				break
			}
		}
	}
	return username, isPlatformAdmin, disabled, true, nil
}

func queryEffectiveEnterpriseRoles(ctx context.Context, q pgQuerier, userID string) ([]string, bool, error) {
	_, isPlatformAdmin, _, _, err := queryPlatformUserInfo(ctx, q, userID)
	if err != nil {
		return nil, false, err
	}
	rows, err := q.Query(ctx, `SELECT role FROM cp.enterprise_user_roles WHERE user_id = $1`, userID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	raw := []string{}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, false, err
		}
		if isValidEnterpriseRole(r) {
			raw = append(raw, r)
		}
	}
	normalized, _ := normalizeEnterpriseRoles(raw, isPlatformAdmin)
	return normalized, isPlatformAdmin, nil
}

func queryEffectiveAdminSet(ctx context.Context, q pgQuerier) (map[string]bool, error) {
	rows, err := q.Query(ctx, `
		SELECT r.user_id
		FROM cp.enterprise_user_roles r
		LEFT JOIN cp.users u ON u.user_id = r.user_id
		WHERE r.role = 'admin' AND COALESCE(u.disabled, FALSE) = FALSE
		UNION
		SELECT u.user_id
		FROM cp.users u
		WHERE u.disabled = FALSE AND (',' || u.roles_csv || ',') LIKE '%,admin,%'
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		if uid != "" {
			out[uid] = true
		}
	}
	return out, nil
}

func (s *Server) enterpriseUpsertProfile(c *gin.Context) {
	var in struct {
		UserID          string `json:"user_id"`
		Provider        string `json:"provider"`
		ExternalSub     string `json:"external_sub"`
		EmployeeNo      string `json:"employee_no"`
		DisplayName     string `json:"display_name"`
		Email           string `json:"email"`
		Department      string `json:"department"`
		DingtalkUnionID string `json:"dingtalk_union_id"`
		DingtalkStaffID string `json:"dingtalk_staff_id"`
		BootstrapAdmin  bool   `json:"bootstrap_admin"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json"})
		return
	}
	userID := strings.TrimSpace(in.UserID)
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user_id is required"})
		return
	}
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = "bgi_iam"
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var p enterpriseProfileDTO
	err = tx.QueryRow(ctx, `
		INSERT INTO cp.enterprise_user_profiles (
			user_id, provider, external_sub, employee_no, display_name,
			email, department, dingtalk_union_id, dingtalk_staff_id,
			first_login_at, last_login_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW(), NOW(), NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			provider = CASE WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider ELSE cp.enterprise_user_profiles.provider END,
			external_sub = CASE WHEN EXCLUDED.external_sub <> '' THEN EXCLUDED.external_sub ELSE cp.enterprise_user_profiles.external_sub END,
			employee_no = CASE WHEN EXCLUDED.employee_no <> '' THEN EXCLUDED.employee_no ELSE cp.enterprise_user_profiles.employee_no END,
			display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE cp.enterprise_user_profiles.display_name END,
			email = CASE WHEN EXCLUDED.email <> '' THEN EXCLUDED.email ELSE cp.enterprise_user_profiles.email END,
			department = CASE WHEN EXCLUDED.department <> '' THEN EXCLUDED.department ELSE cp.enterprise_user_profiles.department END,
			dingtalk_union_id = CASE WHEN EXCLUDED.dingtalk_union_id <> '' THEN EXCLUDED.dingtalk_union_id ELSE cp.enterprise_user_profiles.dingtalk_union_id END,
			dingtalk_staff_id = CASE WHEN EXCLUDED.dingtalk_staff_id <> '' THEN EXCLUDED.dingtalk_staff_id ELSE cp.enterprise_user_profiles.dingtalk_staff_id END,
			last_login_at = NOW(),
			updated_at = NOW()
		RETURNING user_id, provider, external_sub, employee_no, display_name,
		          email, department, dingtalk_union_id, dingtalk_staff_id,
		          first_login_at, last_login_at, updated_at
	`,
		userID,
		provider,
		strings.TrimSpace(in.ExternalSub),
		strings.TrimSpace(in.EmployeeNo),
		strings.TrimSpace(in.DisplayName),
		strings.TrimSpace(in.Email),
		strings.TrimSpace(in.Department),
		strings.TrimSpace(in.DingtalkUnionID),
		strings.TrimSpace(in.DingtalkStaffID),
	).Scan(
		&p.UserID, &p.Provider, &p.ExternalSub, &p.EmployeeNo, &p.DisplayName,
		&p.Email, &p.Department, &p.DingtalkUnionID, &p.DingtalkStaffID,
		&p.FirstLoginAt, &p.LastLoginAt, &p.UpdatedAt,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role, granted_by) VALUES ($1, 'member', 'system') ON CONFLICT DO NOTHING`,
		userID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if in.BootstrapAdmin {
		if _, err := tx.Exec(ctx,
			`INSERT INTO cp.enterprise_user_roles (user_id, role, granted_by) VALUES ($1, 'admin', 'bootstrap') ON CONFLICT DO NOTHING`,
			userID,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	roles, isPlatformAdmin, err := queryEffectiveEnterpriseRoles(ctx, tx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"profile":           p,
		"enterprise_roles":  roles,
		"is_platform_admin": isPlatformAdmin,
	})
}

func (s *Server) enterpriseListUsers(c *gin.Context) {
	ctx := c.Request.Context()
	roleRows, err := s.db.Pool.Query(ctx, `SELECT user_id, role FROM cp.enterprise_user_roles`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	roleMap := map[string][]string{}
	for roleRows.Next() {
		var uid, role string
		if err := roleRows.Scan(&uid, &role); err != nil {
			roleRows.Close()
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if isValidEnterpriseRole(role) {
			roleMap[uid] = append(roleMap[uid], role)
		}
	}
	roleRows.Close()

	rows, err := s.db.Pool.Query(ctx, `
		SELECT
			COALESCE(u.user_id, p.user_id) AS user_id,
			COALESCE(u.username, '') AS username,
			COALESCE(u.roles_csv, '') AS roles_csv,
			COALESCE(u.disabled, FALSE) AS disabled,
			COALESCE(p.provider, '') AS provider,
			COALESCE(p.external_sub, '') AS external_sub,
			COALESCE(p.employee_no, '') AS employee_no,
			COALESCE(p.display_name, '') AS display_name,
			COALESCE(p.email, '') AS email,
			COALESCE(p.department, '') AS department,
			COALESCE(p.dingtalk_union_id, '') AS dingtalk_union_id,
			COALESCE(p.dingtalk_staff_id, '') AS dingtalk_staff_id
		FROM cp.users u
		FULL OUTER JOIN cp.enterprise_user_profiles p ON p.user_id = u.user_id
		WHERE COALESCE(u.disabled, FALSE) = FALSE
		ORDER BY COALESCE(NULLIF(p.employee_no, ''), u.username, p.user_id) ASC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	items := []enterpriseUserDTO{}
	for rows.Next() {
		var item enterpriseUserDTO
		var rolesCSV string
		var disabled bool
		if err := rows.Scan(
			&item.UserID, &item.Username, &rolesCSV, &disabled,
			&item.Provider, &item.ExternalSub, &item.EmployeeNo, &item.DisplayName,
			&item.Email, &item.Department, &item.DingtalkUnionID, &item.DingtalkStaffID,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		isPlatformAdmin := false
		if !disabled {
			for _, r := range splitRoles(rolesCSV) {
				if r == "admin" {
					isPlatformAdmin = true
					break
				}
			}
		}
		if item.DisplayName == "" {
			if item.Username != "" {
				item.DisplayName = item.Username
			} else {
				item.DisplayName = item.UserID
			}
		}
		item.IsPlatformAdmin = isPlatformAdmin
		item.EnterpriseRoles, _ = normalizeEnterpriseRoles(roleMap[item.UserID], isPlatformAdmin)
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) enterpriseGetUser(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId is required"})
		return
	}
	ctx := c.Request.Context()
	username, isPlatformAdmin, _, _, err := queryPlatformUserInfo(ctx, s.db.Pool, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	roles, _, err := queryEffectiveEnterpriseRoles(ctx, s.db.Pool, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var p enterpriseProfileDTO
	var profilePtr *enterpriseProfileDTO
	err = s.db.Pool.QueryRow(ctx, `
		SELECT user_id, provider, external_sub, employee_no, display_name,
		       email, department, dingtalk_union_id, dingtalk_staff_id,
		       first_login_at, last_login_at, updated_at
		FROM cp.enterprise_user_profiles
		WHERE user_id = $1
	`, userID).Scan(
		&p.UserID, &p.Provider, &p.ExternalSub, &p.EmployeeNo, &p.DisplayName,
		&p.Email, &p.Department, &p.DingtalkUnionID, &p.DingtalkStaffID,
		&p.FirstLoginAt, &p.LastLoginAt, &p.UpdatedAt,
	)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err == nil {
		profilePtr = &p
	}

	displayName := p.DisplayName
	if displayName == "" {
		displayName = username
	}
	c.JSON(http.StatusOK, enterpriseUserDTO{
		UserID:          userID,
		Username:        username,
		DisplayName:     displayName,
		EmployeeNo:      p.EmployeeNo,
		Email:           p.Email,
		Department:      p.Department,
		DingtalkUnionID: p.DingtalkUnionID,
		DingtalkStaffID: p.DingtalkStaffID,
		Provider:        p.Provider,
		ExternalSub:     p.ExternalSub,
		EnterpriseRoles: roles,
		IsPlatformAdmin: isPlatformAdmin,
		Profile:         profilePtr,
	})
}

func (s *Server) enterprisePutUserRoles(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId is required"})
		return
	}
	var in struct {
		Roles     []string `json:"roles"`
		GrantedBy string   `json:"granted_by"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json"})
		return
	}
	requestedRoles, ok := normalizeEnterpriseRoles(in.Roles, false)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "包含无效的企业角色（允许值：member, bot_admin, reviewer, admin）"})
		return
	}
	wantsAdmin := false
	for _, r := range requestedRoles {
		if r == "admin" {
			wantsAdmin = true
			break
		}
	}

	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	// Serialize role updates to prevent concurrent revocation of the last admin.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('cp.enterprise_user_roles.admin_guard'))`); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	beforeRoles, _, _ := queryEffectiveEnterpriseRoles(ctx, tx, userID)
	beforeAdmins, err := queryEffectiveAdminSet(ctx, tx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !wantsAdmin && beforeAdmins[userID] && len(beforeAdmins) <= 1 {
		c.JSON(http.StatusConflict, gin.H{"error": "不能撤销系统中最后一名超级管理员角色"})
		return
	}

	if _, err := tx.Exec(ctx, `DELETE FROM cp.enterprise_user_roles WHERE user_id = $1`, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	grantedBy := strings.TrimSpace(in.GrantedBy)
	for _, role := range requestedRoles {
		if _, err := tx.Exec(ctx,
			`INSERT INTO cp.enterprise_user_roles (user_id, role, granted_by) VALUES ($1, $2, $3)`,
			userID, role, grantedBy,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	effectiveRoles, isPlatformAdmin, err := queryEffectiveEnterpriseRoles(ctx, tx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	auditActor := s.ResolveAuditActorID(c, grantedBy)
	s.recordAuditFromContext(c, auditActor, "enterprise.roles.update", "user", userID, "success", "api", map[string]any{
		"userId":      userID,
		"beforeRoles": beforeRoles,
		"afterRoles":  effectiveRoles,
	})
	c.JSON(http.StatusOK, gin.H{
		"user_id":           userID,
		"enterprise_roles":  effectiveRoles,
		"is_platform_admin": isPlatformAdmin,
	})
}

func (s *Server) enterprisePutSsoCredential(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId is required"})
		return
	}
	var in struct {
		Secret string `json:"secret"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Secret) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "secret is required"})
		return
	}
	cipherBytes, err := s.encryptSecret(in.Secret)
	if err != nil {
		if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to encrypt credential"})
		}
		return
	}
	encoded := encodeB64(cipherBytes)
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.enterprise_sso_credentials (user_id, secret_ciphertext, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			secret_ciphertext = EXCLUDED.secret_ciphertext,
			updated_at = NOW()
	`, userID, encoded); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "user_id": userID})
}

func (s *Server) enterpriseGetSsoCredential(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId is required"})
		return
	}
	var encoded string
	err := s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT secret_ciphertext FROM cp.enterprise_sso_credentials WHERE user_id = $1`, userID,
	).Scan(&encoded)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "credential not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	raw, err := decodeB64(encoded)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "corrupted credential"})
		return
	}
	plain, err := s.decryptSecret(raw)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to decrypt credential"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user_id": userID, "secret": plain})
}
