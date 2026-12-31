package product

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) plazaBotCommMCP(c *gin.Context) {
	raw, _ := io.ReadAll(c.Request.Body)
	var req map[string]any
	_ = json.Unmarshal(raw, &req)
	method := fmtString(req["method"])
	id := req["id"]
	switch method {
	case "initialize":
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "result": gin.H{
			"protocolVersion": "2024-11-05",
			"capabilities":    gin.H{"tools": gin.H{}},
			"serverInfo":      gin.H{"name": "plaza-bot-comm", "version": "1.0.0"},
		}})
	case "tools/list":
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "result": gin.H{"tools": []gin.H{
			{"name": "list_bots", "description": "列出可协作的 Bot", "inputSchema": gin.H{"type": "object", "properties": gin.H{}}},
			{"name": "ask_bot", "description": "向另一个 Bot 提问", "inputSchema": gin.H{"type": "object", "properties": gin.H{"bot": gin.H{"type": "string"}, "question": gin.H{"type": "string"}}}},
		}}})
	case "tools/call":
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "result": gin.H{"content": []gin.H{{"type": "text", "text": "已记录协作请求"}}}})
	default:
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "result": gin.H{}})
	}
}
