package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (h *Handler) ListSessionInputs(c *gin.Context) {
	ins, err := h.svc.SessionInputs(c.Request.Context(), middleware.Actor(c), c.Param("session"))
	if ins == nil {
		ins = []protocol.PendingInput{}
	}
	reply(c, http.StatusOK, ins, err)
}

func (h *Handler) CancelSessionInput(c *gin.Context) {
	err := h.svc.CancelSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}

func (h *Handler) SteerSessionInput(c *gin.Context) {
	err := h.svc.SteerSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}
