package product

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

const plazaMaxUploadBytes = 20 << 20

func (s *Server) plazaPublicUploadFile(c *gin.Context) {
	if s.plazaRejectHiddenPrivateBot(c, c.Param("agentId")) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, plazaMaxUploadBytes+1024)
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		plazaFail(c, 400, "请选择要上传的文件")
		return
	}
	defer file.Close()
	if header.Size <= 0 {
		plazaFail(c, 400, "文件是空的")
		return
	}
	if header.Size > plazaMaxUploadBytes {
		plazaFail(c, 413, "文件太大，请选择 20MB 以内的文件")
		return
	}
	runtimeID, _, err := s.plazaRuntimeSession(c, c.Param("agentId"))
	if err != nil || strings.TrimSpace(s.cfg.DataURL) == "" {
		plazaFail(c, 404, "会话不存在，请刷新后重试")
		return
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", plazaSafeUploadName(header.Filename))
	if err != nil {
		plazaFail(c, 500, "上传失败，请重试")
		return
	}
	if _, err = io.Copy(part, io.LimitReader(file, plazaMaxUploadBytes+1)); err != nil {
		plazaFail(c, 400, "读取上传文件失败，请重试")
		return
	}
	if err = writer.Close(); err != nil {
		plazaFail(c, 500, "上传失败，请重试")
		return
	}

	endpoint := strings.TrimRight(s.cfg.DataURL, "/") + "/api/internal/sessions/" + url.PathEscape(runtimeID) + "/workspace-files"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, endpoint, &body)
	if err != nil {
		plazaFail(c, 500, "上传失败，请重试")
		return
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		plazaFail(c, 502, "上传失败，请重试")
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		plazaFail(c, plazaUploadStatus(resp.StatusCode), plazaUploadError(respBody))
		return
	}
	var saved map[string]any
	if json.Unmarshal(respBody, &saved) != nil || strings.TrimSpace(fmt.Sprint(saved["path"])) == "" {
		plazaFail(c, 502, "上传失败，请重试")
		return
	}
	c.JSON(http.StatusOK, saved)
}

func plazaSafeUploadName(name string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if cleaned == "" {
		return "粘贴图片.png"
	}
	cleaned = path.Base(cleaned)
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "粘贴图片.png"
	}
	return cleaned
}

func plazaUploadStatus(status int) int {
	if status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusConflict {
		return status
	}
	if status == http.StatusNotFound {
		return http.StatusNotFound
	}
	return http.StatusBadGateway
}

func plazaUploadError(body []byte) string {
	var payload map[string]any
	if json.Unmarshal(body, &payload) == nil {
		for _, key := range []string{"detail", "message", "error"} {
			text := strings.TrimSpace(fmt.Sprint(payload[key]))
			if text != "" && text != "<nil>" && !strings.EqualFold(text, "not found") {
				return text
			}
		}
	}
	return "上传失败，请重试"
}
