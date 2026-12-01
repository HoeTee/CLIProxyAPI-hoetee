package management

import "github.com/gin-gonic/gin"

func (h *Handler) GetCodexClientQuotas(c *gin.Context)  { h.getManagedClientQuotas(c, "codex") }
func (h *Handler) PatchCodexClientQuota(c *gin.Context) { h.patchManagedClientQuota(c, "codex") }
