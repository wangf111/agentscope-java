package product

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const missingMasterKeyMessage = "凭证加密主密钥未配置，请联系管理员"

func writeMissingMasterKey(c *gin.Context) {
	c.JSON(http.StatusPreconditionFailed, gin.H{
		"error": missingMasterKeyMessage,
		"code":  "vault_master_key_not_configured",
	})
}

func WriteMissingMasterKey(c *gin.Context) { writeMissingMasterKey(c) }
