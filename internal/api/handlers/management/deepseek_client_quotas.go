package management

import "github.com/gin-gonic/gin"

const deepSeekQuotaPluginID = "deepseek-key-quota"

func (h *Handler) GetDeepSeekClientQuotas(c *gin.Context)  { h.getManagedClientQuotas(c, "deepseek") }
func (h *Handler) PatchDeepSeekClientQuota(c *gin.Context) { h.patchManagedClientQuota(c, "deepseek") }
