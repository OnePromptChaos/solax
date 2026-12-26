package router

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (h *handler) listSessionInputs(c *gin.Context) {
	ins, err := h.svc.SessionInputs(c.Request.Context(), middleware.Actor(c), c.Param("session"))
	if ins == nil {
		ins = []protocol.PendingInput{}
	}
	reply(c, http.StatusOK, ins, err)
}

func (h *handler) cancelSessionInput(c *gin.Context) {
	err := h.svc.CancelSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}

func (h *handler) steerSessionInput(c *gin.Context) {
	err := h.svc.SteerSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}
