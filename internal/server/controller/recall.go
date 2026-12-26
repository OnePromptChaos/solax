package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
)

func (h *Handler) Recall(c *gin.Context) {
	obj, err := h.svc.Recall(c.Request.Context(), middleware.Actor(c), c.Param("type"), c.Param("id"))
	reply(c, http.StatusOK, obj, err)
}
